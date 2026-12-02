package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/letsencrypt/challtestsrv"
	"github.com/letsencrypt/pebble/v2/ca"
	"github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"
)

func TestSiteACMELifecycle(t *testing.T) {
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	t.Setenv("PEBBLE_VA_ALWAYS_VALID", "0")
	t.Setenv("PEBBLE_WFE_NONCEREJECT", "0")
	logger := log.New(io.Discard, "", 0)
	resolver := fmt.Sprintf("127.0.0.1:%d", freeSitePort(t))
	dns, err := challtestsrv.New(challtestsrv.Config{DNSAddrs: []string{resolver}, Log: logger})
	if err != nil {
		t.Fatal(err)
	}
	dns.SetDefaultDNSIPv4("127.0.0.1")
	dns.SetDefaultDNSIPv6("")
	dns.Run()
	defer dns.Shutdown()
	s := testServer(t)
	device, _ := testClient(t, s)
	settings := siteSettings{Suffix: "apps.example.com", HTTPSPort: freeSitePort(t), HTTPPort: freeSitePort(t)}
	validationPort := settings.HTTPPort
	var publicTLS string
	if executable := os.Getenv("TUNNELQUAY_TEST_NGINX"); executable != "" {
		validationPort, publicTLS = testNginxIngress(t, executable, settings)
	}
	database := db.NewMemoryStore()
	authority := ca.New(logger, database, "", "rsa", 0, 1, map[string]ca.Profile{"default": {Description: "测试证书"}})
	validator := va.New(logger, validationPort, settings.HTTPSPort, true, resolver, database)
	wfeServer := wfe.New(logger, database, validator, authority, nil, true, false, 0, 0)
	directory := httptest.NewTLSServer(wfeServer.Handler())
	defer directory.Close()
	acmeRoots := x509.NewCertPool()
	acmeRoots.AddCert(directory.Certificate())
	issuer := certmagic.ACMEIssuer{CA: directory.URL + wfe.DirectoryPath, TrustedRoots: acmeRoots}
	start := func() *siteGateway {
		t.Helper()
		g, err := s.prepareGatewayWithIssuer(settings, issuer)
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		s.siteSettings = settings
		s.startGatewayLocked(g)
		s.mu.Unlock()
		return g
	}
	g := start()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("X-Forwarded-For"))
	}))
	defer target.Close()
	cfg := siteConfig{Domain: "nas.apps.example.com", DeviceID: device, Host: "127.0.0.1", TargetPort: target.Listener.Addr().(*net.TCPAddr).Port, Enabled: true}
	admin := deviceAdmin(t, s)
	if r := admin("POST", "/api/sites", cfg); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	waitCert := func(previous string) string {
		t.Helper()
		timeout := time.After(45 * time.Second)
		for {
			s.mu.RLock()
			st := g.certs[cfg.Domain]
			var serial, failure string
			if st != nil {
				failure = st.failure
				if st.pair != nil {
					serial = st.pair.Leaf.SerialNumber.String()
				}
			}
			s.mu.RUnlock()
			if failure != "" {
				t.Fatal(failure)
			}
			if serial != "" && serial != previous {
				return serial
			}
			select {
			case <-timeout:
				t.Fatal("等待测试 CA 签发超时")
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	serial := waitCert("")
	siteRoots := x509.NewCertPool()
	siteRoots.AddCert(authority.GetRootCert(0).Cert)
	access := func(name string, prefix bool) error {
		addr, source := g.https.Addr().String(), "192.0.2.77"
		if publicTLS != "" && prefix {
			addr, source = publicTLS, "127.0.0.1"
		}
		raw, err := net.DialTimeout("tcp", addr, 3*time.Second)
		if err != nil {
			return err
		}
		defer raw.Close()
		raw.SetDeadline(time.Now().Add(5 * time.Second))
		if prefix && publicTLS == "" {
			if _, err = fmt.Fprint(raw, "PROXY TCP4 192.0.2.77 127.0.0.1 12345 443\r\n"); err != nil {
				return err
			}
		}
		conn := tls.Client(raw, &tls.Config{ServerName: name, RootCAs: siteRoots})
		if err = conn.HandshakeContext(t.Context()); err != nil {
			return err
		}
		if _, err = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", name); err != nil {
			return err
		}
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			return err
		}
		if response.StatusCode != 200 || string(body) != source {
			return fmt.Errorf("转发结果：%d %q", response.StatusCode, body)
		}
		return nil
	}
	if err := access(cfg.Domain, true); err != nil {
		t.Fatal(err)
	}
	if err := access("unknown.apps.example.com", true); err == nil {
		t.Fatal("接受未登记域名")
	}
	if err := access(cfg.Domain, false); err == nil {
		t.Fatal("接受缺少代理头的连接")
	}
	recheck := func() {
		s.mu.Lock()
		g.certs[cfg.Domain].next = time.Now()
		s.mu.Unlock()
		g.wake <- struct{}{}
	}
	recheck()
	renewed := waitCert(serial)
	directory.Close()
	recheck()
	waitFor(t, func() bool { s.mu.RLock(); defer s.mu.RUnlock(); return g.certs[cfg.Domain].failure != "" })
	if err := access(cfg.Domain, true); err != nil {
		t.Fatal("续期失败后原证书不可用", err)
	}
	s.mu.Lock()
	g.close()
	s.gateway = nil
	s.mu.Unlock()
	g = start()
	if got := waitCert(""); got != renewed {
		t.Fatal("重启入口未恢复已签发证书")
	}
	if err := access(cfg.Domain, true); err != nil {
		t.Fatal(err)
	}
	if _, err := g.loadPair(context.Background(), cfg.Domain); err != nil {
		t.Fatal(err)
	}
}
