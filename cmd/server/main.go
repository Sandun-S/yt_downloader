package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sandun/yt_downloader/internal/config"
	"github.com/sandun/yt_downloader/internal/downloader"
	"github.com/sandun/yt_downloader/internal/scheduler"
	"github.com/sandun/yt_downloader/internal/store"
	"github.com/sandun/yt_downloader/internal/web"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	if err := os.MkdirAll(cfg.DownloadDir, 0o755); err != nil {
		log.Fatalf("create download dir: %v", err)
	}

	st, err := store.Open(cfg.DataDir, cfg.NightStart, cfg.NightEnd)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if err := st.ResetInterruptedJobs(); err != nil {
		log.Printf("warn: reset interrupted jobs: %v", err)
	}

	runner := &downloader.Runner{
		BinPath:     cfg.YTDLPPath,
		DataDir:     cfg.DataDir,
		DownloadDir: cfg.DownloadDir,
	}

	sched := scheduler.New(st, runner, cfg.Location, cfg.TimeZone)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	go sched.Start(ctx)

	srv := web.NewServer(cfg, st, sched, runner)
	httpSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	log.Printf("YT Night Queue listening on :%s (window %s-%s %s, downloads -> %s)",
		cfg.Port, cfg.NightStart, cfg.NightEnd, cfg.TimeZone, cfg.DownloadDir)

	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server: %v", err)
	}
}
