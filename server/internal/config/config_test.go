package config

import (
	"testing"
	"time"
)

const (
	testInviteSecret = "0123456789abcdef0123456789abcdef" // exactly 32 bytes
	testAdminToken   = "admin-token-123"
)

// setBaselineEnv provides the minimum environment a valid config needs and
// clears optional variables so defaults are observable.
func setBaselineEnv(t *testing.T) {
	t.Helper()
	t.Setenv("INVITE_TOKEN_SECRET", testInviteSecret)
	t.Setenv("ADMIN_TOKEN", testAdminToken)
	for _, key := range []string{
		"SERVER_PORT", "BIND_ADDR", "TLS_CERT_PATH", "TLS_KEY_PATH", "DATABASE_PATH",
		"LIVEKIT_HOST", "LIVEKIT_API_KEY", "LIVEKIT_API_SECRET", "WHIP_BASE_URL",
		"ROOM_DEFAULT_TTL", "LOG_LEVEL", "ALLOWED_ORIGINS",
	} {
		t.Setenv(key, "")
	}
}

func TestLoadRejectsShortInviteSecret(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("INVITE_TOKEN_SECRET", "0123456789abcdef0123456789abcde") // 31 bytes

	if _, err := Load(); err == nil {
		t.Fatal("expected Load to reject an INVITE_TOKEN_SECRET shorter than 32 bytes")
	}
}

func TestLoadRejectsMissingInviteSecret(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("INVITE_TOKEN_SECRET", "")

	if _, err := Load(); err == nil {
		t.Fatal("expected Load to reject a missing INVITE_TOKEN_SECRET")
	}
}

func TestLoadRejectsMissingAdminToken(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("ADMIN_TOKEN", "")

	if _, err := Load(); err == nil {
		t.Fatal("expected Load to reject a missing ADMIN_TOKEN")
	}
}

func TestLoadRejectsShortAdminToken(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("ADMIN_TOKEN", "1234567") // 7 chars

	if _, err := Load(); err == nil {
		t.Fatal("expected Load to reject an ADMIN_TOKEN shorter than 8 characters")
	}
}

func TestLoadRejectsInvalidRoomDefaultTTL(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("ROOM_DEFAULT_TTL", "not-a-duration")

	if _, err := Load(); err == nil {
		t.Fatal("expected Load to reject an invalid ROOM_DEFAULT_TTL")
	}
}

func TestLoadDefaults(t *testing.T) {
	setBaselineEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	cases := []struct {
		name string
		got  string
		want string
	}{
		{"SERVER_PORT", cfg.Port, "8080"},
		{"BIND_ADDR", cfg.BindAddr, "127.0.0.1"},
		{"DATABASE_PATH", cfg.DatabasePath, "./corvoicer.db"},
		{"LIVEKIT_HOST", cfg.LiveKitHost, "ws://localhost:7880"},
		{"LIVEKIT_API_KEY", cfg.LiveKitAPIKey, "devkey"},
		{"LIVEKIT_API_SECRET", cfg.LiveKitAPISecret, "devsecret"},
		{"LOG_LEVEL", cfg.LogLevelStr, "info"},
		{"WHIP_BASE_URL", cfg.WHIPBaseURL, ""},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s default = %q, want %q", c.name, c.got, c.want)
		}
	}
	if cfg.RoomDefaultTTL != 24*time.Hour {
		t.Errorf("ROOM_DEFAULT_TTL default = %v, want %v", cfg.RoomDefaultTTL, 24*time.Hour)
	}
	if len(cfg.AllowedOrigins) != 0 {
		t.Errorf("ALLOWED_ORIGINS default = %v, want empty (same-origin only)", cfg.AllowedOrigins)
	}
	if cfg.TLSEnabled() {
		t.Error("TLS must be disabled when no cert/key paths are set")
	}
}

func TestLoadParsesAllowedOrigins(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("ALLOWED_ORIGINS", " https://app.example.com , https://other.example ,, https://third.example ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	want := []string{"https://app.example.com", "https://other.example", "https://third.example"}
	if len(cfg.AllowedOrigins) != len(want) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, want)
	}
	for i := range want {
		if cfg.AllowedOrigins[i] != want[i] {
			t.Errorf("AllowedOrigins[%d] = %q, want %q", i, cfg.AllowedOrigins[i], want[i])
		}
	}
}

func TestLoadAllowedOriginsEmptyEntriesOnly(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("ALLOWED_ORIGINS", " , , ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if len(cfg.AllowedOrigins) != 0 {
		t.Errorf("AllowedOrigins = %v, want empty when only empty CSV elements are set", cfg.AllowedOrigins)
	}
}

func TestConfigConstants(t *testing.T) {
	setBaselineEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.RoomMaxParticipants != 16 {
		t.Errorf("RoomMaxParticipants = %d, want 16", cfg.RoomMaxParticipants)
	}
	if cfg.ChatRetentionDays != 30 {
		t.Errorf("ChatRetentionDays = %d, want 30", cfg.ChatRetentionDays)
	}
	if cfg.ChatMaxPerRoom != 5000 {
		t.Errorf("ChatMaxPerRoom = %d, want 5000", cfg.ChatMaxPerRoom)
	}
	if cfg.RateLimitGeneralPerSecond != 10 {
		t.Errorf("RateLimitGeneralPerSecond = %v, want 10", cfg.RateLimitGeneralPerSecond)
	}
	if cfg.RateLimitGeneralBurst != 20 {
		t.Errorf("RateLimitGeneralBurst = %d, want 20", cfg.RateLimitGeneralBurst)
	}
	if cfg.RateLimitMessagesPerSecond != 1 {
		t.Errorf("RateLimitMessagesPerSecond = %v, want 1", cfg.RateLimitMessagesPerSecond)
	}
	if cfg.RateLimitMessagesBurst != 5 {
		t.Errorf("RateLimitMessagesBurst = %d, want 5", cfg.RateLimitMessagesBurst)
	}
}

func TestTLSEnabledRequiresBothPaths(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("TLS_CERT_PATH", "/tmp/cert.pem")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.TLSEnabled() {
		t.Error("TLSEnabled must be false with only a certificate path")
	}

	t.Setenv("TLS_KEY_PATH", "/tmp/key.pem")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if !cfg.TLSEnabled() {
		t.Error("TLSEnabled must be true when both cert and key paths are set")
	}
}
