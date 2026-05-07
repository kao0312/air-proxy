package proxy

import (
	"context"
	"sync"
	"time"
)

// Refresher is the background worker that periodically scans the cache for
// near-expiry entries and refreshes them upstream.
type Refresher struct {
	stopCh chan struct{}
	wg     sync.WaitGroup
}

func NewRefresher() *Refresher {
	return &Refresher{stopCh: make(chan struct{})}
}

func (r *Refresher) Start() {
	interval := time.Duration(RefreshIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = time.Hour
	}
	Log.Info("REFRESHER", "Starting (interval=%s, threshold=%ds)", interval, RefreshThresholdSeconds)
	r.wg.Add(1)
	go r.loop(interval)
}

func (r *Refresher) Stop() {
	close(r.stopCh)
	r.wg.Wait()
}

func (r *Refresher) loop(interval time.Duration) {
	defer r.wg.Done()

	// Run one tick a few seconds after startup to deal with already-near-expiry tokens.
	first := time.NewTimer(15 * time.Second)
	defer first.Stop()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-r.stopCh:
			return
		case <-first.C:
			r.tick()
		case <-ticker.C:
			r.tick()
		}
	}
}

func (r *Refresher) tick() {
	if tokenCache == nil {
		return
	}
	now := time.Now().Unix()
	entries := tokenCache.snapshot()
	candidates := 0
	for _, e := range entries {
		if e.State == StateDead {
			continue
		}
		if e.LatestExp-now > RefreshThresholdSeconds {
			continue
		}
		candidates++
	}
	if candidates == 0 {
		Log.Debug("REFRESHER", "Tick: %d entries, 0 due", len(entries))
		return
	}
	Log.Info("REFRESHER", "Tick: %d entries, %d due for refresh", len(entries), candidates)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	for _, e := range entries {
		if e.State == StateDead {
			continue
		}
		if e.LatestExp-now > RefreshThresholdSeconds {
			continue
		}
		select {
		case <-r.stopCh:
			return
		default:
		}
		tokenCache.refreshEntry(ctx, e)
	}
}
