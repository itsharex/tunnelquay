package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Sanjeever/tunnelquay/internal/transport"
	"github.com/caddyserver/certmagic"
	"github.com/pires/go-proxyproto"
	"golang.org/x/net/netutil"
)

type siteCertificate struct {
	pair    *tls.Certificate
	next    time.Time
	failure string
	delay   time.Duration
	cancel  context.CancelFunc
}

type siteGateway struct {
	ctx              context.Context
	cancel           context.CancelFunc
	https, challenge net.Listener
	web, validation  *http.Server
	magic            *certmagic.Config
	issuer           *certmagic.ACMEIssuer
	cache            *certmagic.Cache
	certs            map[string]*siteCertificate
	wake             chan struct{}
}

// 服务端常驻运行，首次申请与续期均不能从标准输入读取邮箱。
type serviceIssuer struct{ *certmagic.ACMEIssuer }

func (i serviceIssuer) PreCheck(ctx context.Context, names []string, _ bool) error {
	return i.ACMEIssuer.PreCheck(ctx, names, false)
}

func (s *Server) prepareGateway(cfg siteSettings) (*siteGateway, error) {
	return s.prepareGatewayWithIssuer(cfg, certmagic.ACMEIssuer{CA: certmagic.LetsEncryptProductionCA})
}

func (s *Server) prepareGatewayWithIssuer(cfg siteSettings, issuer certmagic.ACMEIssuer) (*siteGateway, error) {
	lc := transport.ListenConfig()
	listen := func(port int) (net.Listener, error) {
		return lc.Listen(s.ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	}
	https, err := listen(cfg.HTTPSPort)
	if err != nil {
		return nil, fmt.Errorf("绑定站点 HTTPS 入口失败：%w", err)
	}
	challenge, err := listen(cfg.HTTPPort)
	if err != nil {
		https.Close()
		return nil, fmt.Errorf("绑定证书验证入口失败：%w", err)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	g := &siteGateway{ctx: ctx, cancel: cancel, https: https, challenge: challenge, certs: map[string]*siteCertificate{}, wake: make(chan struct{}, 1)}
	g.cache = certmagic.NewCache(certmagic.CacheOptions{GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return g.magic, nil }})
	g.magic = certmagic.New(g.cache, certmagic.Config{Storage: &certmagic.FileStorage{Path: filepath.Join(s.Options.DataDir, "acme")}})
	issuer.Agreed = true
	issuer.DisableTLSALPNChallenge = true
	issuer.ListenHost = "127.0.0.1"
	issuer.AltHTTPPort = cfg.HTTPPort
	g.issuer = certmagic.NewACMEIssuer(g.magic, issuer)
	g.magic.Issuers = []certmagic.Issuer{serviceIssuer{g.issuer}}
	certificate := func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		s.mu.RLock()
		defer s.mu.RUnlock()
		state := g.certs[strings.ToLower(hello.ServerName)]
		now := time.Now()
		if state == nil || state.pair == nil || now.Before(state.pair.Leaf.NotBefore) || !now.Before(state.pair.Leaf.NotAfter) {
			return nil, errors.New("站点没有可用证书")
		}
		return state.pair, nil
	}
	g.web = &http.Server{
		Handler: http.HandlerFunc(s.serveSite), ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: certificate,
			// 恢复 TLS 会话时也要核对站点仍已启用；恢复握手可能跳过 GetCertificate。
			GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				_, err := certificate(hello)
				return nil, err
			},
		},
	}
	g.validation = &http.Server{Handler: g.issuer.HTTPChallengeHandler(http.NotFoundHandler()), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	return g, nil
}

func (s *Server) startGatewayLocked(g *siteGateway) {
	s.gateway = g
	for domain := range s.sites {
		s.syncSiteCertificateLocked(domain)
	}
	// 两个监听均绑定 IPv4 回环，只有本机代理可以提供来源信息。
	incoming := &proxyproto.Listener{Listener: netutil.LimitListener(g.https, 256), ReadHeaderTimeout: 5 * time.Second,
		ConnPolicy: func(proxyproto.ConnPolicyOptions) (proxyproto.Policy, error) { return proxyproto.REQUIRE, nil },
		ValidateHeader: func(h *proxyproto.Header) error {
			if _, ok := h.SourceAddr.(*net.TCPAddr); !ok || !h.Command.IsProxy() {
				return errors.New("缺少访客 TCP 地址")
			}
			return nil
		}}
	serve := func(run func() error) {
		s.wg.Go(func() {
			if err := run(); err != nil && g.ctx.Err() == nil {
				slog.Error("站点监听异常退出", "错误", err)
				s.cancel()
			}
		})
	}
	serve(func() error { return g.web.ServeTLS(incoming, "", "") })
	serve(func() error { return g.validation.Serve(netutil.LimitListener(g.challenge, 32)) })
	s.wg.Go(func() { defer g.cache.Stop(); s.maintainSiteCertificates(g) })
}

func (g *siteGateway) close() {
	g.cancel()
	g.https.Close()
	g.challenge.Close()
	g.web.Close()
	g.validation.Close()
}

func (g *siteGateway) loadPair(ctx context.Context, domain string) (*tls.Certificate, error) {
	keys := certmagic.StorageKeys
	issuer := g.issuer.IssuerKey()
	cert, err := g.magic.Storage.Load(ctx, keys.SiteCert(issuer, domain))
	if err != nil {
		return nil, err
	}
	key, err := g.magic.Storage.Load(ctx, keys.SitePrivateKey(issuer, domain))
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	if pair.Leaf == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, err
		}
	}
	if err := pair.Leaf.VerifyHostname(domain); err != nil {
		return nil, err
	}
	return &pair, nil
}

func renewalTime(pair *tls.Certificate) time.Time {
	return pair.Leaf.NotAfter.Add(-pair.Leaf.NotAfter.Sub(pair.Leaf.NotBefore) / 3)
}

func (s *Server) syncSiteCertificateLocked(domain string) {
	g := s.gateway
	if g == nil {
		return
	}
	site := s.sites[domain]
	state := g.certs[domain]
	if site == nil || !site.Enabled || s.devices[site.DeviceID].Revoked {
		if state != nil && state.cancel != nil {
			state.cancel()
		}
		delete(g.certs, domain)
		return
	}
	if state != nil {
		return
	}
	state = &siteCertificate{}
	g.certs[domain] = state
	pair, err := g.loadPair(g.ctx, domain)
	if err == nil {
		state.pair = pair
		state.next = renewalTime(pair)
	} else if !errors.Is(err, fs.ErrNotExist) {
		state.failure = "读取站点证书失败：" + err.Error()
	}
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// 每次执行一个订单。失败时保留内存中的有效证书，并记录下次尝试时间。
func (s *Server) maintainSiteCertificates(g *siteGateway) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for g.ctx.Err() == nil {
		s.mu.Lock()
		var domain string
		var state *siteCertificate
		for name, item := range g.certs {
			if !item.next.After(time.Now()) {
				domain, state = name, item
				break
			}
		}
		if state == nil {
			s.mu.Unlock()
			select {
			case <-g.ctx.Done():
				return
			case <-g.wake:
			case <-tick.C:
			}
			continue
		}
		ctx, cancel := context.WithTimeout(g.ctx, 3*time.Minute)
		state.cancel = cancel
		renew := state.pair != nil
		s.mu.Unlock()
		var err error
		if renew {
			err = g.magic.RenewCertSync(ctx, domain, true)
		} else {
			err = g.magic.ObtainCertSync(ctx, domain)
		}
		var pair *tls.Certificate
		if err == nil {
			pair, err = g.loadPair(ctx, domain)
		}
		cancel()
		s.mu.Lock()
		if g.certs[domain] == state {
			state.cancel = nil
			if err != nil {
				state.delay = min(6*time.Hour, max(5*time.Minute, state.delay*2))
				state.next = time.Now().Add(state.delay)
				state.failure = "申请或续期失败：" + err.Error()
			} else {
				state.pair = pair
				state.next = renewalTime(pair)
				state.failure = ""
				state.delay = 0
			}
		}
		s.mu.Unlock()
	}
}
