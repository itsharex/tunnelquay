//go:build linux || darwin

package client

import (
	"context"
	"os"
	"runtime"

	gnet "github.com/shirou/gopsutil/v4/net"
)

func endpointConnections(ctx context.Context) ([]gnet.ConnectionStat, []string, error) {
	var connections []gnet.ConnectionStat
	var err error
	var warnings []string
	if runtime.GOOS == "darwin" {
		connections, err = gnet.ConnectionsWithContext(ctx, "inet")
		if os.Geteuid() != 0 {
			warnings = append(warnings, "端口列表限于当前用户有权查看的进程")
		}
	} else {
		connections, err = gnet.ConnectionsWithoutUidsWithContext(ctx, "inet")
	}
	return connections, warnings, err
}
