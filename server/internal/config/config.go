package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

type Config struct {
	Port                string
	BindAddr            string
	TLSCertPath         string
	TLSKeyPath          string
	DatabasePath        string
	LiveKitHost         string
	LiveKitAPIKey       string
	LiveKitAPISecret    string
	WHIPBaseURL         string
	InviteTokenSecret   string
	AdminKeys           AdminKeys
	RoomDefaultTTL      time.Duration
	RoomMaxParticipants int
	ChatRetentionDays   int
	ChatMaxPerRoom      int
	// Rate limits (D-02): per-client token-bucket parameters applied by the
	// rate-limit middleware to /api/v1/ requests and /health/ready
	// (the LiveKit webhook is exempt; its body is capped instead). Not
	// env-configurable.
	RateLimitGeneralPerSecond  float64
	RateLimitGeneralBurst      int
	RateLimitMessagesPerSecond float64
	RateLimitMessagesBurst     int
	// RateLimitChat* bounds POST /api/v1/rooms/{room_id}/chat, which
	// carries the chat history sync poll as well as mutations; it is more
	// generous than the messages bucket but still limits a single client's
	// room-scoped writes.
	RateLimitChatPerSecond float64
	RateLimitChatBurst     int
	// RateLimitReadiness* is the generous bucket for every request to
	// /health/ready (the "GET" route also serves HEAD, and the bucket
	// does not gate on the method) — the only limited path outside
	// /api/v1/. Load balancers and orchestrators poll far below it; it
	// exists so anonymous floods cannot drive unbounded SQLite pings and
	// LiveKit ListRooms calls.
	RateLimitReadinessPerSecond float64
	RateLimitReadinessBurst     int
	LogLevelStr                 string
	// AllowedOrigins lists the exact origins allowed by the CORS middleware.
	// Empty means no CORS headers are emitted (same-origin only). Every
	// entry is validated at startup (scheme + host, nothing else).
	AllowedOrigins []string
	// TrustedProxyCIDRs lists proxy networks (from TRUSTED_PROXY_CIDRS,
	// CIDR notation) whose X-Real-IP header is trusted as the rate-limit
	// bucket key. Empty (default) means proxy headers are never trusted.
	TrustedProxyCIDRs []*net.IPNet
}

// TLSEnabled returns true if both certificate and key paths are configured
func (c *Config) TLSEnabled() bool {
	return c.TLSCertPath != "" && c.TLSKeyPath != ""
}

func Load() (*Config, error) {
	cfg := &Config{
		Port:                        getEnv("SERVER_PORT", "8080"),
		BindAddr:                    getEnv("BIND_ADDR", "127.0.0.1"),
		TLSCertPath:                 getEnv("TLS_CERT_PATH", ""),
		TLSKeyPath:                  getEnv("TLS_KEY_PATH", ""),
		DatabasePath:                getEnv("DATABASE_PATH", "./corvoicer.db"),
		LiveKitHost:                 getEnv("LIVEKIT_HOST", "ws://localhost:7880"),
		LiveKitAPIKey:               getEnv("LIVEKIT_API_KEY", "devkey"),
		LiveKitAPISecret:            getEnv("LIVEKIT_API_SECRET", "devsecret"),
		WHIPBaseURL:                 getEnv("WHIP_BASE_URL", ""),
		InviteTokenSecret:           getEnv("INVITE_TOKEN_SECRET", ""),
		RoomMaxParticipants:         16,
		ChatRetentionDays:           30,
		ChatMaxPerRoom:              5000,
		RateLimitGeneralPerSecond:   10,
		RateLimitGeneralBurst:       20,
		RateLimitMessagesPerSecond:  1,
		RateLimitMessagesBurst:      5,
		RateLimitChatPerSecond:      2,
		RateLimitChatBurst:          10,
		RateLimitReadinessPerSecond: 5,
		RateLimitReadinessBurst:     10,
		LogLevelStr:                 getEnv("LOG_LEVEL", "info"),
		AllowedOrigins:              parseCSV(getEnv("ALLOWED_ORIGINS", "")),
	}

	ttlStr := getEnv("ROOM_DEFAULT_TTL", "24h")
	ttl, err := time.ParseDuration(ttlStr)
	if err != nil {
		return nil, fmt.Errorf("invalid ROOM_DEFAULT_TTL %q: %w", ttlStr, err)
	}
	cfg.RoomDefaultTTL = ttl

	trustedProxies, err := parseCIDRs(getEnv("TRUSTED_PROXY_CIDRS", ""))
	if err != nil {
		return nil, err
	}
	cfg.TrustedProxyCIDRs = trustedProxies

	if err := validateOrigins(cfg.AllowedOrigins); err != nil {
		return nil, err
	}

	if cfg.InviteTokenSecret == "" {
		return nil, fmt.Errorf("INVITE_TOKEN_SECRET is required")
	}
	if len(cfg.InviteTokenSecret) < 32 {
		return nil, fmt.Errorf("INVITE_TOKEN_SECRET must be at least 32 bytes")
	}

	keys, err := loadAdminKeys()
	if err != nil {
		return nil, err
	}
	cfg.AdminKeys = keys

	return cfg, nil
}

func (c *Config) LogLevel() slog.Level {
	switch c.LogLevelStr {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// parseCSV splits a comma-separated list, trims whitespace around each
// element and drops empty entries. Returns nil for an empty result.
func parseCSV(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if v := strings.TrimSpace(part); v != "" {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

// validateOrigins enforces the exact shape the CORS middleware matches
// against: every ALLOWED_ORIGINS entry must be an absolute origin — an
// http or https scheme plus a host (a port is allowed), and nothing else,
// all lowercase. The middleware compares origins exactly, so a trailing
// slash, a path, a missing scheme or an uppercase scheme/host would
// silently match no browser Origin ever sent and break every cross-origin
// call with no server-side diagnostics. Like the other malformed-config
// cases, Load fails fast instead.
func validateOrigins(origins []string) error {
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil {
			return fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: %w", origin, err)
		}
		switch {
		case u.Scheme != "http" && u.Scheme != "https":
			return fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: scheme must be http or https", origin)
		case u.Host == "":
			return fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: host is required", origin)
		case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.RawFragment != "" || u.User != nil:
			return fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: only scheme and host are allowed, no path, query, fragment or userinfo", origin)
		case origin != u.Scheme+"://"+u.Host:
			// url.Parse lower-cases the scheme; a mismatch here means the
			// raw entry spells the scheme in upper case.
			return fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: write it as %q (the scheme must be lowercase; the CORS match is exact)", origin, u.Scheme+"://"+u.Host)
		case u.Host != strings.ToLower(u.Host):
			return fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: host must be lowercase (browsers send lowercase Origins; the CORS match is exact)", origin)
		}
	}
	return nil
}

// parseCIDRs parses a comma-separated list of CIDR networks (for example
// "127.0.0.1/32,::1/128"). Invalid entries are a configuration error: a
// typo would silently disable trusted-proxy handling, so Load fails fast
// like every other malformed value.
func parseCIDRs(raw string) ([]*net.IPNet, error) {
	values := parseCSV(raw)
	if values == nil {
		return nil, nil
	}
	networks := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return nil, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS entry %q: must be CIDR notation such as 127.0.0.1/32", value)
		}
		networks = append(networks, network)
	}
	return networks, nil
}
