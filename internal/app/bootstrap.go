package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// StartForTest 启动一个最小 HTTP 服务，用于测试。
// 返回实际监听地址。ctx 取消时触发 graceful shutdown。
func StartForTest(ctx context.Context, listenAddr string) (string, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", fmt.Errorf("listen: %w", err)
	}

	srv := &http.Server{
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 300 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	go srv.Serve(ln)

	return ln.Addr().String(), nil
}
