package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Sanjeever/tunnelquay/internal/store"
	"golang.org/x/net/websocket"
)

func TestSiteStreamingAndDisable(t *testing.T) {
	s := testServer(t)
	id, _ := testClient(t, s)
	backend := http.NewServeMux()
	backend.Handle("/socket", websocket.Handler(func(conn *websocket.Conn) {
		var message string
		for websocket.Message.Receive(conn, &message) == nil {
			if websocket.Message.Send(conn, message) != nil {
				return
			}
		}
	}))
	release := make(chan struct{})
	backend.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			fmt.Fprint(w, "data: last\n\n")
		case <-r.Context().Done():
		}
	})
	payload := bytes.Repeat([]byte("TunnelQuay"), 512<<10)
	backend.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		hash := sha256.New()
		if _, err := io.Copy(hash, r.Body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		fmt.Fprintf(w, "%x", hash.Sum(nil))
	})
	backend.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) })
	target := httptest.NewServer(backend)
	defer target.Close()
	cfg := siteConfig{Domain: "nas.example.com", DeviceID: id, Host: "127.0.0.1", TargetPort: target.Listener.Addr().(*net.TCPAddr).Port, Enabled: true}
	admin := deviceAdmin(t, s)
	s.mu.Lock()
	s.siteSettings.Suffix = "example.com"
	s.mu.Unlock()
	if r := admin("POST", "/api/sites", cfg); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	front := httptest.NewTLSServer(http.HandlerFunc(s.serveSite))
	defer front.Close()
	tr := front.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, front.Listener.Addr().String())
	}
	defer tr.CloseIdleConnections()
	browser := http.Client{Transport: tr, Timeout: 8 * time.Second}
	base := "https://" + cfg.Domain
	res, err := browser.Get(base + "/events")
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(res.Body)
	first, err := reader.ReadString('\n')
	close(release)
	if err != nil || first != "data: first\n" {
		t.Fatal(first, err)
	}
	last, err := io.ReadAll(reader)
	res.Body.Close()
	if err != nil || string(last) != "\ndata: last\n\n" {
		t.Fatal(string(last), err)
	}
	res, err = browser.Post(base+"/upload", "application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	sum, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || string(sum) != fmt.Sprintf("%x", sha256.Sum256(payload)) {
		t.Fatal("上传校验失败", err)
	}
	res, err = browser.Get(base + "/download")
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, res.Body)
	res.Body.Close()
	want := sha256.Sum256(payload)
	if err != nil || !bytes.Equal(hash.Sum(nil), want[:]) {
		t.Fatal("下载校验失败", err)
	}

	tlsConfig := tr.TLSClientConfig.Clone()
	tlsConfig.ServerName = cfg.Domain
	conn, err := tls.Dial("tcp", front.Listener.Addr().String(), tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	wsConfig, err := websocket.NewConfig("wss://"+cfg.Domain+"/socket", base)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := websocket.NewClient(wsConfig, conn)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if err := websocket.Message.Send(ws, "双向消息"); err != nil {
		t.Fatal(err)
	}
	var echo string
	if err := websocket.Message.Receive(ws, &echo); err != nil || echo != "双向消息" {
		t.Fatal(echo, err)
	}
	cfg.Enabled = false
	if r := admin("PUT", "/api/sites/"+cfg.Domain, cfg); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	err = websocket.Message.Receive(ws, &echo)
	if e, ok := err.(net.Error); err == nil || ok && e.Timeout() {
		t.Fatal("停用站点没有断开 WebSocket", err)
	}
	waitFor(t, func() bool { s.mu.RLock(); defer s.mu.RUnlock(); return len(s.connections) == 0 })
	if err := s.flushHistory(); err != nil {
		t.Fatal(err)
	}
	rows, total, err := s.Store.History(store.Filter{TunnelID: cfg.Domain, Protocol: "https", State: "history", Page: 1, Limit: 4})
	if err != nil || total != 4 || len(rows) != 4 || rows[0].Result != "interrupted" || rows[0].Up == 0 || rows[0].Down == 0 {
		t.Fatal("站点历史未记录中断与双向流量", rows, err)
	}
}
