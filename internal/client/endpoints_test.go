package client

import (
	"context"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/Sanjeever/tunnelquay/internal/protocol"
	gnet "github.com/shirou/gopsutil/v4/net"
)

func TestNormalizeEndpoints(t *testing.T) {
	connections := []gnet.ConnectionStat{
		{Family: syscall.AF_INET, Type: syscall.SOCK_STREAM, Status: "LISTEN", Laddr: gnet.Addr{IP: "0.0.0.0", Port: 8080}, Pid: 42},
		{Family: syscall.AF_INET, Type: syscall.SOCK_STREAM, Status: "LISTEN", Laddr: gnet.Addr{IP: "0.0.0.0", Port: 8080}, Pid: 41},
		{Family: syscall.AF_INET6, Type: syscall.SOCK_STREAM, Status: "LISTEN", Laddr: gnet.Addr{IP: "*", Port: 8080}},
		{Family: syscall.AF_INET, Type: syscall.SOCK_DGRAM, Laddr: gnet.Addr{IP: "192.168.1.10", Port: 53}},
		{Family: syscall.AF_INET, Type: syscall.SOCK_STREAM, Status: "ESTABLISHED", Laddr: gnet.Addr{IP: "127.0.0.1", Port: 1234}},
		{Family: syscall.AF_INET, Type: syscall.SOCK_DGRAM, Laddr: gnet.Addr{IP: "127.0.0.1", Port: 4567}, Raddr: gnet.Addr{IP: "127.0.0.1", Port: 53}},
		{Family: syscall.AF_INET, Type: syscall.SOCK_DGRAM, Laddr: gnet.Addr{IP: "224.0.0.1", Port: 5353}},
		{Family: syscall.AF_INET, Type: syscall.SOCK_DGRAM, Laddr: gnet.Addr{IP: "127.0.0.1", Port: 8080}},
		{Family: syscall.AF_INET6, Type: syscall.SOCK_DGRAM, Laddr: gnet.Addr{IP: "fe80::1%eth0", Port: 5353}},
	}
	items, pids := normalizeEndpoints(connections)
	if len(items) != 5 {
		t.Fatalf("端点去重或连接过滤失败：%+v", items)
	}
	want := []protocol.Endpoint{
		{Family: "ipv4", Protocol: "udp", BindAddress: "192.168.1.10", Host: "192.168.1.10", Port: 53},
		{Family: "ipv6", Protocol: "udp", BindAddress: "fe80::1%eth0", Host: "fe80::1%eth0", Port: 5353},
		{Family: "ipv4", Protocol: "tcp", BindAddress: "0.0.0.0", Host: "127.0.0.1", Port: 8080},
		{Family: "ipv6", Protocol: "tcp", BindAddress: "::", Host: "::1", Port: 8080},
		{Family: "ipv4", Protocol: "udp", BindAddress: "127.0.0.1", Host: "127.0.0.1", Port: 8080},
	}
	for i := range want {
		if items[i] != want[i] {
			t.Fatalf("目标地址或协议错误：%+v，期望 %+v", items[i], want[i])
		}
	}
	if pids[want[2]] != 41 {
		t.Fatal("相同端点的进程选择不稳定")
	}
}

func TestCollectLiveEndpoints(t *testing.T) {
	for _, family := range []string{"4", "6"} {
		t.Run("IPv"+family, func(t *testing.T) {
			host := "127.0.0.1"
			if family == "6" {
				host = "::1"
			}
			listener, err := net.Listen("tcp"+family, net.JoinHostPort(host, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			udp, err := net.ListenPacket("udp"+family, net.JoinHostPort(host, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer udp.Close()
			ctx, cancel := context.WithTimeout(context.Background(), protocol.EndpointDiscoveryTimeout)
			defer cancel()
			snapshot, err := collectEndpoints(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, target := range []struct {
				network string
				port    int
			}{{"tcp", listener.Addr().(*net.TCPAddr).Port}, {"udp", udp.LocalAddr().(*net.UDPAddr).Port}} {
				found := false
				for _, item := range snapshot.Endpoints {
					if item.Host == host && int(item.Port) == target.port && item.Protocol == target.network {
						found = true
						if strings.TrimSpace(item.ProcessName) == "" {
							t.Errorf("未读取到自身进程名称：%+v", item)
						}
					}
				}
				if !found {
					t.Errorf("未发现真实监听 %s %s:%d，警告：%v", target.network, host, target.port, snapshot.Warnings)
				}
			}
		})
	}
}

func TestWildcardEndpointDisappearsAfterClose(t *testing.T) {
	for _, tc := range []struct{ network, bind, host string }{
		{"tcp4", "0.0.0.0", "127.0.0.1"},
		{"tcp6", "::", "::1"},
	} {
		t.Run(tc.network, func(t *testing.T) {
			listener, err := net.Listen(tc.network, net.JoinHostPort(tc.bind, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			port := listener.Addr().(*net.TCPAddr).Port
			ctx, cancel := context.WithTimeout(context.Background(), protocol.EndpointDiscoveryTimeout)
			defer cancel()
			for _, active := range []bool{true, false} {
				if !active {
					if err := listener.Close(); err != nil {
						t.Fatal(err)
					}
				}
				snapshot, err := collectEndpoints(ctx)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, item := range snapshot.Endpoints {
					if item.Protocol == "tcp" && int(item.Port) == port && item.BindAddress == tc.bind {
						found = true
						if item.Host != tc.host {
							t.Errorf("通配绑定未转换为回环目标：%+v", item)
						}
					}
				}
				if found != active {
					t.Fatalf("端口快照未随监听启停更新，监听=%v，发现=%v", active, found)
				}
			}
		})
	}
}
