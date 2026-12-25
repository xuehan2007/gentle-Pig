package gentledesktopgo

import (
	"strings"
	"testing"
)

func TestGenuiKindsNormalizeAndSummarize(t *testing.T) {
	cases := []struct {
		kind  string
		raw   map[string]any
		want  string
	}{
		{"diagram", map[string]any{
			"nodes": []any{map[string]any{"id": "a", "label": "API"}, map[string]any{"id": "b", "label": "DB", "kind": "database"}},
			"edges": []any{map[string]any{"from": "a", "to": "b", "label": "queries"}},
		}, "2 nodes, 1 edge"},
		{"table", map[string]any{
			"columns": []any{map[string]any{"key": "name", "label": "Name"}, map[string]any{"key": "n", "label": "N", "type": "number"}},
			"rows":    []any{map[string]any{"id": "r1", "cells": map[string]any{"name": "a", "n": 1}}},
		}, "2 columns, 1 row"},
		{"form", map[string]any{
			"fields": []any{map[string]any{"id": "env", "type": "radio", "label": "Environment", "options": []any{"staging", "prod"}, "required": true}, map[string]any{"id": "notes", "type": "textarea", "label": "Notes"}},
		}, "2 fields"},
		{"checklist", map[string]any{
			"items": []any{map[string]any{"id": "backup", "label": "Back up the DB"}, map[string]any{"id": "migrate", "label": "Run migrations", "items": []any{map[string]any{"id": "users", "label": "users table"}}}},
		}, "3"},
		{"kanban", map[string]any{
			"columns": []any{map[string]any{"id": "todo", "label": "To do"}, map[string]any{"id": "doing", "label": "Doing", "limit": 3}, map[string]any{"id": "done", "label": "Done"}},
			"cards":   []any{map[string]any{"id": "oauth", "title": "OAuth login", "column": "doing", "tags": []any{"backend"}}},
		}, "1 card"},
		{"chart", map[string]any{
			"type": "line", "labels": []any{"Mon", "Tue", "Wed"},
			"series": []any{map[string]any{"name": "api", "values": []any{120, 135, 98}}}, "unit": "ms",
		}, "line chart, 1 series"},
		{"html", map[string]any{"html": "<h1>hi</h1>", "height": 400, "data": map[string]any{"a": 1}}, "HTML UI"},
		{"review", map[string]any{
			"summary": "login → sign_in",
			"files": []any{map[string]any{
				"path": "src/auth.ts",
				"hunks": []any{map[string]any{
					"id": "auth-1", "header": "export function", "oldStart": 12, "newStart": 12,
					"lines": []any{" export function", "-login(user) {", "+signIn(user) {", "   return check(user);"},
				}},
			}},
		}, "Review"},
		{"sequence", map[string]any{
			"participants": []any{map[string]any{"id": "web", "label": "Web", "kind": "actor"}, map[string]any{"id": "api", "label": "API"}, map[string]any{"id": "db", "label": "Users DB", "kind": "db"}},
			"messages":     []any{map[string]any{"from": "web", "to": "api", "label": "POST /login"}, map[string]any{"from": "api", "to": "db", "label": "find user"}},
		}, "3 participants, 2 messages"},
		{"erd", map[string]any{
			"tables": []any{map[string]any{"id": "users", "columns": []any{map[string]any{"name": "id", "type": "uuid", "pk": true}, map[string]any{"name": "email", "type": "text", "unique": true}}}},
		}, "1 table"},
		{"state", map[string]any{
			"states":      []any{map[string]any{"id": "start", "kind": "initial"}, "Draft", "Review", map[string]any{"id": "merged", "kind": "final"}},
			"transitions": []any{map[string]any{"from": "start", "to": "Draft"}, map[string]any{"from": "Draft", "to": "Review", "event": "submit"}},
			"current":     "Review",
		}, "4 states, 2 transitions"},
		{"timeline", map[string]any{
			"tasks": []any{map[string]any{"id": "design", "label": "Design", "start": "2026-03-02", "duration": 5}, map[string]any{"id": "build", "label": "Build", "start": "2026-03-09", "end": "2026-03-20", "dependsOn": []any{"design"}, "progress": 30}},
		}, "2 tasks"},
	}
	for _, c := range cases {
		spec, err := genuiNormalize(c.kind, c.raw)
		if err != nil {
			t.Fatalf("%s: normalize: %v", c.kind, err)
		}
		s := &genuiSurface{ID: "ui-1", Version: 1, Kind: c.kind, Title: "T", Spec: spec}
		sum := genuiSummary(s)
		if !strings.Contains(sum, c.want) {
			t.Fatalf("%s: summary %q does not contain %q", c.kind, sum, c.want)
		}
	}
}

func TestGenuiPatchTableAndChecklist(t *testing.T) {
	// table patch: cells merge, rows removed
	spec, err := genuiNormalize("table", map[string]any{
		"columns": []any{map[string]any{"key": "name", "label": "Name"}, map[string]any{"key": "n", "label": "N", "type": "number"}},
		"rows":    []any{map[string]any{"id": "r1", "cells": map[string]any{"name": "a", "n": 1}}, map[string]any{"id": "r2", "cells": map[string]any{"name": "b", "n": 2}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	next, err := genuiPatch("table", spec, map[string]any{
		"rows":   []any{map[string]any{"id": "r1", "cells": map[string]any{"n": 9}}},
		"remove": map[string]any{"rows": []any{"r2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := genuiAsMapSlice(next["rows"])
	if len(rows) != 1 {
		t.Fatalf("want 1 row after remove, got %d", len(rows))
	}
	cells, _ := rows[0]["cells"].(map[string]any)
	n, _ := genuiNum(cells["n"])
	if cells["name"] != "a" || n != 9 {
		t.Fatalf("cells merge wrong: %v", cells)
	}

	// checklist patch: add item, mark done
	cl, err := genuiNormalize("checklist", map[string]any{"items": []any{map[string]any{"id": "a", "label": "A"}}})
	if err != nil {
		t.Fatal(err)
	}
	cl2, err := genuiPatch("checklist", cl, map[string]any{"items": []any{map[string]any{"id": "a", "status": "done"}, map[string]any{"id": "b", "label": "B"}}})
	if err != nil {
		t.Fatal(err)
	}
	items := genuiAsMapSlice(cl2["items"])
	if len(items) != 2 {
		t.Fatalf("want 2 checklist items, got %d", len(items))
	}
	if items[0]["done"] != true {
		t.Fatalf("item a should be done: %v", items[0])
	}
}
