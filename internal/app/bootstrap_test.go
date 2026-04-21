package app

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestHealthzReturns200(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, err := StartForTest(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}

	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
}

func TestGracefulShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	addr, err := StartForTest(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}

	// 确认服务正常
	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()

	// 触发 shutdown
	cancel()

	// 等待一小段时间让 shutdown 完成
	time.Sleep(100 * time.Millisecond)

	// shutdown 后应该无法连接
	client := &http.Client{Timeout: 200 * time.Millisecond}
	_, err = client.Get("http://" + addr + "/healthz")
	if err == nil {
		t.Error("expected connection error after shutdown, got nil")
	}
}
