package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// CacheEntry State values.
const (
	StateAlive = "ALIVE"
	StateDead  = "DEAD"
)

// CacheEntry holds the latest known good JWT for a given client_token fingerprint.
type CacheEntry struct {
	Fingerprint                string
	LatestJWT                  string
	LatestExp                  int64
	LastRefreshed              int64
	ConsecutiveRefreshFailures int
	State                      string

	mu sync.Mutex // held during refresh of this entry
}

type bootstrapFlight struct {
	done  chan struct{}
	entry *CacheEntry
	err   error
}

type TokenCache struct {
	mu      sync.RWMutex
	entries map[string]*CacheEntry
	flights map[string]*bootstrapFlight
	store   *Store
}

var tokenCache *TokenCache

func InitCache(store *Store) {
	tokenCache = &TokenCache{
		entries: make(map[string]*CacheEntry),
		flights: make(map[string]*bootstrapFlight),
		store:   store,
	}

	if store != nil {
		// Load persisted entries on startup so reboots stay seamless.
		if loaded, err := store.LoadAll(); err != nil {
			Log.Error("CACHE", "Failed to load persisted entries: %v", err)
		} else {
			for _, e := range loaded {
				tokenCache.entries[e.Fingerprint] = e
			}
			if len(loaded) > 0 {
				Log.Info("CACHE", "Loaded %d persisted token(s) from store", len(loaded))
			}
		}
	}
}

// Resolve returns the latest valid JWT to forward upstream for this client_token.
// On cache miss, it bootstraps a new entry (parsing iss + optional refresh-on-expired).
// Returns ("", *AuthError) when the token is unusable.
func (tc *TokenCache) Resolve(ctx context.Context, clientToken string) (string, error) {
	fp := fingerprint(clientToken)

	// Fast path: cache hit.
	tc.mu.RLock()
	entry := tc.entries[fp]
	tc.mu.RUnlock()

	if entry != nil {
		if entry.State == StateDead {
			return "", newAuthError("Token has been revoked or expired beyond recovery. Re-issue a new JWT via the bootstrap tool.")
		}
		return entry.LatestJWT, nil
	}

	// Bootstrap path with singleflight on fingerprint.
	tc.mu.Lock()
	// Double-check after lock.
	if entry = tc.entries[fp]; entry != nil {
		tc.mu.Unlock()
		if entry.State == StateDead {
			return "", newAuthError("Token has been revoked or expired beyond recovery.")
		}
		return entry.LatestJWT, nil
	}
	if f, ok := tc.flights[fp]; ok {
		tc.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if f.err != nil {
			return "", f.err
		}
		return f.entry.LatestJWT, nil
	}

	f := &bootstrapFlight{done: make(chan struct{})}
	tc.flights[fp] = f
	tc.mu.Unlock()

	f.entry, f.err = tc.doBootstrap(ctx, clientToken, fp)

	tc.mu.Lock()
	delete(tc.flights, fp)
	if f.err == nil {
		tc.entries[fp] = f.entry
	}
	tc.mu.Unlock()

	if f.err == nil && tc.store != nil {
		if err := tc.store.Upsert(f.entry); err != nil {
			Log.Warn("CACHE", "Persist failed for %s: %v", shortFP(fp), err)
		}
	}

	close(f.done)

	if f.err != nil {
		return "", f.err
	}
	return f.entry.LatestJWT, nil
}

// doBootstrap creates a fresh CacheEntry. Validates iss; refreshes if already expired.
func (tc *TokenCache) doBootstrap(ctx context.Context, clientToken, fp string) (*CacheEntry, error) {
	payload, err := parseJWTPayload(clientToken)
	if err != nil {
		return nil, newAuthError(fmt.Sprintf("Invalid JWT: %v", err))
	}
	if payload.Iss != expectedJWTIssuer {
		return nil, newAuthError(fmt.Sprintf("Unexpected JWT issuer %q; expected %q", payload.Iss, expectedJWTIssuer))
	}

	now := time.Now().Unix()
	if payload.Exp <= now {
		// Try one refresh to recover.
		Log.Info("CACHE", "[%s] JWT already expired, attempting bootstrap refresh", shortFP(fp))
		newJWT, err := refreshUpstream(ctx, clientToken)
		if err != nil {
			return nil, newAuthError(fmt.Sprintf("Token expired and unrecoverable via refresh: %v", err))
		}
		newPayload, err := parseJWTPayload(newJWT)
		if err != nil {
			return nil, newAuthError(fmt.Sprintf("Invalid JWT from upstream refresh: %v", err))
		}
		Log.Success("CACHE", "[%s] Bootstrap refresh succeeded (exp in %dh)", shortFP(fp), (newPayload.Exp-now)/3600)
		return &CacheEntry{
			Fingerprint:   fp,
			LatestJWT:     newJWT,
			LatestExp:     newPayload.Exp,
			LastRefreshed: now,
			State:         StateAlive,
		}, nil
	}

	Log.Info("CACHE", "[%s] New token cached (exp in %dh)", shortFP(fp), (payload.Exp-now)/3600)
	return &CacheEntry{
		Fingerprint:   fp,
		LatestJWT:     clientToken,
		LatestExp:     payload.Exp,
		LastRefreshed: 0,
		State:         StateAlive,
	}, nil
}

// MarkDead is called when an upstream LLM call returns 401 with the latest_jwt:
// it means even our cached token is no longer accepted, so we tear it down.
func (tc *TokenCache) MarkDead(fp string) {
	tc.mu.RLock()
	entry := tc.entries[fp]
	tc.mu.RUnlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	entry.State = StateDead
	entry.mu.Unlock()
	Log.Warn("CACHE", "[%s] Token marked DEAD", shortFP(fp))
	if tc.store != nil {
		_ = tc.store.Upsert(entry)
	}
}

// snapshot returns a slice of entries to scan for refresh; safe under lock.
func (tc *TokenCache) snapshot() []*CacheEntry {
	tc.mu.RLock()
	out := make([]*CacheEntry, 0, len(tc.entries))
	for _, e := range tc.entries {
		out = append(out, e)
	}
	tc.mu.RUnlock()
	return out
}

func (tc *TokenCache) Size() int {
	tc.mu.RLock()
	defer tc.mu.RUnlock()
	return len(tc.entries)
}

// refreshEntry refreshes one entry's JWT through the upstream and updates state.
func (tc *TokenCache) refreshEntry(ctx context.Context, e *CacheEntry) {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Re-check inside lock (might already be DEAD or recently refreshed by someone else).
	if e.State == StateDead {
		return
	}
	now := time.Now().Unix()
	if e.LatestExp-now > RefreshThresholdSeconds {
		return
	}

	newJWT, err := refreshUpstream(ctx, e.LatestJWT)
	if err != nil {
		e.ConsecutiveRefreshFailures++
		Log.Warn("CACHE", "[%s] Refresh failed (%d/%d): %v",
			shortFP(e.Fingerprint), e.ConsecutiveRefreshFailures, MaxConsecutiveRefreshFailures, err)
		if e.ConsecutiveRefreshFailures >= MaxConsecutiveRefreshFailures {
			e.State = StateDead
			Log.Error("CACHE", "[%s] Token marked DEAD after %d failures", shortFP(e.Fingerprint), e.ConsecutiveRefreshFailures)
		}
		if tc.store != nil {
			_ = tc.store.Upsert(e)
		}
		return
	}

	newPayload, err := parseJWTPayload(newJWT)
	if err != nil {
		e.ConsecutiveRefreshFailures++
		Log.Warn("CACHE", "[%s] Refreshed JWT could not be parsed: %v", shortFP(e.Fingerprint), err)
		return
	}

	e.LatestJWT = newJWT
	e.LatestExp = newPayload.Exp
	e.LastRefreshed = now
	e.ConsecutiveRefreshFailures = 0
	Log.Success("CACHE", "[%s] Refreshed (exp in %dh)", shortFP(e.Fingerprint), (e.LatestExp-now)/3600)

	if tc.store != nil {
		_ = tc.store.Upsert(e)
	}
}

// refreshUpstream calls POST <upstream>/auth/jwt/refresh with the given JWT.
// Returns the new JWT on success.
func refreshUpstream(ctx context.Context, oldJWT string) (string, error) {
	client, err := GetHTTPClient()
	if err != nil {
		return "", err
	}

	payload, _ := json.Marshal(map[string]string{"token": oldJWT})

	req, err := http.NewRequestWithContext(ctx, "POST", UpstreamHost+"/auth/jwt/refresh", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Grazie-Agent", GrazieAgentJSON)
	req.Header.Set("User-Agent", GrazieAgentJSON)

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("refresh request: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upstream refresh returned %d: %s", resp.StatusCode, string(body))
	}

	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("decode refresh response: %w", err)
	}
	if out.Token == "" {
		return "", fmt.Errorf("upstream refresh returned empty token")
	}
	return out.Token, nil
}

// AuthError signals a token-related authentication failure (server-side).
type AuthError struct {
	Message string
}

func (e *AuthError) Error() string { return e.Message }

func newAuthError(msg string) *AuthError { return &AuthError{Message: msg} }
