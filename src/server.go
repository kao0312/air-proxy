package proxy

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func cors(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

// route dispatches by exact path or prefix where Go's mux can't (Google's :action suffix).
func route(mux *http.ServeMux) {
	// Anthropic
	mux.HandleFunc("/v1/messages", cors(HandleAnthropicMessages))
	mux.HandleFunc("/v1/messages/count_tokens", cors(HandleAnthropicMessages))

	// OpenAI
	mux.HandleFunc("/v1/chat/completions", cors(HandleOpenAIChat))
	mux.HandleFunc("/v1/responses", cors(HandleOpenAIResponses))

	// xAI
	mux.HandleFunc("/xai/v1/responses", cors(HandleXAI))

	// Google: /v1beta/models/{model}:{action} — we handle the prefix manually.
	mux.HandleFunc("/v1beta/models/", cors(HandleGoogle))

	// Meta
	mux.HandleFunc("/v1/models", cors(HandleModels))
	mux.HandleFunc("/health", cors(HandleHealth))

	// Catch-all 404 with vendor-best-effort response.
	mux.HandleFunc("/", cors(handleNotFound))
}

func handleNotFound(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"air-proxy","status":"ok"}`))
		return
	}

	// Pick a sensible vendor schema based on URL prefix.
	vendor := VendorOpenAI
	switch {
	case strings.HasPrefix(r.URL.Path, "/v1/messages"):
		vendor = VendorAnthropic
	case strings.HasPrefix(r.URL.Path, "/v1beta"):
		vendor = VendorGoogle
	}
	WriteError(w, vendor, http.StatusNotFound, "not_found_error",
		"Path "+r.URL.Path+" not found.", "", "")
}

func Run() {
	InitConfig()
	InitLogger()
	InitModels()

	var store *Store
	if StoreEnabled {
		s, err := NewStore()
		if err != nil {
			Log.Error("STORE", "Failed to open SQLite store: %v — continuing without persistence", err)
		} else {
			store = s
		}
	}

	InitCache(store)

	refresher := NewRefresher()
	refresher.Start()

	// Build the upstream HTTP client eagerly so a misconfigured proxy fails at startup.
	if _, err := GetHTTPClient(); err != nil {
		Log.Error("CLIENT", "Upstream client init failed: %v", err)
		os.Exit(1)
	}
	if UpstreamProxy != "" {
		Log.Success("CLIENT", "Upstream client using proxy %s", UpstreamProxy)
	} else {
		Log.Info("CLIENT", "Upstream client using direct connection (UPSTREAM_PROXY unset)")
	}
	Log.Info("UPSTREAM", "Host: %s", UpstreamHost)

	mux := http.NewServeMux()
	route(mux)

	srv := &http.Server{
		Addr:              ":" + Port,
		Handler:           mux,
		ReadHeaderTimeout: 30 * time.Second,
		// No write timeout: SSE responses can be long.
	}

	Log.Success("SERVER", "air-proxy listening on :%s", Port)

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		Log.Error("SERVER", "Server error: %v", err)
	case sig := <-sigCh:
		Log.Info("SERVER", "Received signal %v, shutting down", sig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)

	refresher.Stop()
	if store != nil {
		_ = store.Close()
	}

	Log.Success("SERVER", "Shutdown complete")
}
