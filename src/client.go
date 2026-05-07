package proxy

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

var (
	httpClient     *http.Client
	httpClientOnce sync.Once
	httpClientErr  error
)

func buildHTTPClient(proxyURL string) (*http.Client, error) {
	transport := &http.Transport{
		MaxIdleConns:        200,
		MaxIdleConnsPerHost: 50,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
		TLSClientConfig:     &tls.Config{},
		// Disable response buffering — let body Read returns chunks immediately.
		DisableCompression: false,
	}

	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid UPSTREAM_PROXY %q: %w", proxyURL, err)
		}

		switch u.Scheme {
		case "http", "https":
			transport.Proxy = http.ProxyURL(u)
		case "socks5", "socks5h":
			var auth *proxy.Auth
			if u.User != nil {
				p, _ := u.User.Password()
				auth = &proxy.Auth{User: u.User.Username(), Password: p}
			}
			d, err := proxy.SOCKS5("tcp", u.Host, auth, proxy.Direct)
			if err != nil {
				return nil, fmt.Errorf("socks5 dialer: %w", err)
			}
			ctxDialer, ok := d.(proxy.ContextDialer)
			if !ok {
				return nil, fmt.Errorf("socks5 dialer does not implement ContextDialer")
			}
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return ctxDialer.DialContext(ctx, network, addr)
			}
			// HTTP/2 over SOCKS5 needs explicit TLS dial via ALPN; we leave HTTP/1.1 in this path.
			transport.ForceAttemptHTTP2 = false
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q (use http/https/socks5/socks5h)", u.Scheme)
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   0, // streaming responses can be long; per-call ctx controls deadlines
	}, nil
}

// GetHTTPClient returns the shared upstream HTTP client (with optional proxy).
func GetHTTPClient() (*http.Client, error) {
	httpClientOnce.Do(func() {
		httpClient, httpClientErr = buildHTTPClient(UpstreamProxy)
	})
	return httpClient, httpClientErr
}
