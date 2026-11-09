package server

import (
	"encoding/json"
	"net"
	"net/http/httptest"
	"testing"

	"github.com/Sanjeever/tunnelquay/internal/protocol"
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
