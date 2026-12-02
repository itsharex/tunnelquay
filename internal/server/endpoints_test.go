package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/Sanjeever/tunnelquay/internal/protocol"
	"github.com/Sanjeever/tunnelquay/internal/store"
)

func TestDeviceEndpointDiscovery(t *testing.T) {
	s := testServer(t)
	id, cancel := testClient(t, s)
	admin := deviceAdmin(t, s)
	path := "/api/devices/" + id + "/endpoints"
	unauthorized := httptest.NewRecorder()
	s.Handler().ServeHTTP(unauthorized, httptest.NewRequest("GET", path, nil))
	if unauthorized.Code != 401 {
		t.Fatal("发现接口未要求管理员登录")
	}
	target := tcpTarget(t, "discovery")
	res := admin("GET", path, nil)
	if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("端口发现失败：%d %s", res.Code, res.Body.String())
	}
	var snapshot protocol.EndpointSnapshot
	if err := json.Unmarshal(res.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range snapshot.Endpoints {
		if item.Protocol == "tcp" && item.Host == "127.0.0.1" && int(item.Port) == target.Addr().(*net.TCPAddr).Port {
			found = true
		}
	}
	if !found || snapshot.CollectedAt.IsZero() {
		t.Fatalf("控制通道未返回真实目标：%+v", snapshot)
	}
	if res := admin("GET", "/api/devices/missing/endpoints", nil); res.Code != 404 {
		t.Fatal("不存在设备未返回 404")
	}
	s.mu.RLock()
	p := s.peers[id]
	s.mu.RUnlock()
	p.discovering.Store(true)
	if res := admin("GET", path, nil); res.Code != 409 {
		t.Fatal("重复发现请求未受限")
	}
	p.discovering.Store(false)
	s.mu.Lock()
	caps := p.device.Capabilities
	p.device.Capabilities = []string{"tcp", "udp"}
	s.mu.Unlock()
	if res := admin("GET", path, nil); res.Code != 409 {
		t.Fatal("旧客户端未返回能力不支持")
	}
	s.mu.Lock()
	p.device.Capabilities = caps
	s.mu.Unlock()
	cancel()
	waitFor(t, func() bool { s.mu.RLock(); defer s.mu.RUnlock(); return !s.devices[id].Online })
	if res := admin("GET", path, nil); res.Code != 409 {
		t.Fatal("离线设备发现未返回 409")
	}
}

func TestEndpointDiscoveryFailureResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
		want int
	}{
		{"客户端采集失败", "error", 502},
		{"缺少结果", "invalid", 502},
		{"超过结果上限", "oversize", 502},
		{"设备会话变化", "reconnected", 409},
		{"设备断线", "disconnected", 502},
		{"请求超时", "timeout", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := &heartbeatWire{messages: make(chan protocol.Message, 1)}
				d := store.Device{ID: "discovery-test", Online: true, Capabilities: protocol.Capabilities}
				p := &peer{control: &protocol.Codec{RW: wire}, done: make(chan struct{}), device: d}
				s := &Server{ctx: context.Background(), peers: map[string]*peer{d.ID: p}, devices: map[string]store.Device{d.ID: d}}
				req := httptest.NewRequest("GET", "/", nil)
				req.SetPathValue("id", d.ID)
				res := httptest.NewRecorder()
				done := make(chan struct{})
				go func() { defer close(done); s.listDeviceEndpoints(res, req) }()
				request := <-wire.messages
				reply := protocol.Message{Type: "endpoints", ID: request.ID, Endpoints: &protocol.EndpointSnapshot{Endpoints: []protocol.Endpoint{}}}
				switch tc.mode {
				case "error":
					reply.Error = "读取端口失败"
				case "invalid":
					reply.Endpoints = nil
				case "oversize":
					reply.Endpoints.Endpoints = make([]protocol.Endpoint, protocol.MaxEndpoints+1)
				case "reconnected":
					s.mu.Lock()
					delete(s.peers, d.ID)
					s.mu.Unlock()
				case "disconnected":
					close(p.done)
				}
				if tc.mode != "timeout" && tc.mode != "disconnected" {
					pending, ok := p.pending.Load(request.ID)
					if !ok {
						t.Fatal("发现请求未登记")
					}
					pending.(chan protocol.Message) <- reply
				}
				<-done
				if res.Code != tc.want {
					t.Fatalf("错误响应不符：%d %s", res.Code, res.Body.String())
				}
				if p.discovering.Load() {
					t.Fatal("失败后未释放发现名额")
				}
				if _, exists := p.pending.Load(request.ID); exists {
					t.Fatal("失败后请求仍保留在等待队列")
				}
			})
		})
	}
}
