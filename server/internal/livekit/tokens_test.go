package livekit

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/livekit/protocol/auth"
)

const (
	testAPIKey     = "test-api-key"
	testAPISecret  = "test-api-secret-0123456789abcdef0123456789"
	testLiveKitURL = "http://localhost:7880"
)

// rawTokenClaims is the unverified JWT payload produced by auth.AccessToken;
// it lets tests inspect numeric claims (nbf/exp) the verifier does not expose.
type rawTokenClaims struct {
	Iss   string `json:"iss"`
	Sub   string `json:"sub"`
	Name  string `json:"name"`
	Nbf   int64  `json:"nbf"`
	Exp   int64  `json:"exp"`
	Video struct {
		RoomJoin bool   `json:"roomJoin"`
		Room     string `json:"room"`
	} `json:"video"`
}

// decodeTokenClaims decodes the payload segment of a compact JWT without
// verifying the signature.
func decodeTokenClaims(t *testing.T, raw string) rawTokenClaims {
	t.Helper()
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments, want 3 (header.payload.signature)", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode token payload: %v", err)
	}
	var claims rawTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("unmarshal token claims: %v", err)
	}
	return claims
}

// verifyToken checks the JWT signature with secret and returns the decoded grants.
func verifyToken(t *testing.T, raw, secret string) *auth.ClaimGrants {
	t.Helper()
	verifier, err := auth.ParseAPIToken(raw)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	_, grants, err := verifier.Verify(secret)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	return grants
}

func TestTokenServiceGenerateTokenClaims(t *testing.T) {
	svc := NewTokenService(testAPIKey, testAPISecret, testLiveKitURL)

	raw, err := svc.GenerateToken("room-1", "participant-1", "Alice", false)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	verifier, err := auth.ParseAPIToken(raw)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if verifier.APIKey() != testAPIKey {
		t.Errorf("token issuer = %q, want %q", verifier.APIKey(), testAPIKey)
	}

	grants := verifyToken(t, raw, testAPISecret)
	if grants.Identity != "participant-1" {
		t.Errorf("identity = %q, want %q", grants.Identity, "participant-1")
	}
	if grants.Name != "Alice" {
		t.Errorf("name = %q, want %q", grants.Name, "Alice")
	}
	if grants.Video == nil {
		t.Fatal("video grant is missing")
	}
	if !grants.Video.RoomJoin {
		t.Error("video grant roomJoin = false, want true")
	}
	if grants.Video.Room != "room-1" {
		t.Errorf("video grant room = %q, want %q", grants.Video.Room, "room-1")
	}
}

func TestTokenServiceGenerateTokenRawClaims(t *testing.T) {
	svc := NewTokenService(testAPIKey, testAPISecret, testLiveKitURL)

	raw, err := svc.GenerateToken("room-9", "participant-9", "Bob", false)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	claims := decodeTokenClaims(t, raw)
	if claims.Sub != "participant-9" {
		t.Errorf("sub = %q, want %q", claims.Sub, "participant-9")
	}
	if claims.Name != "Bob" {
		t.Errorf("name = %q, want %q", claims.Name, "Bob")
	}
	if claims.Iss != testAPIKey {
		t.Errorf("iss = %q, want %q", claims.Iss, testAPIKey)
	}
	if !claims.Video.RoomJoin {
		t.Error("video.roomJoin = false, want true")
	}
	if claims.Video.Room != "room-9" {
		t.Errorf("video.room = %q, want %q", claims.Video.Room, "room-9")
	}
}

func TestTokenServiceGenerateTokenTTL(t *testing.T) {
	svc := NewTokenService(testAPIKey, testAPISecret, testLiveKitURL)

	before := time.Now()
	raw, err := svc.GenerateToken("room-ttl", "participant-ttl", "Carol", false)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	after := time.Now()

	claims := decodeTokenClaims(t, raw)

	// NotBefore and Expiry are sampled from two successive time.Now() calls,
	// so the second-resolution difference is 3600 or 3601 seconds.
	ttl := claims.Exp - claims.Nbf
	if ttl < 3600 || ttl > 3601 {
		t.Errorf("token ttl (exp-nbf) = %d s, want 3600 s", ttl)
	}

	minExp := before.Add(3600 * time.Second).Add(-time.Second).Unix()
	maxExp := after.Add(3600 * time.Second).Add(time.Second).Unix()
	if claims.Exp < minExp || claims.Exp > maxExp {
		t.Errorf("exp = %d, want within [%d, %d] (now + 3600s)", claims.Exp, minExp, maxExp)
	}
	if claims.Nbf > after.Unix()+1 {
		t.Errorf("nbf = %d, want not later than %d (issued now)", claims.Nbf, after.Unix()+1)
	}
}

func TestTokenServiceGenerateTokenRejectsWrongSecret(t *testing.T) {
	svc := NewTokenService(testAPIKey, testAPISecret, testLiveKitURL)

	raw, err := svc.GenerateToken("room-1", "participant-1", "Alice", false)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	verifier, err := auth.ParseAPIToken(raw)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if _, _, err := verifier.Verify("another-secret-0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("expected Verify with a different secret to fail")
	}
}

func TestTokenServiceGenerateTokenRequiresKeys(t *testing.T) {
	svc := NewTokenService("", "", testLiveKitURL)

	raw, err := svc.GenerateToken("room-1", "participant-1", "Alice", false)
	if !errors.Is(err, auth.ErrKeysMissing) {
		t.Fatalf("GenerateToken error = %v, want %v", err, auth.ErrKeysMissing)
	}
	if raw != "" {
		t.Errorf("GenerateToken returned token %q alongside an error, want empty", raw)
	}
}

func TestTokenServiceGetURL(t *testing.T) {
	svc := NewTokenService(testAPIKey, testAPISecret, testLiveKitURL)

	if got := svc.GetURL(); got != testLiveKitURL {
		t.Errorf("GetURL() = %q, want %q", got, testLiveKitURL)
	}
}

func TestMutedRejoinAdvertisesOwnerRestriction(t *testing.T) {
	svc := NewTokenService(testAPIKey, testAPISecret, testLiveKitURL)
	raw, err := svc.GenerateToken("room", "member", "Guest", true)
	if err != nil {
		t.Fatal(err)
	}
	if verifyToken(t, raw, testAPISecret).Metadata != `{"muted_by_owner":true}` {
		t.Fatal("missing owner restriction")
	}
}
