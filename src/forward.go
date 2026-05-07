package proxy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// extractToken pulls the client_token JWT from one of the supported headers
// (Authorization: Bearer / x-api-key / Grazie-Authenticate-JWT / x-goog-api-key)
// or the ?key= query parameter (Google). Returns "" if nothing is found.
func extractToken(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); auth != "" {
		if strings.HasPrefix(auth, "Bearer ") {
			t := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			if t != "" {
				return t
			}
		}
	}
	if v := strings.TrimSpace(r.Header.Get("x-api-key")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.Header.Get("Grazie-Authenticate-JWT")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.Header.Get("x-goog-api-key")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.URL.Query().Get("key")); v != "" {
		return v
	}
	return ""
}

// allowedRespHeaders lists response headers we propagate from upstream → client.
// Anything else (Connection, Content-Length, Grazie-*, X-Forwarded-*, Set-Cookie…) is dropped.
var allowedRespHeaders = map[string]bool{
	"Content-Type":         true,
	"Cache-Control":        true,
	"Transfer-Encoding":    true,
	"X-Request-Id":         true,
	"Openai-Organization":  true,
	"Openai-Processing-Ms": true,
	"Retry-After":          true,
}

func copyResponseHeaders(dst http.ResponseWriter, src http.Header) {
	for k, vs := range src {
		kc := http.CanonicalHeaderKey(k)
		lower := strings.ToLower(kc)
		if allowedRespHeaders[kc] ||
			strings.HasPrefix(lower, "anthropic-ratelimit-") ||
			strings.HasPrefix(lower, "x-ratelimit-") {
			for _, v := range vs {
				dst.Header().Add(kc, v)
			}
		}
	}
}

// streamCopy pumps src → dst, flushing after every chunk so SSE events reach the client immediately.
func streamCopy(dst http.ResponseWriter, src io.Reader) {
	flusher, _ := dst.(http.Flusher)
	buf := make([]byte, 4096)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}

// ForwardOptions configures a single upstream forward.
type ForwardOptions struct {
	UpstreamPath string
	Vendor       ErrVendor
}

// Forward is the shared upstream-forward implementation used by every endpoint handler.
// `body` is the original raw request body (already read and validated by the caller).
func Forward(w http.ResponseWriter, r *http.Request, opts ForwardOptions, body []byte) {
	clientToken := extractToken(r)
	if clientToken == "" {
		writeAuthMissing(w, opts.Vendor)
		return
	}
	fp := fingerprint(clientToken)

	latestJWT, err := tokenCache.Resolve(r.Context(), clientToken)
	if err != nil {
		var authErr *AuthError
		if errors.As(err, &authErr) {
			writeVendorError(w, opts.Vendor, http.StatusUnauthorized, "authentication_error", authErr.Message, "", "token_revoked")
			return
		}
		writeVendorError(w, opts.Vendor, http.StatusInternalServerError, "api_error",
			fmt.Sprintf("Resolve latest JWT failed: %v", err), "", "")
		return
	}

	client, err := GetHTTPClient()
	if err != nil {
		writeVendorError(w, opts.Vendor, http.StatusInternalServerError, "api_error",
			fmt.Sprintf("Upstream client init failed: %v", err), "", "")
		return
	}

	url := UpstreamHost + opts.UpstreamPath
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	method := r.Method
	if method == "" {
		method = "POST"
	}

	req, err := http.NewRequestWithContext(r.Context(), method, url, bodyReader)
	if err != nil {
		writeVendorError(w, opts.Vendor, http.StatusInternalServerError, "api_error",
			fmt.Sprintf("Upstream request build failed: %v", err), "", "")
		return
	}

	// Auth header (Grazie-specific) + agent identity.
	req.Header.Set("Grazie-Authenticate-JWT", latestJWT)
	req.Header.Set("Grazie-Agent", GrazieAgentJSON)
	req.Header.Set("User-Agent", GrazieAgentJSON)

	// Content-Type: prefer the client's, fall back to JSON.
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	} else if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// Accept: forward client's so SSE negotiation works.
	if accept := r.Header.Get("Accept"); accept != "" {
		req.Header.Set("Accept", accept)
	}

	// Pass through anthropic-version if present (Anthropic SDK sends it).
	if v := r.Header.Get("anthropic-version"); v != "" {
		req.Header.Set("anthropic-version", v)
	}

	Log.Info("PROXY", "[%s] → %s %s", shortFP(fp), method, opts.UpstreamPath)
	resp, err := client.Do(req)
	if err != nil {
		Log.Error("PROXY", "[%s] Upstream connection failed: %v", shortFP(fp), err)
		writeVendorError(w, opts.Vendor, http.StatusBadGateway, "api_error",
			fmt.Sprintf("Upstream connection failed: %v", err), "", "")
		return
	}
	defer resp.Body.Close()

	// 401 with our cached JWT means even the latest token is invalid → mark DEAD.
	if resp.StatusCode == http.StatusUnauthorized {
		peek, _ := io.ReadAll(resp.Body)
		Log.Warn("PROXY", "[%s] Upstream 401 with latest JWT; marking entry DEAD", shortFP(fp))
		tokenCache.MarkDead(fp)
		copyResponseHeaders(w, resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(peek)
		return
	}

	if resp.StatusCode == http.StatusUnavailableForLegalReasons {
		Log.Error("PROXY", "[%s] Upstream returned 451 — geo-blocked. Configure UPSTREAM_PROXY.", shortFP(fp))
	}

	copyResponseHeaders(w, resp.Header)
	w.WriteHeader(resp.StatusCode)

	streamCopy(w, resp.Body)

	if resp.StatusCode >= 400 {
		Log.Warn("PROXY", "[%s] ← %d", shortFP(fp), resp.StatusCode)
	} else {
		Log.Success("PROXY", "[%s] ← %d", shortFP(fp), resp.StatusCode)
	}
}

// readBody enforces the request body size cap and returns the raw bytes.
func readBody(r *http.Request) ([]byte, error) {
	limit := MaxRequestBodyMB * 1024 * 1024
	if limit <= 0 {
		limit = 32 * 1024 * 1024
	}
	r.Body = http.MaxBytesReader(nil, r.Body, limit)
	return io.ReadAll(r.Body)
}

// writeAuthMissing writes a vendor-styled 401 for missing API key.
func writeAuthMissing(w http.ResponseWriter, vendor ErrVendor) {
	msg := "Missing API key. Provide it in 'Authorization: Bearer <jwt>', 'x-api-key', or 'Grazie-Authenticate-JWT' header."
	writeVendorError(w, vendor, http.StatusUnauthorized, "authentication_error", msg, "", "missing_api_key")
}

// writeVendorError is a thin wrapper that picks the right error-type constant per vendor.
func writeVendorError(w http.ResponseWriter, vendor ErrVendor, status int, errType, message, param, code string) {
	WriteError(w, vendor, status, errType, message, param, code)
}
