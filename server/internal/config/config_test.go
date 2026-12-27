package config

import (
	"crypto/rand"
	"fmt"
	"os"
	"strings"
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
	unsetAdminEnv(t, "ADMIN_TOKENS")
	for _, key := range []string{
		"SERVER_PORT", "BIND_ADDR", "TLS_CERT_PATH", "TLS_KEY_PATH", "DATABASE_PATH",
		"LIVEKIT_HOST", "LIVEKIT_API_KEY", "LIVEKIT_API_SECRET", "WHIP_BASE_URL",
		"ROOM_DEFAULT_TTL", "LOG_LEVEL", "ALLOWED_ORIGINS", "TRUSTED_PROXY_CIDRS",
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
	if len(cfg.TrustedProxyCIDRs) != 0 {
		t.Errorf("TRUSTED_PROXY_CIDRS default = %v, want empty (proxy headers never trusted)", cfg.TrustedProxyCIDRs)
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

func TestLoadRejectsInvalidAllowedOrigins(t *testing.T) {
	// The CORS middleware matches origins exactly, so an entry that no
	// browser would ever send as Origin (wrong shape or extra parts) must
	// fail startup instead of silently matching nothing.
	for _, origin := range []string{
		"app.example.com",              // no scheme
		"ftp://app.example.com",        // wrong scheme
		"https://app.example.com/",     // trailing slash (Origin never has one)
		"https://app.example.com/app",  // path
		"https://app.example.com/?q=1", // query
		"https://user@app.example.com", // userinfo
		"HTTP://app.example.com",       // upper-case scheme (browsers send lowercase)
		"https://APP.example.com",      // upper-case host
		"https://",                     // no host
	} {
		setBaselineEnv(t)
		t.Setenv("ALLOWED_ORIGINS", origin)

		if _, err := Load(); err == nil {
			t.Errorf("ALLOWED_ORIGINS %q: expected Load to reject the invalid origin", origin)
		}
	}
}

func TestLoadAcceptsValidAllowedOrigins(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("ALLOWED_ORIGINS", "https://app.example.com,http://localhost:5173,https://app.example.com:8443")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	want := []string{
		"https://app.example.com",
		"http://localhost:5173",
		"https://app.example.com:8443",
	}
	if len(cfg.AllowedOrigins) != len(want) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, want)
	}
	for i := range want {
		if cfg.AllowedOrigins[i] != want[i] {
			t.Errorf("AllowedOrigins[%d] = %q, want %q", i, cfg.AllowedOrigins[i], want[i])
		}
	}
}

func TestLoadParsesTrustedProxyCIDRs(t *testing.T) {
	setBaselineEnv(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", " 127.0.0.1/32 , ::1/128 ,, 10.0.0.0/8 ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	want := []string{"127.0.0.1/32", "::1/128", "10.0.0.0/8"}
	if len(cfg.TrustedProxyCIDRs) != len(want) {
		t.Fatalf("TrustedProxyCIDRs = %v, want %v", cfg.TrustedProxyCIDRs, want)
	}
	for i := range want {
		if got := cfg.TrustedProxyCIDRs[i].String(); got != want[i] {
			t.Errorf("TrustedProxyCIDRs[%d] = %q, want %q", i, got, want[i])
		}
	}
}

func TestLoadRejectsInvalidTrustedProxyCIDRs(t *testing.T) {
	for _, value := range []string{
		"127.0.0.1", // bare IP: CIDR notation is required
		"not-a-cidr",
		"10.0.0.0/99", // invalid mask
	} {
		setBaselineEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", value)

		if _, err := Load(); err == nil {
			t.Errorf("TRUSTED_PROXY_CIDRS %q: expected Load to reject the invalid network", value)
		}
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
	if cfg.RateLimitChatPerSecond != 2 {
		t.Errorf("RateLimitChatPerSecond = %v, want 2", cfg.RateLimitChatPerSecond)
	}
	if cfg.RateLimitChatBurst != 10 {
		t.Errorf("RateLimitChatBurst = %d, want 10", cfg.RateLimitChatBurst)
	}
	if cfg.RateLimitReadinessPerSecond != 5 {
		t.Errorf("RateLimitReadinessPerSecond = %v, want 5", cfg.RateLimitReadinessPerSecond)
	}
	if cfg.RateLimitReadinessBurst != 10 {
		t.Errorf("RateLimitReadinessBurst = %d, want 10", cfg.RateLimitReadinessBurst)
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

func unsetAdminEnv(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

func TestAdminKeySets(t *testing.T) {
	setBaselineEnv(t)
	a, b := rand.Text(), rand.Text()
	entry := func(id, value string) string { return fmt.Sprintf(`{"id":%q,"token":%q}`, id, value) }
	first, second := entry("one", a), entry("two", b)
	both := "[" + first + "," + second + "]"
	t.Setenv("ADMIN_TOKENS", both)
	if _, err := Load(); err == nil {
		t.Fatal("conflicting variables accepted")
	}
	unsetAdminEnv(t, "ADMIN_TOKEN")
	for i, raw := range []string{"", "[]", "null", "[null]", "{}", a, first,
		"[" + first + "," + entry("two", a) + "]", "[" + first + "," + entry(" one ", b) + "]",
		"[" + first + "," + entry("  ", b) + "]", "[" + first + "," + entry("two", "") + "]",
		"[" + first + "," + entry("two", "       ") + "]", "[" + first + "," + entry("two", b[:7]) + "]",
		"[" + first + "," + second[:len(second)-1] + `,"extra":false}]`,
		"[" + first + "," + second[:len(second)-1] + `,"id":"other"}]`,
		"[" + first + `,{"id":"other","token":12345678}]`,
	} {
		t.Setenv("ADMIN_TOKENS", raw)
		cfg, err := Load()
		if err == nil || cfg != nil || strings.Contains(err.Error(), a) || strings.Contains(err.Error(), b[:7]) {
			t.Fatalf("invalid set %d accepted or disclosed", i)
		}
	}
	for _, raw := range []string{both, "[" + second + "]"} {
		t.Setenv("ADMIN_TOKENS", raw)
		cfg, err := Load()
		if err != nil || !cfg.AdminKeys.Valid(b) || cfg.AdminKeys.Valid(a) != (raw == both) || cfg.AdminKeys.Valid("") || cfg.AdminKeys.Valid(rand.Text()) {
			t.Fatal("wrong validation after load")
		}
	}
}
