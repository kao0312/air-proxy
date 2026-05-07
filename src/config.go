package proxy

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

const (
	DefaultUpstreamHost   = "https://api.app.prod.grazie.aws.intellij.net"
	DefaultGrazieAgentJSON = `{"name":"air","version":"261.474.25"}`
)

var (
	Port                          string
	LogLevelStr                   string
	UpstreamHost                  string
	UpstreamProxy                 string
	GrazieAgentJSON               string
	RefreshIntervalSeconds        int64
	RefreshThresholdSeconds       int64
	MaxConsecutiveRefreshFailures int
	MaxRequestBodyMB              int64
	StoreEnabled                  bool
)

func InitConfig() {
	loadEnvFile(".env")

	Port = env("PORT", "8080")
	LogLevelStr = env("LOG_LEVEL", "info")
	UpstreamHost = strings.TrimRight(env("UPSTREAM_HOST", DefaultUpstreamHost), "/")
	UpstreamProxy = env("UPSTREAM_PROXY", "")
	GrazieAgentJSON = env("GRAZIE_AGENT_JSON", DefaultGrazieAgentJSON)
	RefreshIntervalSeconds = envInt("REFRESH_INTERVAL_SECONDS", 3600)
	RefreshThresholdSeconds = envInt("REFRESH_THRESHOLD_SECONDS", 86400)
	MaxConsecutiveRefreshFailures = int(envInt("MAX_REFRESH_FAILURES", 3))
	MaxRequestBodyMB = envInt("MAX_REQUEST_BODY_MB", 32)
	StoreEnabled = strings.ToLower(env("STORE_ENABLED", "true")) != "false"
}

func loadEnvFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}
