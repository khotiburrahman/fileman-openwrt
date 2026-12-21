package main

import (
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/httpapi"
	"github.com/khotiburrahman/fileman-openwrt/internal/registry"
	"github.com/khotiburrahman/fileman-openwrt/web"
)

func main() {
	cfgPath := flag.String("config", config.DefaultPath, "path ke config.json")
	flag.Parse()

	store, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("gagal memuat config %s: %v", *cfgPath, err)
	}
	cfg := store.Get()

	reg := registry.New()
	// Daftarkan modul tambahan dari folder modules/ di sini.

	webFS, err := fs.Sub(web.Assets, ".")
	if err != nil {
		log.Fatalf("gagal memuat aset web: %v", err)
	}

	api := httpapi.New(store, reg, webFS)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		_ = srv.Close()
	}()

	log.Printf("fileman-openwrt aktif di http://%s (root=%s, config=%s)", cfg.Listen, cfg.RootPath, *cfgPath)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server berhenti: %v", err)
	}
}