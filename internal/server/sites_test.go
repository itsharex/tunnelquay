package server

import (
	"net"
	"testing"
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
	if r := admin("DELETE", "/api/sites/nas.apps.example.com", nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
}
