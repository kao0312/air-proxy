package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

var startTime = time.Now()

// HandleModels — GET /v1/models, OpenAI-compatible static list.
func HandleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteError(w, VendorOpenAI, http.StatusMethodNotAllowed, OAIErrInvalidRequest, "Method not allowed", "", "")
		return
	}
	data, err := BuildModelListJSON()
	if err != nil {
		WriteError(w, VendorOpenAI, http.StatusInternalServerError, OAIErrAPI,
			"Failed to build model list: "+err.Error(), "", "")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// HandleHealth — GET /health, used by load balancers / k8s probes.
func HandleHealth(w http.ResponseWriter, r *http.Request) {
	upstreamOK := false
	if client, err := GetHTTPClient(); err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "HEAD", UpstreamHost+"/", nil)
		req.Header.Set("User-Agent", GrazieAgentJSON)
		if resp, err := client.Do(req); err == nil {
			upstreamOK = resp.StatusCode < 500
			resp.Body.Close()
		}
	}

	out := map[string]interface{}{
		"status":             "ok",
		"upstream_reachable": upstreamOK,
		"cache_size":         0,
		"uptime_seconds":     int64(time.Since(startTime).Seconds()),
	}
	if tokenCache != nil {
		out["cache_size"] = tokenCache.Size()
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
