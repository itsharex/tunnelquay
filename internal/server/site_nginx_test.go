package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 使用文档中的完整配置，仅映射测试端口、地址和临时证书。
func testNginxIngress(t *testing.T, executable string, cfg siteSettings) (int, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"logs", "temp"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	pair := fixture.TLS.Certificates[0]
	root := fixture.Certificate()
	fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	write("existing-site.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}))
	write("existing-site.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	existing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "原有站点 "+r.Header.Get("X-Forwarded-For"))
	}))
	t.Cleanup(existing.Close)
	sample, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "nginx-sites.conf"))
	if err != nil {
		t.Fatal(err)
	}
	portHTTP, portTLS := freeSitePort(t), freeSitePort(t)
	address := func(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }
	config := strings.NewReplacer("listen 443;", "listen "+address(portTLS)+";", "listen 80", "listen "+address(portHTTP),
		"127.0.0.1:9443", address(freeSitePort(t)), "127.0.0.1:8443", address(cfg.HTTPSPort),
		"127.0.0.1:8081", address(cfg.HTTPPort), "http://127.0.0.1:9000", existing.URL).Replace(string(sample))
	write("nginx.conf", []byte(config))
	args := []string{"-p", filepath.ToSlash(dir) + "/", "-c", "nginx.conf", "-g", "daemon off; master_process off;"}
	command := func(extra ...string) *exec.Cmd {
		cmd := exec.Command(executable, append(append([]string{}, args...), extra...)...)
		cmd.Dir = dir
		return cmd
	}
	if output, err := command("-t").CombinedOutput(); err != nil {
		t.Fatalf("Nginx 配置检查失败：%v %s", err, output)
	}
	cmd := command()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = command("-s", "quit").Run()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	waitFor(t, func() bool {
		c, e := net.DialTimeout("tcp", address(portHTTP), 100*time.Millisecond)
		if e != nil {
			return false
		}
		c.Close()
		return true
	})
	roots := x509.NewCertPool()
	roots.AddCert(root)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address(portTLS))
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := client.Get("https://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "原有站点 127.0.0.1" {
		t.Fatal("默认分流未访问原有站点", string(body), err)
	}
	return portHTTP, address(portTLS)
}
