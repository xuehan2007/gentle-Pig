package gentledesktopgo

import (
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// fakeRegistry isn't injectable through sdk.Context in a unit test (it needs
// the PiG host), so these tests cover the pure helpers the handlers use.

func TestIsEmptyParams(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", " {} "} {
		if !isEmptyParams(json.RawMessage(raw)) {
			t.Fatalf("%q should be empty", raw)
		}
	}
	for _, raw := range []string{`{"x":1}`, `"a"`, `[1]`} {
		if isEmptyParams(json.RawMessage(raw)) {
			t.Fatalf("%q should not be empty", raw)
		}
	}
}

func TestProviderIDPattern(t *testing.T) {
	for _, id := range []string{"magpie", "openai", "anthropic", "google-gemini", "a.b_c-1"} {
		if !providerID.MatchString(id) {
			t.Fatalf("%q should match", id)
		}
	}
	for _, id := range []string{"", "-bad", "has space", "x/y", strings.Repeat("a", 65)} {
		if providerID.MatchString(id) {
			t.Fatalf("%q should not match", id)
		}
	}
}

func TestMethodsAdvertiseTheEightNewOnes(t *testing.T) {
	s := &rpcState{}
	have := map[string]bool{}
	for _, m := range s.methods() {
		have[m] = true
	}
	for _, m := range []string{
		"get_auth_status", "reload_credentials", "clear_profile_binding",
		"voice_status", "voice_install", "voice_start", "voice_stop", "voice_cancel",
	} {
		if !have[m] {
			t.Fatalf("capabilities is missing %q", m)
		}
	}
	_ = sdk.Context{}
}
