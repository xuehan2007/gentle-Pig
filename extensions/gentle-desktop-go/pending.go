package gentledesktopgo

import (
	"sync"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

var desktopState *rpcState

var (
	pendingMu  sync.Mutex
	pendingDoc map[string]any
)

func pendingSection() any {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	if pendingDoc == nil {
		return nil
	}
	return pendingDoc
}

func setPendingQuestion(ctx sdk.Context, doc map[string]any) {
	doc["openedAt"] = time.Now().UTC().Format(time.RFC3339)
	doc["terminalOnly"] = false
	pendingMu.Lock()
	pendingDoc = doc
	pendingMu.Unlock()
	if desktopState != nil {
		desktopState.pushSessionSnapshot(ctx, map[string]any{"pendingQuestion": doc})
	}
}

func clearPendingQuestion(ctx sdk.Context) {
	pendingMu.Lock()
	pendingDoc = nil
	pendingMu.Unlock()
	if desktopState != nil {
		desktopState.pushSessionSnapshot(ctx, map[string]any{"pendingQuestion": nil})
	}
}
