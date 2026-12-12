package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"
)

//go:embed web/*
var embedded embed.FS

func main() {
	cfg := configFromEnv()
	ctx := context.Background()
	svc, err := newService(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer svc.Close()
	// discovery answers are the wizard's own state: ask the clients right
	// away instead of showing none until the first health scan
	go func() {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := svc.discover(dctx); err != nil {
			log.Printf("discovery at start: %v", err)
		}
	}()
	svc.startHealthScheduler(ctx)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", svc.handleHealth)
	mux.HandleFunc("/prometheus", svc.handlePrometheus)
	mux.HandleFunc("/api/metrics", svc.handleMetrics)
	mux.HandleFunc("/api/metrics/", svc.handleMetric)
	mux.HandleFunc("/api/lifecycle", svc.handleLifecycle)
	mux.HandleFunc("/api/live", svc.handleLive)
	mux.HandleFunc("/api/clients", svc.handleClients)
	mux.HandleFunc("/api/clients/", svc.handleClient)
	mux.HandleFunc("/api/databases", svc.handleDatabases)
	mux.HandleFunc("/api/combinators", svc.handleCombinators)
	mux.HandleFunc("/api/combinators/", svc.handleCombinators)
	mux.HandleFunc("/api/sources", svc.handleSources)
	mux.HandleFunc("/api/sources/", svc.handleSource)
	mux.HandleFunc("/api/issues", svc.handleIssues)
	mux.HandleFunc("/api/issues/", svc.handleIssues)
	mux.HandleFunc("/api/changes", svc.handleChanges)
	mux.HandleFunc("/api/changes/", svc.handleChanges)
	var frontend fs.FS
	devFrontend := false
	if cfg.WebDir != "" {
		if st, e := os.Stat(cfg.WebDir); e != nil || !st.IsDir() {
			log.Fatalf("invalid WEB_DIR %q", cfg.WebDir)
		}
		frontend = os.DirFS(cfg.WebDir)
		devFrontend = true
	} else {
		sub, _ := fs.Sub(embedded, "web")
		frontend = sub
	}
	assets := spaFiles(frontend, devFrontend)
	for _, asset := range []string{"/workspace.js", "/workbench.js", "/app.css", "/design.css", "/theme.css", "/live.js", "/combinator.js", "/topology.js", "/ui.js", "/metricq-logo.png"} {
		mux.Handle(asset, assets)
	}
	mux.Handle("/vendor/", assets)
	uiHandler, err := newUI(svc, frontend)
	if err != nil {
		log.Fatalf("failed to initialize UI templates: %v", err)
	}
	mux.Handle("/", uiHandler)
	auth, err := newAuthenticator(cfg.Users, cfg.HtpasswdFile, cfg.UserHeader)
	if err != nil {
		log.Fatalf("invalid user configuration: %v", err)
	}
	if auth.enabled() {
		log.Printf("basic auth enabled for %d users", len(auth.users))
	}
	server := &http.Server{Addr: cfg.ListenAddr, Handler: logging(auth.wrap(sameSite(mux))), ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("metricq-wizard listening on %s", cfg.ListenAddr)
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
