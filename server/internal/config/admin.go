package config

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// AdminKeys stores only fixed-width digests. Both HTTP entry points check the
// complete list, including entries after a match.
type AdminKeys struct {
	hashes [][sha256.Size]byte
}

func (keys AdminKeys) Valid(candidate string) bool {
	digest := sha256.Sum256([]byte(candidate))
	match := 0
	for i := range keys.hashes {
		match |= subtle.ConstantTimeCompare(digest[:], keys.hashes[i][:])
	}
	return match == 1
}

func loadAdminKeys() (AdminKeys, error) {
	raw, multiple := os.LookupEnv("ADMIN_TOKENS")
	legacy, single := os.LookupEnv("ADMIN_TOKEN")
	if !multiple {
		return SingleAdminKey(legacy)
	}
	if single {
		return AdminKeys{}, fmt.Errorf("configure only one of ADMIN_TOKEN and ADMIN_TOKENS")
	}
	// Never propagate JSON parser errors: they can include parts of the input.
	var entries []json.RawMessage
	if !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &entries) != nil || len(entries) == 0 {
		return AdminKeys{}, fmt.Errorf("ADMIN_TOKENS must be a non-empty JSON array")
	}
	var keys AdminKeys
	ids := make(map[string]bool)
	for i, entry := range entries {
		id, value, ok := adminEntry(entry)
		id = strings.TrimSpace(id)
		switch {
		case !ok:
			return AdminKeys{}, fmt.Errorf("ADMIN_TOKENS entry %d must contain only id and token strings, each once", i+1)
		case id == "" || ids[id]:
			return AdminKeys{}, fmt.Errorf("ADMIN_TOKENS entry %d requires a unique nonblank id", i+1)
		case len(value) < 8 || strings.TrimSpace(value) == "":
			return AdminKeys{}, fmt.Errorf("ADMIN_TOKENS entry %d requires a nonblank token of at least 8 bytes", i+1)
		case keys.Valid(value):
			return AdminKeys{}, fmt.Errorf("ADMIN_TOKENS entry %d repeats a token", i+1)
		}
		ids[id] = true
		keys.hashes = append(keys.hashes, sha256.Sum256([]byte(value)))
	}
	return keys, nil
}

// Parse exact field names and reject duplicate properties instead of
// silently selecting the last value.
func adminEntry(entry json.RawMessage) (string, string, bool) {
	d := json.NewDecoder(strings.NewReader(string(entry)))
	if tok, _ := d.Token(); tok != json.Delim('{') {
		return "", "", false
	}
	fields := map[string]string{}
	for d.More() {
		key, err := d.Token()
		if err != nil || (key != "id" && key != "token") {
			return "", "", false
		}
		k := key.(string)
		if _, dup := fields[k]; dup {
			return "", "", false
		}
		var value string
		if d.Decode(&value) != nil {
			return "", "", false
		}
		fields[k] = value
	}
	return fields["id"], fields["token"], true
}

func SingleAdminKey(value string) (AdminKeys, error) {
	if strings.TrimSpace(value) == "" || len(value) < 8 {
		return AdminKeys{}, fmt.Errorf("ADMIN_TOKEN is required and must be at least 8 bytes")
	}
	return AdminKeys{hashes: [][sha256.Size]byte{sha256.Sum256([]byte(value))}}, nil
}
