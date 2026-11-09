package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/Sanjeever/tunnelquay/internal/protocol"
)

func (s *Server) listDeviceEndpoints(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	s.mu.RLock()
	d, exists := s.devices[id]
	p := s.peers[id]
	s.mu.RUnlock()
	if !exists {
		apiError(w, 404, "not_found", errors.New("设备不存在"))
		return
	}
	if d.Revoked {
		apiError(w, 409, "identity_revoked", errors.New("设备身份已撤销"))
		return
	}
	if p == nil || !d.Online {
		apiError(w, 409, "device_offline", errors.New("设备离线，无法读取端口"))
		return
	}
	if !protocol.Has(p.device.Capabilities, protocol.EndpointDiscoveryCapability) {
		apiError(w, 409, "unsupported_capability", errors.New("客户端不支持端口发现，请升级客户端或手动填写"))
		return
	}
	if !p.discovering.CompareAndSwap(false, true) {
		apiError(w, 409, "discovery_busy", errors.New("正在读取设备端口，请稍后重试"))
		return
	}
	defer p.discovering.Store(false)
	reply, err := s.request(p, protocol.Message{Type: "list_endpoints"}, protocol.EndpointDiscoveryTimeout+2*time.Second)
	if err != nil {
		apiError(w, 502, "discovery_failed", err)
		return
	}
	if reply.Type != "endpoints" || reply.Endpoints == nil || len(reply.Endpoints.Endpoints) > protocol.MaxEndpoints {
		apiError(w, 502, "invalid_response", errors.New("客户端返回的端口列表无效"))
		return
	}
	s.mu.RLock()
	current := s.peers[id] == p && !s.devices[id].Revoked
	s.mu.RUnlock()
	if !current {
		apiError(w, 409, "device_offline", errors.New("设备连接已变化，请重新读取端口"))
		return
	}
	respond(w, 200, reply.Endpoints)
}
