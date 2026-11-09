package client

import (
	"context"
	"net/netip"
	"sort"
	"syscall"
	"time"

	"github.com/Sanjeever/tunnelquay/internal/protocol"
	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

func (c *Client) discoverEndpoints(ctx context.Context, codec *protocol.Codec, id string) {
	defer c.discovering.Store(false)
	ctx, cancel := context.WithTimeout(ctx, protocol.EndpointDiscoveryTimeout)
	defer cancel()
	snapshot, err := collectEndpoints(ctx)
	reply := protocol.Message{Type: "endpoints", ID: id, Endpoints: snapshot}
	if err != nil {
		reply.Code, reply.Error = "discovery_failed", "读取设备端口失败："+err.Error()
	}
	if err := codec.Send(reply); err != nil {
		if closer, ok := codec.RW.(interface{ Close() error }); ok {
			closer.Close()
		}
	}
}

func collectEndpoints(ctx context.Context) (*protocol.EndpointSnapshot, error) {
	connections, warnings, err := endpointConnections(ctx)
	if err != nil {
		return nil, err
	}
	items, pids := normalizeEndpoints(connections)
	snapshot := &protocol.EndpointSnapshot{CollectedAt: time.Now().UTC(), Endpoints: items, Warnings: warnings}
	if len(items) > protocol.MaxEndpoints {
		snapshot.Truncated = true
		snapshot.Endpoints = items[:protocol.MaxEndpoints]
	}
	names := make(map[int32]string)
	missingNames := false
	for i := range snapshot.Endpoints {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pid := pids[snapshot.Endpoints[i]]
		name, known := names[pid]
		if !known && pid > 0 {
			p := &process.Process{Pid: pid}
			name, err = p.NameWithContext(ctx)
			if err != nil {
				name = ""
			}
			runes := []rune(name)
			name = string(runes[:min(len(runes), 64)])
			names[pid] = name
		}
		if name == "" {
			missingNames = true
		}
		snapshot.Endpoints[i].ProcessName = name
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if missingNames {
		snapshot.Warnings = append(snapshot.Warnings, "部分进程名称无法读取")
	}
	return snapshot, nil
}

func normalizeEndpoints(connections []gnet.ConnectionStat) ([]protocol.Endpoint, map[protocol.Endpoint]int32) {
	pids := make(map[protocol.Endpoint]int32)
	for _, conn := range connections {
		if conn.Laddr.Port == 0 || conn.Laddr.Port > 65535 {
			continue
		}
		network := ""
		switch {
		case conn.Type == syscall.SOCK_STREAM && conn.Status == "LISTEN":
			network = "tcp"
		case conn.Type == syscall.SOCK_DGRAM && conn.Raddr.Port == 0:
			network = "udp"
		default:
			continue
		}
		family := "ipv4"
		if conn.Family == syscall.AF_INET6 {
			family = "ipv6"
		} else if conn.Family != syscall.AF_INET {
			continue
		}
		bind := conn.Laddr.IP
		if bind == "*" {
			bind = "0.0.0.0"
			if family == "ipv6" {
				bind = "::"
			}
		}
		addr, err := netip.ParseAddr(bind)
		if err != nil || addr.IsMulticast() {
			continue
		}
		host := addr.String()
		if addr.IsUnspecified() {
			host = "127.0.0.1"
			if family == "ipv6" {
				host = "::1"
			}
		}
		item := protocol.Endpoint{Family: family, BindAddress: addr.String(), Host: host, Port: uint16(conn.Laddr.Port), Protocol: network}
		if previous, exists := pids[item]; !exists || conn.Pid > 0 && (previous == 0 || conn.Pid < previous) {
			pids[item] = conn.Pid
		}
	}
	items := make([]protocol.Endpoint, 0, len(pids))
	for item := range pids {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		if a.Family != b.Family {
			return a.Family < b.Family
		}
		return a.BindAddress < b.BindAddress
	})
	return items, pids
}
