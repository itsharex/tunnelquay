package protocol

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestNegotiationAndOptionalFields(t *testing.T) {
	h := Hello{Protocols: []int{Version}, Capabilities: Capabilities}
	if err := Negotiate(h); err != nil {
		t.Fatal(err)
	}
	h.Protocols = []int{999}
	if Negotiate(h) == nil {
		t.Fatal("应拒绝不兼容协议")
	}
	h.Protocols = []int{Version}
	h.Capabilities = []string{"tcp"}
	if Negotiate(h) == nil {
		t.Fatal("应拒绝缺少必要能力")
	}
	var b bytes.Buffer
	payload := []byte(`{"type":"ping","future_optional":true}`)
	binary.Write(&b, binary.BigEndian, uint32(len(payload)))
	b.Write(payload)
	var m Message
	if err := Read(&b, &m); err != nil || m.Type != "ping" {
		t.Fatalf("可选字段兼容失败：%v", err)
	}
	b.Reset()
	binary.Write(&b, binary.BigEndian, uint32(MaxFrame+1))
	if Read(&b, &m) == nil {
		t.Fatal("应拒绝过大消息")
	}
}

func TestEndpointDiscoveryIsOptionalAndFitsFrame(t *testing.T) {
	old := []string{"tcp", "udp", "upgrade-v1"}
	if err := Negotiate(Hello{Protocols: []int{Version}, Capabilities: old}); err != nil {
		t.Fatal("端口发现不能成为接入必要能力", err)
	}
	if Has(NegotiateCapabilities(old), EndpointDiscoveryCapability) {
		t.Fatal("旧客户端协商出未声明的端口发现能力")
	}
	snapshot := &EndpointSnapshot{Endpoints: make([]Endpoint, MaxEndpoints)}
	for i := range snapshot.Endpoints {
		snapshot.Endpoints[i] = Endpoint{Family: "ipv6", BindAddress: "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff%1234567890", Host: "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff%1234567890", Port: 65535, Protocol: "tcp", ProcessName: strings.Repeat("测", 64)}
	}
	var buf bytes.Buffer
	if err := Write(&buf, Message{Type: "endpoints", Endpoints: snapshot}); err != nil {
		t.Fatal("最大端口列表超过控制帧上限", err)
	}
}
