package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vkochetkov/corvoicer/server/internal/service"
)

// newMessageMux wires the message handler on a ServeMux so path values
// ({room_id}) are populated. Repositories are nil on purpose: text validation
// runs before any repository access, which is exactly what these tests cover.
func newMessageMux() *http.ServeMux {
	mux := http.NewServeMux()
	NewMessageHandler(service.NewMessageService(nil, nil, 5000)).Register(mux)
	return mux
}

func postMessage(t *testing.T, mux *http.ServeMux, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/rooms/room-a/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error response: %v (body: %s)", err, rec.Body.String())
	}
	return resp.Error.Code
}

func TestSendMessageRejectsOversizeTextWith400(t *testing.T) {
	mux := newMessageMux()

	// 2001 Cyrillic runes exceed the 1-2000 character limit.
	text := strings.Repeat("я", 2001)
	body, err := json.Marshal(map[string]string{
		"participant_session_id": "p1",
		"client_message_id":      "c1",
		"text":                   text,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	rec := postMessage(t, mux, string(body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if code := errorCode(t, rec); code != "INVALID_MESSAGE" {
		t.Fatalf("expected error code INVALID_MESSAGE, got %q", code)
	}
}

func TestSendMessageRejectsEmptyTextWith400(t *testing.T) {
	mux := newMessageMux()

	rec := postMessage(t, mux, `{"participant_session_id":"p1","client_message_id":"c1","text":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if code := errorCode(t, rec); code != "INVALID_MESSAGE" {
		t.Fatalf("expected error code INVALID_MESSAGE, got %q", code)
	}
}

func TestSendMessageRejectsMissingFieldsWith400(t *testing.T) {
	mux := newMessageMux()

	cases := map[string]string{
		"missing participant_session_id": `{"client_message_id":"c1","text":"hello"}`,
		"missing client_message_id":      `{"participant_session_id":"p1","text":"hello"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := postMessage(t, mux, body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected HTTP 400, got %d (body: %s)", rec.Code, rec.Body.String())
			}
			if code := errorCode(t, rec); code != "MISSING_FIELDS" {
				t.Fatalf("expected error code MISSING_FIELDS, got %q", code)
			}
		})
	}
}
