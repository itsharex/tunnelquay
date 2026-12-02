package server

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Sanjeever/tunnelquay/internal/store"
)

func freeSitePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestSiteForwardingThroughDevice(t *testing.T) {
	s := testServer(t)
	deviceA, stopA := testClient(t, s)
	deviceB, _ := testClient(t, s)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s %s %s ", r.Host, r.Header.Get("X-Forwarded-Proto"), r.Header.Get("X-Forwarded-For"))
		io.Copy(w, r.Body)
	}))
	defer up.Close()
	cfg := siteConfig{Domain: "a.apps.example.com", DeviceID: deviceA, Host: "127.0.0.1", TargetPort: up.Listener.Addr().(*net.TCPAddr).Port, Enabled: true}
	s.mu.Lock()
	s.siteSettings.Suffix = "apps.example.com"
	s.mu.Unlock()
	admin := deviceAdmin(t, s)
	register := func(method, path string) {
		t.Helper()
		if res := admin(method, path, cfg); res.Code != 200 {
			t.Fatal(res.Body.String())
		}
	}
	register("POST", "/api/sites")
	cfg.Domain = "b.apps.example.com"
	cfg.DeviceID = deviceB
	register("POST", "/api/sites")
	call := func(host, sni string, code int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "https://"+host+"/echo", strings.NewReader("测试正文"))
		r.TLS = &tls.ConnectionState{ServerName: sni}
		r.RemoteAddr = "192.0.2.13:9999"
		r.Header.Set("X-Forwarded-For", "192.0.2.99")
		res := httptest.NewRecorder()
		s.serveSite(res, r)
		if res.Code != code {
			t.Fatalf("%s: %d %s", host, res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	for _, name := range []string{"a.apps.example.com", "b.apps.example.com"} {
		if body := call(name, name, 200); body != name+" https 192.0.2.13 测试正文" {
			t.Fatal(body)
		}
	}
	call(cfg.Domain, "a.apps.example.com", 421)
	stopA()
	waitFor(t, func() bool { s.mu.RLock(); defer s.mu.RUnlock(); return s.peers[deviceA] == nil })
	call("a.apps.example.com", "a.apps.example.com", 503)
	call(cfg.Domain, cfg.Domain, 200)
	cfg.AllowCIDRs = "198.51.100.0/24"
	register("PUT", "/api/sites/"+cfg.Domain)
	call(cfg.Domain, cfg.Domain, 403)
	cfg.AllowCIDRs = ""
	cfg.TargetPort = freeSitePort(t)
	register("PUT", "/api/sites/"+cfg.Domain)
	call(cfg.Domain, cfg.Domain, 502)
}

func TestSiteRegistration(t *testing.T) {
	s := testServer(t)
	id, _ := testClient(t, s)
	admin := deviceAdmin(t, s)
	settings := siteSettings{Suffix: "apps.example.com", HTTPSPort: freeSitePort(t), HTTPPort: freeSitePort(t)}
	if r := admin("PUT", "/api/site-settings", settings); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	cfg := siteConfig{Domain: "nas.apps.example.com", DeviceID: id, Host: "127.0.0.1", TargetPort: 8080}
	if r := admin("POST", "/api/sites", cfg); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if r := admin("POST", "/api/sites", cfg); r.Code != 409 {
		t.Fatal("重复域名未拒绝", r.Code)
	}
	cfg.Domain = "bad.example.com"
	if r := admin("POST", "/api/sites", cfg); r.Code != 400 {
		t.Fatal("接受了后缀外域名", r.Code)
	}
	settings.Suffix = "changed.example.com"
	if r := admin("PUT", "/api/site-settings", settings); r.Code != 409 {
		t.Fatal("使用中的后缀被改写", r.Code)
	}
	var saved []siteConfig
	if err := s.Store.All("sites", &saved); err != nil || len(saved) != 1 || saved[0].TargetPort != 8080 {
		t.Fatal(saved, err)
	}
	reserved := store.Tunnel{Name: "保留端口", DeviceID: id, Host: "127.0.0.1", TargetPort: 80, PublicPort: settings.HTTPSPort, Protocol: "tcp"}
	if _, err := s.SaveTunnel(reserved); err == nil {
		t.Fatal("停用隧道占用了站点入口端口")
	}
	settings.Suffix = ""
	if r := admin("PUT", "/api/site-settings", settings); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if _, err := s.SaveTunnel(reserved); err != nil {
		t.Fatal(err)
	}
	settings.Suffix = "apps.example.com"
	if r := admin("PUT", "/api/site-settings", settings); r.Code != 409 {
		t.Fatal("入口占用了隧道已分配的端口")
	}
	settings.HTTPSPort = freeSitePort(t)
	if r := admin("PUT", "/api/site-settings", settings); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if r := admin("DELETE", "/api/sites/nas.apps.example.com", nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
}
