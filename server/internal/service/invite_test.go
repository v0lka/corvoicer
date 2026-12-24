package service

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

func strconvUnix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

const testInviteSecret = "0123456789abcdef0123456789abcdef"

func TestInviteTokenRoundTrip(t *testing.T) {
	svc := NewInviteService(testInviteSecret)
	expiresAt := time.Now().UTC().Add(time.Hour)

	token := svc.GenerateToken("room-123", expiresAt)
	roomID, err := svc.ValidateToken(token)
	if err != nil {
		t.Fatalf("ValidateToken returned error: %v", err)
	}
	if roomID != "room-123" {
		t.Fatalf("ValidateToken returned room %q, want %q", roomID, "room-123")
	}
}

func TestInviteTokenEmbedsRoomIDAndExpiry(t *testing.T) {
	svc := NewInviteService(testInviteSecret)
	expiresAt := time.Now().UTC().Add(time.Hour).Truncate(time.Second)

	token := svc.GenerateToken("room-42", expiresAt)
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token is not base64url: %v", err)
	}
	parts := strings.SplitN(string(raw), ":", 3)
	if len(parts) != 3 {
		t.Fatalf("expected payload roomID:expiresUnix:sig, got %q", string(raw))
	}
	if parts[0] != "room-42" {
		t.Errorf("embedded roomID = %q, want %q", parts[0], "room-42")
	}
	if parts[1] != strconvUnix(expiresAt) {
		t.Errorf("embedded expiresUnix = %q, want %q", parts[1], strconvUnix(expiresAt))
	}
}

func TestInviteTokenRejectsExpired(t *testing.T) {
	svc := NewInviteService(testInviteSecret)
	token := svc.GenerateToken("room-123", time.Now().UTC().Add(-time.Minute))

	if _, err := svc.ValidateToken(token); !errors.Is(err, domain.ErrInvalidInviteToken) {
		t.Fatalf("expected ErrInvalidInviteToken for expired token, got %v", err)
	}
}

func TestInviteTokenRejectsTamperedSignature(t *testing.T) {
	svc := NewInviteService(testInviteSecret)
	token := svc.GenerateToken("room-123", time.Now().UTC().Add(time.Hour))

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token is not base64url: %v", err)
	}
	parts := strings.SplitN(string(raw), ":", 3)
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("signature is not base64url: %v", err)
	}
	sig[0] ^= 0xFF
	tampered := base64.RawURLEncoding.EncodeToString(
		[]byte(parts[0] + ":" + parts[1] + ":" + base64.RawURLEncoding.EncodeToString(sig)),
	)

	if _, err := svc.ValidateToken(tampered); !errors.Is(err, domain.ErrInvalidInviteToken) {
		t.Fatalf("expected ErrInvalidInviteToken for tampered signature, got %v", err)
	}
}

func TestInviteTokenRejectsMalformed(t *testing.T) {
	svc := NewInviteService(testInviteSecret)
	for _, token := range []string{"", "not-a-token", base64.RawURLEncoding.EncodeToString([]byte("onlyroom"))} {
		if _, err := svc.ValidateToken(token); !errors.Is(err, domain.ErrInvalidInviteToken) {
			t.Errorf("token %q: expected ErrInvalidInviteToken, got %v", token, err)
		}
	}
}

func TestHashTokenIsSHA256OfToken(t *testing.T) {
	svc := NewInviteService(testInviteSecret)
	token := svc.GenerateToken("room-123", time.Now().UTC().Add(time.Hour))

	hash := svc.HashToken(token)
	if hash == token {
		t.Fatal("hash must not equal the raw token")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(hash)
	if err != nil {
		t.Fatalf("hash is not base64url: %v", err)
	}
	if len(decoded) != 32 {
		t.Fatalf("decoded hash length = %d, want 32 (SHA-256)", len(decoded))
	}
	if svc.HashToken(token) != hash {
		t.Fatal("HashToken is not deterministic")
	}
}
