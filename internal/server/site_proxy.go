package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Sanjeever/tunnelquay/internal/store"
	"github.com/Sanjeever/tunnelquay/internal/transport"
)

func (s *Server) retireSiteLocked(domain string, disconnect bool) {
	site := s.sites[domain]
	if site == nil {
		return
	}
	if site.upstream != nil {
		site.upstream.CloseIdleConnections()
		site.upstream = nil
		site.peer = nil
	}
	if disconnect {
		for _, c := range s.connections {
			if c.record.TunnelID == domain && c.record.Protocol == "https" {
				c.close()
			}
		}
	}
}

// 每个传输实例只对应一个站点配置和一次设备接入。
func siteTransport(p *peer, target string) *http.Transport {
	return &http.Transport{
		MaxIdleConnsPerHost: 4, MaxConnsPerHost: 64, IdleConnTimeout: 45 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second, MaxResponseHeaderBytes: 64 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			stream, err := p.session.Open(ctx)
			if err != nil {
				return nil, err
			}
			if err = dialTarget(stream, "tcp", target); err != nil {
				transport.Abort(stream)
				return nil, err
			}
			conn, ok := stream.(net.Conn)
			if !ok {
				transport.Abort(stream)
				return nil, fmt.Errorf("设备流不支持 HTTP 传输")
			}
			return siteUpstreamConn{conn}, nil
		},
	}
}

// Yamux 的 Close 传播半关闭，HTTP Transport 的 Close 还须唤醒正在读取的协程。
type siteUpstreamConn struct{ net.Conn }

func (c siteUpstreamConn) Close() error {
	c.SetDeadline(time.Now())
	return c.Conn.Close()
}

type siteUpgradeWriter struct {
	http.ResponseWriter
	connection *activeConnection
}

func (w siteUpgradeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w siteUpgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	c := w.connection
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		conn.Close()
		return nil, nil, net.ErrClosed
	default:
		c.local = conn
		return conn, rw, nil
	}
}

type siteBody struct {
	io.ReadCloser
	c  *activeConnection
	up bool
}

func (b siteBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.count(n, b.up)
	return n, err
}

func (b siteBody) count(n int, up bool) {
	b.c.mu.Lock()
	if up {
		b.c.record.Up += int64(n)
	} else {
		b.c.record.Down += int64(n)
	}
	b.c.last = time.Now()
	b.c.mu.Unlock()
}

type upgradedSiteBody struct {
	siteBody
	writer io.Writer
}

func (b upgradedSiteBody) Write(p []byte) (int, error) {
	n, err := b.writer.Write(p)
	b.count(n, true)
	return n, err
}

func (s *Server) serveSite(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(r.Host)
	if name, _, err := net.SplitHostPort(domain); err == nil {
		domain = name
	}
	if r.TLS == nil || !strings.EqualFold(r.TLS.ServerName, domain) {
		http.Error(w, "请求域名与 TLS 站点不匹配", http.StatusMisdirectedRequest)
		return
	}
	s.mu.Lock()
	site := s.sites[domain]
	if site == nil || !site.Enabled {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	runtime := &runtimeTunnel{allow: site.allow, cfg: store.Tunnel{ID: domain, Name: domain, DeviceID: site.DeviceID, Host: site.Host, TargetPort: site.TargetPort, Protocol: "https"}}
	if !runtime.allowsSource(r.RemoteAddr) {
		s.mu.Unlock()
		http.Error(w, "来源地址未获允许", 403)
		return
	}
	p := s.peers[site.DeviceID]
	c := s.newConnectionLocked(runtime, "https", r.RemoteAddr, nil, nil)
	if c == nil {
		s.mu.Unlock()
		http.Error(w, "站点连接已达上限或服务正在关闭", 503)
		return
	}
	s.wg.Add(1)
	defer s.wg.Done()
	if p == nil || s.devices[site.DeviceID].Revoked {
		s.mu.Unlock()
		s.finish(c, "failed", "设备离线")
		http.Error(w, "设备离线", 503)
		return
	}
	target := net.JoinHostPort(site.Host, strconv.Itoa(site.TargetPort))
	if site.upstream == nil || site.peer != p {
		s.retireSiteLocked(domain, false)
		site.peer = p
		site.upstream = siteTransport(p, target)
	}
	upstream := site.upstream
	ctx, cancel := context.WithCancel(r.Context())
	c.cancel = cancel
	s.mu.Unlock()

	result, reason := "closed", "HTTP 请求结束"
	completed := false
	defer func() {
		if !completed || ctx.Err() != nil {
			s.finish(c, "interrupted", "请求或响应传输中断")
			return
		}
		s.finish(c, result, reason)
	}()
	r = r.WithContext(ctx)
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = siteBody{r.Body, c, true}
	}
	proxy := httputil.ReverseProxy{
		Transport: upstream,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: target})
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Del("X-Real-IP")
			pr.SetXForwarded()
		},
		ModifyResponse: func(resp *http.Response) error {
			reason = fmt.Sprintf("HTTP %d", resp.StatusCode)
			s.mu.Lock()
			if s.sites[domain] == site {
				site.targetError = ""
			}
			s.mu.Unlock()
			body := siteBody{resp.Body, c, false}
			if rw, ok := resp.Body.(io.ReadWriteCloser); ok && resp.StatusCode == 101 {
				resp.Body = upgradedSiteBody{body, rw}
			} else {
				resp.Body = body
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			result, reason = "failed", "目标连接失败："+err.Error()
			s.mu.Lock()
			if s.sites[domain] == site && ctx.Err() == nil {
				site.targetError = reason
			}
			s.mu.Unlock()
			http.Error(w, "无法访问站点目标", 502)
		},
	}
	if r.Header.Get("Upgrade") != "" {
		w = siteUpgradeWriter{w, c}
	}
	proxy.ServeHTTP(w, r)
	completed = true
}
