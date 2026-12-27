package handlers

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

// tsTypesPath is web/src/types/index.ts relative to this package (the single TS
// definition of the wire contract).
var tsTypesPath = filepath.Join("..", "..", "..", "..", "web", "src", "types", "index.ts")

// parseTSInterfaces extracts, for every `export interface <Name> { ... }` in src,
// the top-level field names (nested object fields are not flattened).
func parseTSInterfaces(t *testing.T, src string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	current := ""
	depth := 0

	for _, raw := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "export interface ") {
			name := strings.TrimPrefix(trimmed, "export interface ")
			name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "{"))
			current = name
			depth = 1
			out[current] = nil
			continue
		}
		if current == "" {
			continue
		}
		if trimmed == "}" {
			depth--
			if depth == 0 {
				current = ""
			}
			continue
		}
		if depth != 1 || trimmed == "" {
			continue
		}
		if idx := strings.Index(trimmed, ": {"); idx >= 0 {
			field := strings.TrimSuffix(strings.TrimSpace(trimmed[:idx]), "?")
			out[current] = append(out[current], field)
			depth++
			continue
		}
		field := trimmed
		if idx := strings.Index(field, ":"); idx >= 0 {
			field = field[:idx]
		}
		field = strings.TrimSuffix(strings.TrimSpace(field), "?")
		if field != "" {
			out[current] = append(out[current], field)
		}
	}
	return out
}

// goJSONFields returns the JSON field names of a struct type.
func goJSONFields(t *testing.T, sample any) map[string]bool {
	t.Helper()
	typ := reflect.TypeOf(sample)
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		t.Fatalf("goJSONFields: %v is not a struct", typ)
	}
	out := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		out[name] = true
	}
	return out
}

type wirePair struct {
	tsInterface string
	goSample    any
	// clientOnly: TS fields intentionally absent from the Go response.
	clientOnly map[string]bool
	// serverOnly: Go fields intentionally absent from the TS type.
	serverOnly map[string]bool
}

// TestWireTypesMatchTS enforces that Go JSON tags and web/src/types/index.ts stay
// a single contract: every server field is typed on the client and vice versa,
// apart from explicitly listed exceptions.
func TestWireTypesMatchTS(t *testing.T) {
	src, err := os.ReadFile(tsTypesPath)
	if err != nil {
		t.Fatalf("read %s: %v", tsTypesPath, err)
	}
	ts := parseTSInterfaces(t, string(src))

	pairs := []wirePair{
		{tsInterface: "CinemaCommand", goSample: service.CinemaCommand{}},
		{tsInterface: "CinemaPerson", goSample: service.CinemaPerson{}},
		{tsInterface: "CinemaPoll", goSample: service.CinemaPoll{}},
		{tsInterface: "CinemaView", goSample: service.CinemaView{}},
		{tsInterface: "RoomPreview", goSample: service.RoomPreview{}},
		{tsInterface: "RoomInfo", goSample: createRoomResponse{}},
		{tsInterface: "JoinResult", goSample: joinRoomResponse{}},
		{tsInterface: "RejoinResult", goSample: rejoinRoomResponse{}},
		{tsInterface: "ChatMessage", goSample: domain.ChatItem{}, clientOnly: map[string]bool{"not_persisted": true}},
		{
			tsInterface: "WhipInfo",
			goSample:    service.StartStreamResult{},
			serverOnly: map[string]bool{
				"stream_session_id":            true,
				"ingress_id":                   true,
				"ingress_participant_identity": true,
			},
		},
		{tsInterface: "DelegationCommand", goSample: service.DelegationCommand{}},
		{tsInterface: "DelegationView", goSample: service.DelegationView{}},
		{tsInterface: "StartStreamRequest", goSample: startStreamRequest{}},
		{tsInterface: "StartStreamResult", goSample: service.StartStreamResult{}},
		{tsInterface: "ValidateAdminTokenResult", goSample: validateAdminTokenResponse{}},
		{tsInterface: "StopStreamResult", goSample: stopStreamResponse{}},
		{tsInterface: "LeaveResult", goSample: leaveRoomResponse{}},
		{tsInterface: "CloseRoomResult", goSample: closeRoomResponse{}},
		{tsInterface: "MuteResult", goSample: muteResponse{}},
		{tsInterface: "KickResult", goSample: kickResponse{}},
		{tsInterface: "SendMessageResult", goSample: service.SendMessageResult{}},
		{tsInterface: "ChatHistoryResponse", goSample: domain.ChatPage{}},
		{tsInterface: "ChatCommand", goSample: domain.ChatCommand{}}, {tsInterface: "Reaction", goSample: domain.Reaction{}},
		{tsInterface: "ApiErrorBody", goSample: api.ErrorResponse{}},
	}

	// tsOnlyInterfaces are exported from web/src/types/index.ts but are not
	// wire responses, so they have no Go counterpart to pin.
	tsOnlyInterfaces := map[string]bool{"LiveKitParams": true}

	covered := map[string]bool{}
	for _, p := range pairs {
		covered[p.tsInterface] = true
	}
	for name := range ts {
		if !covered[name] && !tsOnlyInterfaces[name] {
			t.Errorf("TS interface %q in %s is not covered: add a wire pair in TestWireTypesMatchTS or list it in tsOnlyInterfaces", name, tsTypesPath)
		}
	}

	for _, p := range pairs {
		tsFields, ok := ts[p.tsInterface]
		if !ok {
			t.Errorf("TS interface %q not found in %s", p.tsInterface, tsTypesPath)
			continue
		}
		tsSet := map[string]bool{}
		for _, f := range tsFields {
			tsSet[f] = true
		}
		goSet := goJSONFields(t, p.goSample)

		for f := range goSet {
			if !tsSet[f] && !p.serverOnly[f] {
				t.Errorf("%s: Go field %q has no counterpart in TS interface %s", p.tsInterface, f, p.tsInterface)
			}
		}
		for f := range tsSet {
			if !goSet[f] && !p.clientOnly[f] {
				t.Errorf("%s: TS field %q has no counterpart in the Go response", p.tsInterface, f)
			}
		}
	}
}

// TestTSWireTypesPresent guards the interface names the sync test relies on.
func TestTSWireTypesPresent(t *testing.T) {
	src, err := os.ReadFile(tsTypesPath)
	if err != nil {
		t.Fatalf("read %s: %v", tsTypesPath, err)
	}
	ts := parseTSInterfaces(t, string(src))

	names := make([]string, 0, len(ts))
	for n := range ts {
		names = append(names, n)
	}
	sort.Strings(names)
	t.Logf("TS interfaces: %v", names)

	for _, want := range []string{
		"RoomInfo", "JoinResult", "RejoinResult", "ChatMessage", "WhipInfo",
		"RoomPreview", "StartStreamResult", "ValidateAdminTokenResult", "StopStreamResult",
		"LeaveResult", "CloseRoomResult", "MuteResult", "KickResult", "SendMessageResult",
		"ChatHistoryResponse", "ApiErrorBody", "LiveKitParams",
	} {
		if _, ok := ts[want]; !ok {
			t.Errorf("expected TS interface %q in %s", want, tsTypesPath)
		}
	}
}
