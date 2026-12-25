package config

import (
	"fmt"
	"log/slog"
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
	AdminToken          string
	RoomDefaultTTL      time.Duration
	RoomMaxParticipants int
	ChatRetentionDays   int
	ChatMaxPerRoom      int
	// Rate limits (D-02): per-IP token-bucket parameters applied by the
	// rate-limit middleware to /api/v1/ requests (the LiveKit webhook is
	// exempt). Not env-configurable.
	RateLimitGeneralPerSecond  float64
	RateLimitGeneralBurst      int
	RateLimitMessagesPerSecond float64
	RateLimitMessagesBurst     int
	LogLevelStr                string
	// AllowedOrigins lists the exact origins allowed by the CORS middleware.
	// Empty means no CORS headers are emitted (same-origin only).
	AllowedOrigins []string
}

// TLSEnabled returns true if both certificate and key paths are configured
func (c *Config) TLSEnabled() bool {
	return c.TLSCertPath != "" && c.TLSKeyPath != ""
}

func Load() (*Config, error) {
	cfg := &Config{
		Port:                       getEnv("SERVER_PORT", "8080"),
		BindAddr:                   getEnv("BIND_ADDR", "127.0.0.1"),
		TLSCertPath:                getEnv("TLS_CERT_PATH", ""),
		TLSKeyPath:                 getEnv("TLS_KEY_PATH", ""),
		DatabasePath:               getEnv("DATABASE_PATH", "./corvoicer.db"),
		LiveKitHost:                getEnv("LIVEKIT_HOST", "ws://localhost:7880"),
		LiveKitAPIKey:              getEnv("LIVEKIT_API_KEY", "devkey"),
		LiveKitAPISecret:           getEnv("LIVEKIT_API_SECRET", "devsecret"),
		WHIPBaseURL:                getEnv("WHIP_BASE_URL", ""),
		InviteTokenSecret:          getEnv("INVITE_TOKEN_SECRET", ""),
		AdminToken:                 getEnv("ADMIN_TOKEN", ""),
		RoomMaxParticipants:        16,
		ChatRetentionDays:          30,
		ChatMaxPerRoom:             5000,
		RateLimitGeneralPerSecond:  10,
		RateLimitGeneralBurst:      20,
		RateLimitMessagesPerSecond: 1,
		RateLimitMessagesBurst:     5,
		LogLevelStr:                getEnv("LOG_LEVEL", "info"),
		AllowedOrigins:             parseCSV(getEnv("ALLOWED_ORIGINS", "")),
	}

	ttlStr := getEnv("ROOM_DEFAULT_TTL", "24h")
	ttl, err := time.ParseDuration(ttlStr)
	if err != nil {
		return nil, fmt.Errorf("invalid ROOM_DEFAULT_TTL %q: %w", ttlStr, err)
	}
	cfg.RoomDefaultTTL = ttl

	if cfg.InviteTokenSecret == "" {
		return nil, fmt.Errorf("INVITE_TOKEN_SECRET is required")
	}
	if len(cfg.InviteTokenSecret) < 32 {
		return nil, fmt.Errorf("INVITE_TOKEN_SECRET must be at least 32 bytes")
	}

	if cfg.AdminToken == "" {
		return nil, fmt.Errorf("ADMIN_TOKEN is required")
	}
	if len(cfg.AdminToken) < 8 {
		return nil, fmt.Errorf("ADMIN_TOKEN must be at least 8 characters")
	}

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
