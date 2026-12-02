package client

import (
	"context"
	"errors"
	"syscall"
	"testing"
)

func TestEndpointTableReportsNativeErrorAndCancellation(t *testing.T) {
	proc := ipHelper.NewProc("GetExtendedTcpTable")
	if _, err := endpointTable(context.Background(), proc, syscall.AF_UNSPEC, 3); err == nil {
		t.Fatal("无效地址族的系统查询错误被忽略")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := endpointTable(ctx, proc, syscall.AF_INET, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后仍执行端点查询：%v", err)
	}
}
