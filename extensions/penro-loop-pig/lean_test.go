package penroloop

import (
	"strings"
	"testing"
)

func TestLeanSettingsFromEnv(t *testing.T) {
	t.Setenv("PENRO_PIG_LEAN", "")
	t.Setenv("PENRO_PIG_MODE", "")
	if settingsFromEnv().Lean {
		t.Fatal("lean must default off")
	}
	t.Setenv("PENRO_PIG_LEAN", "1")
	if !settingsFromEnv().Lean {
		t.Fatal("PENRO_PIG_LEAN=1 must enable lean")
	}
	t.Setenv("PENRO_PIG_LEAN", "")
	t.Setenv("PENRO_PIG_MODE", "l1")
	if !settingsFromEnv().Lean {
		t.Fatal("PENRO_PIG_MODE=l1 must enable lean")
	}
}

func TestLeanStatusText(t *testing.T) {
	p := &plugin{settings: DefaultSettings()}
	st := &sessionState{enabled: true, lean: true, cutIDs: map[string]bool{}}
	if got := p.statusTextLocked(st); !strings.Contains(got, "lean (L1 only)") {
		t.Fatalf("lean status = %q", got)
	}
	st.ingressCount = 2
	st.ingressSaved = 900
	if got := p.statusTextLocked(st); !strings.Contains(got, "L1 2 offloads") || !strings.Contains(got, "900") {
		t.Fatalf("lean status with counts = %q", got)
	}
}
