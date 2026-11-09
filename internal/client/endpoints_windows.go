package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"syscall"
	"unsafe"

	gnet "github.com/shirou/gopsutil/v4/net"
	"golang.org/x/sys/windows"
)

var ipHelper = windows.NewLazySystemDLL("iphlpapi.dll")

func endpointConnections(ctx context.Context) ([]gnet.ConnectionStat, []string, error) {
	var result []gnet.ConnectionStat
	var warnings []string
	for _, family := range []uint32{syscall.AF_INET, syscall.AF_INET6} {
		for _, network := range []string{"tcp", "udp"} {
			procName, tableClass := "GetExtendedTcpTable", uintptr(3)
			if network == "udp" {
				procName, tableClass = "GetExtendedUdpTable", 1
			}
			buf, err := endpointTable(ctx, ipHelper.NewProc(procName), family, tableClass)
			if err != nil {
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				version := 4
				if family == syscall.AF_INET6 {
					version = 6
				}
				warnings = append(warnings, fmt.Sprintf("无法读取 %s IPv%d 端口：%v", network, version, err))
				continue
			}
			reader := bytes.NewReader(buf[4:])
			for range binary.LittleEndian.Uint32(buf[:4]) {
				conn := gnet.ConnectionStat{Family: family, Type: syscall.SOCK_STREAM, Status: "LISTEN"}
				if network == "udp" {
					conn.Type, conn.Status = syscall.SOCK_DGRAM, ""
				}
				var port, pid uint32
				var addr netip.Addr
				switch {
				case family == syscall.AF_INET && network == "tcp":
					var row struct {
						State           uint32
						Address         [4]byte
						Port            uint32
						Remote          [4]byte
						RemotePort, PID uint32
					}
					err = binary.Read(reader, binary.LittleEndian, &row)
					if row.State != 2 && err == nil {
						continue
					}
					addr, port, pid = netip.AddrFrom4(row.Address), row.Port, row.PID
				case family == syscall.AF_INET6 && network == "tcp":
					var row struct {
						Address                             [16]byte
						Scope, Port                         uint32
						Remote                              [16]byte
						RemoteScope, RemotePort, State, PID uint32
					}
					err = binary.Read(reader, binary.LittleEndian, &row)
					if row.State != 2 && err == nil {
						continue
					}
					addr, port, pid = scopedEndpointAddress(row.Address, row.Scope), row.Port, row.PID
				case family == syscall.AF_INET:
					var row struct {
						Address   [4]byte
						Port, PID uint32
					}
					err = binary.Read(reader, binary.LittleEndian, &row)
					addr, port, pid = netip.AddrFrom4(row.Address), row.Port, row.PID
				default:
					var row struct {
						Address          [16]byte
						Scope, Port, PID uint32
					}
					err = binary.Read(reader, binary.LittleEndian, &row)
					addr, port, pid = scopedEndpointAddress(row.Address, row.Scope), row.Port, row.PID
				}
				if err != nil {
					return nil, nil, fmt.Errorf("读取系统端点表失败：%w", err)
				}
				conn.Laddr = gnet.Addr{IP: addr.String(), Port: uint32(uint16(port&0xff)<<8 | uint16(port>>8&0xff))}
				conn.Pid = int32(pid)
				result = append(result, conn)
			}
		}
	}
	if len(warnings) == 4 {
		return nil, nil, errors.New("系统端点查询均失败：" + warnings[0])
	}
	return result, warnings, nil
}

func endpointTable(ctx context.Context, proc *windows.LazyProc, family uint32, tableClass uintptr) ([]byte, error) {
	var size uint32 = 4096
	for range 3 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if size > 8<<20 {
			return nil, errors.New("系统端点表超过 8 MiB")
		}
		buf := make([]byte, size)
		code, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tableClass, 0)
		if code == 0 {
			return buf, nil
		}
		if syscall.Errno(code) != windows.ERROR_INSUFFICIENT_BUFFER {
			return nil, syscall.Errno(code)
		}
		size += 4096
	}
	return nil, errors.New("系统端点表持续变化，请重试")
}

func scopedEndpointAddress(raw [16]byte, scope uint32) netip.Addr {
	addr := netip.AddrFrom16(raw)
	if scope != 0 {
		addr = addr.WithZone(strconv.FormatUint(uint64(scope), 10))
	}
	return addr
}
