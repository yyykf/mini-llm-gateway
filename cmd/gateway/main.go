package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yyykf/mini-llm-gateway/internal/app"
	"github.com/yyykf/mini-llm-gateway/internal/config"
)

func main() {
	configPath := flag.String("config", "configs/config.yaml", "配置文件路径")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("加载配置失败", "path", *configPath, "error", err)
		os.Exit(1)
	}

	handler, res, err := app.Build(cfg)
	if err != nil {
		slog.Error("构建服务失败", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Handler:      handler,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	ln, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		slog.Error("监听失败", "addr", cfg.Server.Listen, "error", err)
		os.Exit(1)
	}
	slog.Info("网关已启动", "addr", ln.Addr().String())

	// graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 定期清理过期 session 并同步指标
	app.StartCleanupLoop(ctx, res.Store, res.Metrics, 30*time.Second)

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("服务异常退出", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("收到关闭信号，开始优雅退出...")

	shutdownTimeout := cfg.Server.ShutdownTimeout
	if shutdownTimeout == 0 {
		shutdownTimeout = 10 * time.Second
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("优雅退出超时", "error", err)
		os.Exit(1)
	}
	slog.Info("网关已退出")
	fmt.Println()
}
