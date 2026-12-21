package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/editor"
	fmfs "github.com/khotiburrahman/fileman-openwrt/internal/fs"
	"github.com/khotiburrahman/fileman-openwrt/internal/httpapi"
	"github.com/khotiburrahman/fileman-openwrt/internal/perms"
	"github.com/khotiburrahman/fileman-openwrt/internal/registry"
	"github.com/khotiburrahman/fileman-openwrt/internal/transfer"
)

const version = "1.0.0"

func main() {
	cfgPath := flag.String("config", "/etc/fileman-openwrt/config.json", "path to config.json")
	listenOverride := flag.String("listen", "", "override listen address")
	rootOverride := flag.String("root", "", "override root path")
	showVer := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVer {
		fmt.Println("fileman-openwrt", version)
		return
	}

	store, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config error: %v", err)
	}
	if *listenOverride != "" || *rootOverride != "" {
		store.ApplyOverrides(*listenOverride, *rootOverride)
	}
	cfg := store.Get()

	reg := registry.New()
	// Modul tambahan di folder modules/ dapat didaftarkan di sini: reg.Add(...)

	api := httpapi.New(
		version,
		store,
		fmfs.New(store),
		editor.New(store),
		transfer.New(store),
		perms.New(),
		reg,
	)

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("fileman-openwrt %s listening on http://%s (root=%s, config=%s)", version, cfg.Listen, cfg.RootPath, *cfgPath)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		log.Fatalf("server error: %v", err)
	case sig := <-sigCh:
		log.Printf("shutting down (%v)", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}
