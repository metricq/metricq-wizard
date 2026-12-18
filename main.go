package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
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
	handler, err := newHandler(svc, cfg)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: cfg.ListenAddr, Handler: handler, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("metricq-wizard listening on %s", cfg.ListenAddr)
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// newHandler wires API, assets and UI behind authentication; the browser
// tests use it too.
func newHandler(svc *service, cfg config) (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", svc.handleHealth)
	mux.HandleFunc("/prometheus", svc.handlePrometheus)
	mux.HandleFunc("/api/session", handleSession)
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
			return nil, fmt.Errorf("invalid WEB_DIR %q", cfg.WebDir)
		}
		frontend = os.DirFS(cfg.WebDir)
		devFrontend = true
	} else {
		sub, _ := fs.Sub(embedded, "web")
		frontend = sub
	}
	assets := newStaticAssets(frontend, devFrontend)
	for _, asset := range []string{"/workspace.js", "/workbench.js", "/app.css", "/design.css", "/theme.css", "/live.js", "/combinator.js", "/topology.js", "/ui.js", "/metricq-logo.png"} {
		mux.Handle(asset, assets)
	}
	mux.Handle("/vendor/", assets)
	uiHandler, err := newUI(svc, assets)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize UI templates: %w", err)
	}
	mux.Handle("/", uiHandler)
	auth, err := newAuthenticator(cfg.Users, cfg.HtpasswdFile, cfg.UserHeader)
	if err != nil {
		return nil, fmt.Errorf("invalid user configuration: %w", err)
	}
	if auth.enabled() {
		log.Printf("basic auth enabled for %d users", len(auth.users))
	}
	return logging(assets.withBuild(auth.wrap(sameSite(mux)))), nil
}
