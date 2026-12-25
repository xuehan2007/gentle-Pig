package gentledesktopgo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesignManifestAndHandoffs(t *testing.T) {
	dir := t.TempDir()
	root := designRoot(dir)
	if err := os.MkdirAll(filepath.Join(root, "login"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"title":"Login","artboards":[{"file":"01-split.html","title":"Split","width":1440,"height":900}],"feature":"odd/tasks/login.md"}`
	if err := os.WriteFile(filepath.Join(root, "login", "design.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := readDesignManifest(root, "login")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Login" || len(m.Artboards) != 1 || m.Artboards[0].Title != "Split" || m.Feature != "odd/tasks/login.md" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	slugs := listDesignSlugs(dir)
	if len(slugs) != 1 || slugs[0] != "login" {
		t.Fatalf("slugs: %v", slugs)
	}
	// comments
	doc := designCommentsDoc{Version: 1, Comments: []designComment{{ID: "c1", File: "01-split.html", Comment: "tighten spacing", Status: "open"}}}
	if err := writeDesignComments(root, "login", doc); err != nil {
		t.Fatal(err)
	}
	got, err := readDesignComments(root, "login")
	if err != nil || len(got.Comments) != 1 || got.Comments[0].ID != "c1" {
		t.Fatalf("comments roundtrip: %+v %v", got, err)
	}
	// handoffs
	h := designHandoffsDoc{Version: 1, Handoffs: map[string]designHandoff{"01-split.html": {Status: "sent", SentAt: nowISO()}}}
	chosen := "01-split.html"
	h.Chosen = &chosen
	if err := writeDesignHandoffs(root, "login", h); err != nil {
		t.Fatal(err)
	}
	gotH, err := readDesignHandoffs(root, "login")
	if err != nil || gotH.Chosen == nil || *gotH.Chosen != "01-split.html" {
		t.Fatalf("handoffs roundtrip: %+v %v", gotH, err)
	}
	// target resolution
	slug, ab, err := resolveDesignTarget(dir, "login/01-split.html", "implement")
	if err != nil || slug != "login" || ab.File != "01-split.html" {
		t.Fatalf("resolve target: %s %v %v", slug, ab, err)
	}
	if _, _, err := resolveDesignTarget(dir, "login/nope.html", "implement"); err == nil {
		t.Fatal("expected missing artboard error")
	}
}
