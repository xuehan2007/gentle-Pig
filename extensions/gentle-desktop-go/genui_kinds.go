package gentledesktopgo

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// The twelve gentle_ui kinds: normalize (validate and canonicalize the spec),
// patch (merge a patch into the current spec), summary (the text the model
// reads back). Ported from gentle-ui.ts's normalize*/patch*/summary* family.

func genuiNormalize(kind string, raw any) (map[string]any, error) {
	switch kind {
	case "table":
		return genuiNormalizeTable(raw)
	case "form":
		return genuiNormalizeForm(raw)
	case "checklist":
		return genuiNormalizeChecklist(raw)
	case "kanban":
		return genuiNormalizeKanban(raw)
	case "chart":
		return genuiNormalizeChart(raw)
	case "html":
		return genuiNormalizeHTML(raw)
	case "review":
		return genuiNormalizeReview(raw)
	case "sequence":
		return genuiNormalizeSequence(raw)
	case "erd":
		return genuiNormalizeERD(raw)
	case "state":
		return genuiNormalizeState(raw)
	case "timeline":
		return genuiNormalizeTimeline(raw)
	default:
		return genuiNormalizeDiagram(raw)
	}
}

func genuiPatch(kind string, spec map[string]any, patch map[string]any) (map[string]any, error) {
	switch kind {
	case "table":
		return genuiPatchTable(spec, patch)
	case "form":
		return genuiPatchForm(spec, patch)
	case "checklist":
		return genuiPatchChecklist(spec, patch)
	case "kanban":
		return genuiPatchKanban(spec, patch)
	case "chart":
		return genuiPatchChart(spec, patch)
	case "html":
		return genuiPatchHTML(spec, patch)
	case "review":
		return genuiPatchReview(spec, patch)
	case "sequence":
		return genuiPatchSequence(spec, patch)
	case "erd":
		return genuiPatchERD(spec, patch)
	case "state":
		return genuiPatchState(spec, patch)
	case "timeline":
		return genuiPatchTimeline(spec, patch)
	default:
		return genuiPatchDiagram(spec, patch)
	}
}

type genuiErrors struct{ msgs []string }

func (e *genuiErrors) fail(msg string) {
	if len(e.msgs) < genuiMaxErrors {
		e.msgs = append(e.msgs, msg)
	}
}

func (e *genuiErrors) check() error {
	if len(e.msgs) > 0 {
		return fmt.Errorf("%s", strings.Join(e.msgs, "; "))
	}
	return nil
}

// genuiRef normalizes a code ref: {path, line?, endLine?} or "path:line".
func genuiRef(v any, errs *genuiErrors) map[string]any {
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		path := s
		line := 0
		if i := strings.LastIndex(s, ":"); i > 0 {
			if n, err := strconv.Atoi(s[i+1:]); err == nil && n > 0 {
				path = s[:i]
				line = n
			}
		}
		out := map[string]any{"path": path}
		if line > 0 {
			out["line"] = line
		}
		return out
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	path := genuiOptionalText(m["path"], 300)
	if path == "" {
		return nil
	}
	out := map[string]any{"path": path}
	if n, ok := genuiNum(m["line"]); ok && n > 0 {
		out["line"] = int(n)
	}
	if n, ok := genuiNum(m["endLine"]); ok && n > 0 {
		out["endLine"] = int(n)
	}
	return out
}

// ── diagram ─────────────────────────────────────────────────────────────────

func genuiNormalizeDiagram(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec must be an object with a nodes array")
	}
	nodesRaw := genuiAsList(m["nodes"])
	if nodesRaw == nil {
		return nil, fmt.Errorf("spec.nodes must be an array")
	}
	errs := &genuiErrors{}
	groups := []map[string]any{}
	groupIDs := map[string]bool{}
	for i, it := range genuiAsList(m["groups"]) {
		gm, ok := it.(map[string]any)
		if !ok {
			errs.fail(fmt.Sprintf("group %d must be an object", i+1))
			continue
		}
		id := genuiIDText(gm["id"])
		if id == "" {
			errs.fail(fmt.Sprintf("group %d has no id", i+1))
			continue
		}
		if groupIDs[id] {
			errs.fail(fmt.Sprintf("duplicate group id %q", id))
			continue
		}
		groupIDs[id] = true
		label := genuiOptionalText(gm["label"], genuiMaxLabel)
		if label == "" {
			label = id
		}
		g := map[string]any{"id": id, "label": label}
		if d := genuiOptionalText(gm["description"], genuiMaxText); d != "" {
			g["description"] = d
		}
		if c := genuiStyleColor(gm["color"]); c != "" {
			g["color"] = c
		}
		groups = append(groups, g)
	}
	nodes := []map[string]any{}
	nodeIDs := map[string]bool{}
	for i, it := range nodesRaw {
		nm, ok := it.(map[string]any)
		if !ok {
			errs.fail(fmt.Sprintf("node %d must be an object", i+1))
			continue
		}
		id := genuiIDText(nm["id"])
		if id == "" {
			errs.fail(fmt.Sprintf("node %d has no id", i+1))
			continue
		}
		if nodeIDs[id] {
			errs.fail(fmt.Sprintf("duplicate node id %q", id))
			continue
		}
		nodeIDs[id] = true
		label := genuiOptionalText(nm["label"], genuiMaxLabel)
		if label == "" {
			label = id
		}
		kind := genuiLower(nm["kind"])
		if !genuiContains(genuiNodeKinds, kind) {
			kind = "service"
		}
		n := map[string]any{"id": id, "label": label, "kind": kind}
		if g, ok := nm["group"].(string); ok && g != "" {
			if !groupIDs[g] {
				errs.fail(fmt.Sprintf("node %q is in group %q, which is not in groups", id, g))
			} else {
				n["group"] = g
			}
		}
		if d := genuiOptionalText(nm["description"], genuiMaxText); d != "" {
			n["description"] = d
		}
		if t := genuiOptionalText(nm["tech"], genuiMaxLabel); t != "" {
			n["tech"] = t
		}
		if s := genuiLower(nm["status"]); genuiContains(genuiStatuses, s) {
			n["status"] = s
		}
		if ref := genuiRef(nm["ref"], errs); ref != nil {
			n["ref"] = ref
		}
		if c := genuiStyleColor(nm["color"]); c != "" {
			n["color"] = c
		}
		if ic := genuiStyleIcon(nm["icon"]); ic != "" {
			n["icon"] = ic
		}
		nodes = append(nodes, n)
	}
	edges := []map[string]any{}
	seenEdges := map[string]bool{}
	for i, it := range genuiAsList(m["edges"]) {
		em, ok := it.(map[string]any)
		if !ok {
			errs.fail(fmt.Sprintf("edge %d must be an object", i+1))
			continue
		}
		from, _ := em["from"].(string)
		to, _ := em["to"].(string)
		if !nodeIDs[from] {
			errs.fail(fmt.Sprintf("edge %d starts at %q, which is not a node", i+1, from))
			continue
		}
		if !nodeIDs[to] {
			errs.fail(fmt.Sprintf("edge %d ends at %q, which is not a node", i+1, to))
			continue
		}
		id := genuiIDText(em["id"])
		if id == "" {
			id = from + "->" + to
		}
		if seenEdges[id] {
			errs.fail(fmt.Sprintf("duplicate edge id %q", id))
			continue
		}
		seenEdges[id] = true
		style := genuiLower(em["style"])
		if !genuiContains(genuiEdgeStyles, style) {
			style = "sync"
		}
		e := map[string]any{"id": id, "from": from, "to": to, "style": style}
		if l := genuiOptionalText(em["label"], genuiMaxLabel); l != "" {
			e["label"] = l
		}
		if c := genuiStyleColor(em["color"]); c != "" {
			e["color"] = c
		}
		edges = append(edges, e)
	}
	if err := errs.check(); err != nil {
		return nil, fmt.Errorf("invalid diagram spec: %s", err)
	}
	dir := "LR"
	if strings.ToUpper(genuiLower(m["direction"])) == "TB" {
		dir = "TB"
	}
	return map[string]any{"direction": dir, "groups": groups, "nodes": nodes, "edges": edges}, nil
}

func genuiPatchDiagram(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	goneNodes := genuiRemoved(patch, "nodes")
	goneEdges := genuiRemoved(patch, "edges")
	goneGroups := genuiRemoved(patch, "groups")
	upsertByID := func(list []map[string]any, items any, key string) []map[string]any {
		seen := map[string]int{}
		for i, it := range list {
			if id, ok := it[key].(string); ok {
				seen[id] = i
			}
		}
		for _, it := range genuiAsMapSlice(items) {
			id := genuiIDText(it[key])
			if id == "" {
				continue
			}
			if i, ok := seen[id]; ok {
				for k, v := range it {
					if k == key {
						continue
					}
					if v == nil {
						delete(list[i], k)
					} else {
						list[i][k] = v
					}
				}
			} else {
				seen[id] = len(list)
				list = append(list, genuiCloneMap(it))
			}
		}
		return list
	}
	nodes := genuiAsMapSlice(next["nodes"])
	groups := genuiAsMapSlice(next["groups"])
	edges := genuiAsMapSlice(next["edges"])
	var kn, ke, kg []map[string]any
	for _, n := range nodes {
		if id, _ := n["id"].(string); !goneNodes[id] {
			kn = append(kn, n)
		}
	}
	for _, g := range groups {
		if id, _ := g["id"].(string); !goneGroups[id] {
			kg = append(kg, g)
		}
	}
	for _, e := range edges {
		id, _ := e["id"].(string)
		from, _ := e["from"].(string)
		to, _ := e["to"].(string)
		if !goneEdges[id] && !goneNodes[from] && !goneNodes[to] {
			ke = append(ke, e)
		}
	}
	kn = upsertByID(kn, patch["nodes"], "id")
	ke = upsertByID(ke, patch["edges"], "id")
	kg = upsertByID(kg, patch["groups"], "id")
	out := map[string]any{"nodes": kn, "edges": ke, "groups": kg}
	if d, ok := patch["direction"]; ok {
		out["direction"] = d
	} else if d, ok := next["direction"]; ok {
		out["direction"] = d
	}
	return genuiNormalizeDiagram(out)
}

func genuiSummaryDiagram(s *genuiSurface) string {
	spec := s.Spec
	nodes := genuiAsMapSlice(spec["nodes"])
	edges := genuiAsMapSlice(spec["edges"])
	lines := []string{fmt.Sprintf("Diagram \"%s\" (%s, v%d) is shown to the user (%s, %s).",
		s.Title, s.ID, s.Version, genuiPlural(len(nodes), "node"), genuiPlural(len(edges), "edge"))}
	parts := make([]string, 0, len(nodes))
	for _, n := range nodes {
		parts = append(parts, fmt.Sprintf("%s (%s)", n["label"], n["kind"]))
	}
	lines = append(lines, genuiListed("Nodes", parts))
	eparts := make([]string, 0, len(edges))
	for _, e := range edges {
		eparts = append(eparts, fmt.Sprintf("%s → %s", e["from"], e["to"]))
	}
	lines = append(lines, genuiListed("Edges", eparts))
	lines = append(lines, fmt.Sprintf("The user can edit the diagram; their edits arrive as \"%s\" messages.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

// ── table ───────────────────────────────────────────────────────────────────

func genuiNormalizeTable(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.columns must be an array")
	}
	colsRaw := genuiAsList(m["columns"])
	if colsRaw == nil {
		return nil, fmt.Errorf("spec.columns must be an array")
	}
	errs := &genuiErrors{}
	if len(colsRaw) == 0 {
		errs.fail("a table needs at least one column")
	}
	columns := []map[string]any{}
	for i, c := range colsRaw {
		key := ""
		if cm, ok := c.(map[string]any); ok {
			key = genuiIDText(cm["key"])
			if key == "" {
				key = genuiIDText(cm["id"])
			}
		} else {
			key = genuiIDText(c)
		}
		if key == "" {
			errs.fail(fmt.Sprintf("column #%d has no key", i+1))
			continue
		}
		dup := false
		for _, o := range columns {
			if o["key"] == key {
				dup = true
			}
		}
		if dup {
			errs.fail(fmt.Sprintf("duplicate column key %q", key))
			continue
		}
		cm, _ := c.(map[string]any)
		given := genuiLower(cm["type"])
		typ := "text"
		if genuiContains(genuiColumnTypes, given) {
			typ = given
		}
		align := "left"
		if cm != nil && genuiContains(genuiAligns, genuiLower(cm["align"])) {
			align = genuiLower(cm["align"])
		} else if typ == "number" {
			align = "right"
		}
		label := genuiOptionalText(cm["label"], genuiMaxLabel)
		if label == "" {
			label = key
		}
		columns = append(columns, map[string]any{"key": key, "label": label, "type": typ, "align": align})
	}
	rowsRaw := genuiAsList(m["rows"])
	rows := []map[string]any{}
	for i, r := range rowsRaw {
		rm, _ := r.(map[string]any)
		id := ""
		if rm != nil {
			id = genuiIDText(rm["id"])
		}
		if id == "" {
			id = "row-" + strconv.Itoa(i+1)
		}
		dup := false
		for _, o := range rows {
			if o["id"] == id {
				dup = true
			}
		}
		if dup {
			errs.fail(fmt.Sprintf("duplicate row id %q", id))
			continue
		}
		cells := map[string]any{}
		if rm != nil {
			if rc, ok := rm["cells"].(map[string]any); ok {
				cells = rc
			}
		}
		rows = append(rows, map[string]any{"id": id, "cells": cells})
	}
	if err := errs.check(); err != nil {
		return nil, fmt.Errorf("invalid table spec: %s", err)
	}
	out := map[string]any{
		"columns": columns, "rows": rows,
		"editable": m["editable"] == true,
		"selectable": m["selectable"] != false,
	}
	return out, nil
}

func genuiPatchTable(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	goneRows := genuiRemoved(patch, "rows")
	goneCols := genuiRemoved(patch, "columns")
	cols := genuiAsMapSlice(next["columns"])
	var kc []map[string]any
	for _, c := range cols {
		if k, _ := c["key"].(string); !goneCols[k] {
			kc = append(kc, c)
		}
	}
	rows := genuiAsMapSlice(next["rows"])
	var kr []map[string]any
	for _, r := range rows {
		if id, _ := r["id"].(string); !goneRows[id] {
			kr = append(kr, r)
		}
	}
	kc = genuiUpsertByKey(kc, patch["columns"], "key")
	// Rows merge: an existing row's cells merge key by key (null deletes a cell).
	{
		seen := map[string]int{}
		for i, it := range kr {
			if id, ok := it["id"].(string); ok {
				seen[id] = i
			}
		}
		for _, it := range genuiAsMapSlice(patch["rows"]) {
			id := genuiIDText(it["id"])
			if id == "" {
				kr = append(kr, genuiCloneMap(it))
				continue
			}
			i, ok := seen[id]
			if !ok {
				seen[id] = len(kr)
				kr = append(kr, genuiCloneMap(it))
				continue
			}
			cells, _ := kr[i]["cells"].(map[string]any)
			if cells == nil {
				cells = map[string]any{}
			}
			if incoming, ok := it["cells"].(map[string]any); ok {
				for k, v := range incoming {
					if v == nil {
						delete(cells, k)
					} else {
						cells[k] = v
					}
				}
			}
			kr[i]["cells"] = cells
		}
	}
	next["columns"] = kc
	next["rows"] = kr
	genuiScalars(next, patch, []string{"sort", "selection", "editable", "selectable", "live"})
	return genuiNormalizeTable(next)
}

func genuiUpsertByKey(list []map[string]any, items any, key string) []map[string]any {
	seen := map[string]int{}
	for i, it := range list {
		if id, ok := it[key].(string); ok {
			seen[id] = i
		}
	}
	for _, it := range genuiAsMapSlice(items) {
		id := genuiIDText(it[key])
		if id == "" {
			list = append(list, genuiCloneMap(it))
			continue
		}
		if i, ok := seen[id]; ok {
			for k, v := range it {
				if k == key {
					continue
				}
				if v == nil {
					delete(list[i], k)
				} else {
					list[i][k] = v
				}
			}
		} else {
			seen[id] = len(list)
			list = append(list, genuiCloneMap(it))
		}
	}
	return list
}

func genuiSummaryTable(s *genuiSurface) string {
	cols := genuiAsMapSlice(s.Spec["columns"])
	rows := genuiAsMapSlice(s.Spec["rows"])
	lines := []string{fmt.Sprintf("Table \"%s\" (%s, v%d) is shown to the user (%s, %s).",
		s.Title, s.ID, s.Version, genuiPlural(len(cols), "column"), genuiPlural(len(rows), "row"))}
	cp := make([]string, 0, len(cols))
	for _, c := range cols {
		cp = append(cp, fmt.Sprintf("%s \"%s\" (%s)", c["key"], c["label"], c["type"]))
	}
	lines = append(lines, genuiListed("Columns", cp))
	for i, r := range rows {
		if i >= 20 {
			lines = append(lines, fmt.Sprintf("… and %d more rows", len(rows)-20))
			break
		}
		cells, _ := r["cells"].(map[string]any)
		parts := make([]string, 0, len(cols))
		for _, c := range cols {
			k, _ := c["key"].(string)
			v := ""
			if cells != nil {
				v = genuiCellText(cells[k])
			}
			if v == "" {
				v = "—"
			}
			parts = append(parts, genuiCut(v, 40))
		}
		lines = append(lines, fmt.Sprintf("%s: %s", r["id"], strings.Join(parts, " | ")))
	}
	lines = append(lines, fmt.Sprintf("The user can sort and filter; their edits arrive as \"%s\" messages.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

func genuiCellText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "yes"
		}
		return "no"
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// ── form ────────────────────────────────────────────────────────────────────

func genuiNormalizeForm(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.fields must be an array")
	}
	fieldsRaw := genuiAsList(m["fields"])
	if fieldsRaw == nil {
		return nil, fmt.Errorf("spec.fields must be an array")
	}
	errs := &genuiErrors{}
	if len(fieldsRaw) == 0 {
		errs.fail("a form needs at least one field")
	}
	fields := []map[string]any{}
	seen := map[string]bool{}
	for i, f := range fieldsRaw {
		fm, ok := f.(map[string]any)
		if !ok {
			errs.fail(fmt.Sprintf("field #%d has no id", i+1))
			continue
		}
		id := genuiIDText(fm["id"])
		if id == "" {
			errs.fail(fmt.Sprintf("field #%d has no id", i+1))
			continue
		}
		if seen[id] {
			errs.fail(fmt.Sprintf("duplicate field id %q", id))
			continue
		}
		seen[id] = true
		typ := "text"
		if fm["type"] != nil {
			typ = genuiLower(fm["type"])
		}
		if !genuiContains(genuiFieldTypes, typ) {
			errs.fail(fmt.Sprintf("field %q: unknown type %v", id, fm["type"]))
			continue
		}
		label := genuiOptionalText(fm["label"], genuiMaxText)
		if label == "" {
			label = id
		}
		field := map[string]any{"id": id, "type": typ, "label": label}
		if h := genuiOptionalText(fm["help"], genuiMaxText); h != "" {
			field["help"] = h
		}
		if p := genuiOptionalText(fm["placeholder"], genuiMaxLabel); p != "" {
			field["placeholder"] = p
		}
		if fm["required"] == true {
			field["required"] = true
		}
		if fm["custom"] == true && (typ == "select" || typ == "multiselect" || typ == "radio") {
			field["custom"] = true
		}
		if optsRaw := genuiAsList(fm["options"]); optsRaw != nil {
			opts := []map[string]any{}
			for _, o := range optsRaw {
				var value, olabel string
				if om, ok := o.(map[string]any); ok {
					value = genuiOptionalText(om["value"], genuiMaxText)
					olabel = genuiOptionalText(om["label"], genuiMaxText)
				} else {
					value = genuiOptionalText(o, genuiMaxText)
				}
				if value == "" {
					continue
				}
				if olabel == "" {
					olabel = value
				}
				opts = append(opts, map[string]any{"value": value, "label": olabel})
			}
			if len(opts) > 0 {
				field["options"] = opts
			}
			if (typ == "select" || typ == "multiselect" || typ == "radio") && len(opts) == 0 {
				errs.fail(fmt.Sprintf("field %q (%s) needs options", id, typ))
			}
		} else if typ == "select" || typ == "multiselect" || typ == "radio" {
			errs.fail(fmt.Sprintf("field %q (%s) needs options", id, typ))
		}
		if n, ok := genuiNum(fm["min"]); ok {
			field["min"] = n
		}
		if n, ok := genuiNum(fm["max"]); ok {
			field["max"] = n
		}
		if n, ok := genuiNum(fm["step"]); ok && n > 0 {
			field["step"] = n
		}
		fields = append(fields, field)
	}
	if err := errs.check(); err != nil {
		return nil, fmt.Errorf("invalid form spec: %s", err)
	}
	out := map[string]any{"fields": fields, "submitted": m["submitted"] == true}
	if d := genuiOptionalText(m["description"], genuiMaxText); d != "" {
		out["description"] = d
	}
	sub := genuiOptionalText(m["submitLabel"], 40)
	if sub == "" {
		sub = "Submit"
	}
	out["submitLabel"] = sub
	values := map[string]any{}
	if vm, ok := m["values"].(map[string]any); ok {
		values = vm
	}
	out["values"] = values
	return out, nil
}

func genuiPatchForm(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	gone := genuiRemoved(patch, "fields")
	fields := genuiAsMapSlice(next["fields"])
	var kf []map[string]any
	for _, f := range fields {
		if id, _ := f["id"].(string); !gone[id] {
			kf = append(kf, f)
		}
	}
	kf = genuiUpsertByKey(kf, patch["fields"], "id")
	next["fields"] = kf
	if pv, ok := patch["values"].(map[string]any); ok {
		vals, _ := next["values"].(map[string]any)
		if vals == nil {
			vals = map[string]any{}
		}
		for k, v := range pv {
			if v == nil {
				delete(vals, k)
			} else {
				vals[k] = v
			}
		}
		next["values"] = vals
	}
	genuiScalars(next, patch, []string{"description", "submitLabel"})
	next["submitted"] = patch["submitted"] == true
	return genuiNormalizeForm(next)
}

func genuiSummaryForm(s *genuiSurface) string {
	fields := genuiAsMapSlice(s.Spec["fields"])
	submitted, _ := s.Spec["submitted"].(bool)
	state := "waiting for the user to submit"
	if submitted {
		state = "submitted"
	}
	lines := []string{fmt.Sprintf("Form \"%s\" (%s, v%d) is shown to the user (%s; %s).",
		s.Title, s.ID, s.Version, genuiPlural(len(fields), "field"), state)}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		req := ""
		if f["required"] == true {
			req = ", required"
		}
		parts = append(parts, fmt.Sprintf("%s \"%s\" (%s%s)", f["id"], f["label"], f["type"], req))
	}
	lines = append(lines, genuiListed("Fields", parts))
	lines = append(lines, fmt.Sprintf("When the user submits, the answers arrive as a \"%s\" message (op \"submit\"); wait for it.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

// ── checklist ───────────────────────────────────────────────────────────────

func genuiNormalizeChecklist(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.items must be an array")
	}
	itemsRaw := genuiAsList(m["items"])
	if itemsRaw == nil {
		return nil, fmt.Errorf("spec.items must be an array")
	}
	errs := &genuiErrors{}
	seen := map[string]bool{}
	read := func(item any) map[string]any {
		var label, given, note string
		var ref any
		switch it := item.(type) {
		case string:
			label = genuiOptionalText(it, genuiMaxText)
		case map[string]any:
			label = genuiOptionalText(it["label"], genuiMaxText)
			if label == "" {
				label = genuiOptionalText(it["text"], genuiMaxText)
			}
			given = genuiIDText(it["id"])
			note = genuiOptionalText(it["note"], genuiMaxText)
			ref = it["ref"]
		}
		text := label
		if text == "" {
			text = given
		}
		if text == "" {
			errs.fail("item has no label")
			return nil
		}
		id := given
		if id == "" {
			id = genuiSlugOf(text, "item", func(s string) bool { return seen[s] })
		}
		if seen[id] {
			errs.fail(fmt.Sprintf("duplicate item id %q", id))
			return nil
		}
		seen[id] = true
		status := "pending"
		if it, ok := item.(map[string]any); ok {
			named := genuiLower(it["status"])
			if genuiContains(genuiRunStatuses, named) {
				status = named
			} else if it["done"] == true {
				status = "done"
			}
		}
		out := map[string]any{"id": id, "label": text, "done": status == "done"}
		if status != "done" && status != "pending" {
			out["status"] = status
		}
		if note != "" {
			out["note"] = note
		}
		if r := genuiRef(ref, errs); r != nil {
			out["ref"] = r
		}
		return out
	}
	items := []map[string]any{}
	for _, top := range itemsRaw {
		it := read(top)
		if it == nil {
			continue
		}
		if tm, ok := top.(map[string]any); ok {
			subs := []map[string]any{}
			for _, sub := range genuiAsList(tm["items"]) {
				if s := read(sub); s != nil {
					subs = append(subs, s)
				}
			}
			if len(subs) > 0 {
				it["items"] = subs
			}
		}
		items = append(items, it)
	}
	if err := errs.check(); err != nil {
		return nil, fmt.Errorf("invalid checklist spec: %s", err)
	}
	out := map[string]any{"items": items}
	if run, ok := m["run"]; ok && run != nil {
		if run == true {
			out["run"] = "idle"
		} else if s := genuiLower(run); genuiContains(genuiRunModes, s) {
			out["run"] = s
		}
	}
	return out, nil
}

func genuiPatchChecklist(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	gone := genuiRemoved(patch, "items")
	items := genuiAsMapSlice(next["items"])
	var kept []map[string]any
	for _, top := range items {
		if id, _ := top["id"].(string); gone[id] {
			continue
		}
		if subs := genuiAsMapSlice(top["items"]); subs != nil {
			var ks []map[string]any
			for _, sub := range subs {
				if id, _ := sub["id"].(string); !gone[id] {
					ks = append(ks, sub)
				}
			}
			top["items"] = ks
		}
		kept = append(kept, top)
	}
	// Items upsert by id at either level; a new one goes to the end of the top
	// level, or of its `parent`'s sub-items; `parent` on an existing item moves
	// it. `done` and `status` replace each other.
	find := func(id string) ([]map[string]any, int) {
		for i, top := range kept {
			if top["id"] == id {
				return kept, i
			}
		}
		for _, top := range kept {
			subs := genuiAsMapSlice(top["items"])
			for i, sub := range subs {
				if sub["id"] == id {
					return subs, i
				}
			}
		}
		return nil, -1
	}
	for _, it := range genuiAsMapSlice(patch["items"]) {
		id := genuiIDText(it["id"])
		if id == "" {
			continue
		}
		list, at := find(id)
		parent, hasParent := it["parent"].(string)
		var target []map[string]any
		if hasParent {
			for i, top := range kept {
				if top["id"] == parent {
					target = genuiAsMapSlice(top["items"])
					if target == nil {
						target = []map[string]any{}
					}
					kept[i]["items"] = target
					break
				}
			}
		}
		if at >= 0 && hasParent && target != nil && &list[0] != &target[0] {
			// move: remove from the old list, append to the parent's sub-items
			moved := list[at]
			list = append(list[:at], list[at+1:]...)
			target = append(target, moved)
			list, at = target, len(target)-1
		}
		if at < 0 {
			found := map[string]any{"id": id}
			for k, v := range it {
				if k != "id" && k != "parent" {
					found[k] = v
				}
			}
			if hasParent && target != nil {
				target = append(target, found)
				kept = genuiReplaceSubitems(kept, parent, target)
			} else {
				kept = append(kept, found)
			}
			continue
		}
		item := list[at]
		if _, hasDone := it["done"]; hasDone {
			if _, hasStatus := it["status"]; !hasStatus {
				delete(item, "status")
			}
		}
		if _, hasStatus := it["status"]; hasStatus {
			if _, hasDone := it["done"]; !hasDone {
				delete(item, "done")
			}
		}
		for k, v := range it {
			if k == "id" || k == "parent" {
				continue
			}
			if v == nil {
				delete(item, k)
			} else {
				item[k] = v
			}
		}
	}
	next["items"] = kept
	genuiScalars(next, patch, []string{"run", "live"})
	return genuiNormalizeChecklist(next)
}

func genuiReplaceSubitems(items []map[string]any, parentID string, subs []map[string]any) []map[string]any {
	for i, top := range items {
		if top["id"] == parentID {
			items[i]["items"] = subs
			break
		}
	}
	return items
}

func genuiSummaryChecklist(s *genuiSurface) string {
	items := genuiAsMapSlice(s.Spec["items"])
	all := []map[string]any{}
	for _, top := range items {
		all = append(all, top)
		all = append(all, genuiAsMapSlice(top["items"])...)
	}
	done := 0
	for _, it := range all {
		if it["done"] == true {
			done++
		}
	}
	lines := []string{fmt.Sprintf("Checklist \"%s\" (%s, v%d) is shown to the user (%d of %d done).", s.Title, s.ID, s.Version, done, len(all))}
	for _, top := range items {
		lines = append(lines, genuiChecklistLine(top, ""))
		for _, sub := range genuiAsMapSlice(top["items"]) {
			lines = append(lines, genuiChecklistLine(sub, "  "))
		}
	}
	lines = append(lines, fmt.Sprintf("The user can check, add, edit, remove and reorder items; their edits arrive as \"%s\" messages.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

func genuiChecklistLine(it map[string]any, indent string) string {
	status := "pending"
	if st, ok := it["status"].(string); ok && st != "" {
		status = st
	} else if it["done"] == true {
		status = "done"
	}
	marks := map[string]string{"pending": " ", "done": "x", "running": "~", "failed": "!", "skipped": "-"}
	mark := marks[status]
	if mark == "" {
		mark = " "
	}
	word := ""
	if status != "done" && status != "pending" {
		word = " (" + status + ")"
	}
	note := ""
	if n := genuiOptionalText(it["note"], genuiMaxText); n != "" {
		note = " — " + genuiCut(n, 80)
	}
	return fmt.Sprintf("%s- [%s] %s %s%s%s", indent, mark, it["id"], genuiQuoted(fmt.Sprint(it["label"]), 80), word, note)
}

// ── kanban ──────────────────────────────────────────────────────────────────

func genuiNormalizeKanban(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.columns must be an array")
	}
	colsRaw := genuiAsList(m["columns"])
	if colsRaw == nil {
		return nil, fmt.Errorf("spec.columns must be an array")
	}
	errs := &genuiErrors{}
	if len(colsRaw) == 0 {
		errs.fail("a board needs at least one column")
	}
	columns := []map[string]any{}
	colSeen := map[string]bool{}
	for i, c := range colsRaw {
		var id, label string
		switch cm := c.(type) {
		case string:
			label = genuiOptionalText(cm, genuiMaxLabel)
			id = genuiSlugOf(cm, "column", func(s string) bool { return colSeen[s] })
		case map[string]any:
			id = genuiIDText(cm["id"])
			label = genuiOptionalText(cm["label"], genuiMaxLabel)
		}
		if id == "" {
			errs.fail(fmt.Sprintf("column #%d has no id", i+1))
			continue
		}
		if colSeen[id] {
			errs.fail(fmt.Sprintf("duplicate column id %q", id))
			continue
		}
		colSeen[id] = true
		if label == "" {
			label = id
		}
		col := map[string]any{"id": id, "label": label}
		if cm, ok := c.(map[string]any); ok {
			if cm["starts"] == true {
				col["starts"] = true
			}
			if n, ok := genuiNum(cm["limit"]); ok && n > 0 {
				col["limit"] = int(n)
			}
		}
		columns = append(columns, col)
	}
	cards := []map[string]any{}
	cardSeen := map[string]bool{}
	for i, c := range genuiAsList(m["cards"]) {
		cm, ok := c.(map[string]any)
		if !ok {
			errs.fail(fmt.Sprintf("card #%d has no title", i+1))
			continue
		}
		given := genuiIDText(cm["id"])
		title := genuiOptionalText(cm["title"], genuiMaxLabel)
		if title == "" {
			title = given
		}
		if title == "" {
			errs.fail(fmt.Sprintf("card #%d has no title", i+1))
			continue
		}
		id := given
		if id == "" {
			id = genuiSlugOf(title, "card", func(s string) bool { return cardSeen[s] })
		}
		if cardSeen[id] {
			errs.fail(fmt.Sprintf("duplicate card id %q", id))
			continue
		}
		cardSeen[id] = true
		col := genuiIDText(cm["column"])
		if col == "" && len(columns) > 0 {
			col = fmt.Sprint(columns[0]["id"])
		}
		if col == "" {
			continue
		}
		if !colSeen[col] {
			errs.fail(fmt.Sprintf("card %q is in column %q, which is not in columns", id, col))
			continue
		}
		card := map[string]any{"id": id, "title": title, "column": col}
		if d := genuiOptionalText(cm["description"], genuiMaxText); d != "" {
			card["description"] = d
		}
		if tags := genuiAsList(cm["tags"]); tags != nil {
			var tt []any
			for _, t := range tags {
				if s, ok := t.(string); ok && strings.TrimSpace(s) != "" {
					tt = append(tt, genuiCut(strings.TrimSpace(s), genuiMaxLabel))
				}
			}
			if len(tt) > 0 {
				card["tags"] = tt
			}
		}
		if a := genuiOptionalText(cm["assignee"], genuiMaxLabel); a != "" {
			card["assignee"] = a
		}
		if r := genuiRef(cm["ref"], errs); r != nil {
			card["ref"] = r
		}
		if ag, ok := cm["agent"]; ok && ag != nil {
			if am, ok := ag.(map[string]any); ok {
				agent := map[string]any{}
				if n := genuiOptionalText(am["name"], genuiMaxLabel); n != "" {
					agent["name"] = n
				}
				if t := genuiOptionalText(am["task"], genuiMaxText); t != "" {
					agent["task"] = t
				}
				if len(agent) > 0 {
					card["agent"] = agent
				}
			}
		}
		if aid := genuiIDText(cm["agentId"]); aid != "" {
			card["agentId"] = aid
		}
		cards = append(cards, card)
	}
	if err := errs.check(); err != nil {
		return nil, fmt.Errorf("invalid board spec: %s", err)
	}
	order := map[string]int{}
	for i, c := range columns {
		order[fmt.Sprint(c["id"])] = i
	}
	sort.SliceStable(cards, func(i, j int) bool {
		return order[fmt.Sprint(cards[i]["column"])] < order[fmt.Sprint(cards[j]["column"])]
	})
	return map[string]any{"columns": columns, "cards": cards}, nil
}

func genuiPatchKanban(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	goneCols := genuiRemoved(patch, "columns")
	goneCards := genuiRemoved(patch, "cards")
	cols := genuiAsMapSlice(next["columns"])
	var kc []map[string]any
	for _, c := range cols {
		if id, _ := c["id"].(string); !goneCols[id] {
			kc = append(kc, c)
		}
	}
	cards := genuiAsMapSlice(next["cards"])
	var kcards []map[string]any
	for _, c := range cards {
		id, _ := c["id"].(string)
		col, _ := c["column"].(string)
		if !goneCards[id] && !goneCols[col] {
			kcards = append(kcards, c)
		}
	}
	kc = genuiUpsertByKey(kc, patch["columns"], "id")
	kcards = genuiUpsertByKey(kcards, patch["cards"], "id")
	next["columns"] = kc
	next["cards"] = kcards
	return genuiNormalizeKanban(next)
}

func genuiSummaryKanban(s *genuiSurface) string {
	cols := genuiAsMapSlice(s.Spec["columns"])
	cards := genuiAsMapSlice(s.Spec["cards"])
	lines := []string{fmt.Sprintf("Board \"%s\" (%s, v%d) is shown to the user (%s in %s).",
		s.Title, s.ID, s.Version, genuiPlural(len(cards), "card"), genuiPlural(len(cols), "column"))}
	for _, c := range cols {
		cid := fmt.Sprint(c["id"])
		var inCol []map[string]any
		for _, card := range cards {
			if fmt.Sprint(card["column"]) == cid {
				inCol = append(inCol, card)
			}
		}
		items := make([]string, 0, len(inCol))
		for _, card := range inCol {
			items = append(items, fmt.Sprintf("%s %s", card["id"], genuiQuoted(fmt.Sprint(card["title"]), 60)))
		}
		lines = append(lines, fmt.Sprintf("%s (%s, %d): %s", c["label"], cid, len(inCol), strings.Join(items, ", ")))
	}
	lines = append(lines, fmt.Sprintf("The user can drag cards between and within columns; their edits arrive as \"%s\" messages.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

// ── chart ───────────────────────────────────────────────────────────────────

func genuiNormalizeChart(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec must be an object with a series array")
	}
	typ := "bar"
	if m["type"] != nil {
		typ = genuiLower(m["type"])
	}
	if !genuiContains(genuiChartTypes, typ) {
		return nil, fmt.Errorf("unknown chart type %v", m["type"])
	}
	seriesRaw := genuiAsList(m["series"])
	if seriesRaw == nil {
		return nil, fmt.Errorf("spec.series must be an array")
	}
	errs := &genuiErrors{}
	if len(seriesRaw) == 0 {
		errs.fail("a chart needs at least one series")
	}
	labels := []any{}
	for _, l := range genuiAsList(m["labels"]) {
		switch x := l.(type) {
		case string:
			labels = append(labels, genuiCut(strings.TrimSpace(x), genuiMaxLabel))
		case float64:
			labels = append(labels, genuiCellText(x))
		default:
			labels = append(labels, "")
		}
	}
	series := []map[string]any{}
	for i, s := range seriesRaw {
		sm, _ := s.(map[string]any)
		name := ""
		if sm != nil {
			name = genuiOptionalText(sm["name"], genuiMaxLabel)
			if name == "" {
				name = genuiIDText(sm["id"])
			}
		}
		if name == "" {
			name = "Series " + strconv.Itoa(i+1)
		}
		entry := map[string]any{"name": name}
		if typ == "scatter" {
			pts := []any{}
			for _, p := range genuiAsList(sm["points"]) {
				if arr, ok := p.([]any); ok && len(arr) == 2 {
					x, okx := genuiNum(arr[0])
					y, oky := genuiNum(arr[1])
					if okx && oky {
						pts = append(pts, []any{x, y})
					}
				}
			}
			entry["points"] = pts
		} else {
			vals := []any{}
			for _, v := range genuiAsList(sm["values"]) {
				if n, ok := genuiNum(v); ok {
					vals = append(vals, n)
				}
			}
			entry["values"] = vals
		}
		series = append(series, entry)
	}
	if err := errs.check(); err != nil {
		return nil, fmt.Errorf("invalid chart spec: %s", err)
	}
	out := map[string]any{"type": typ, "series": series}
	if typ != "scatter" {
		out["labels"] = labels
	}
	if x := genuiOptionalText(m["xTitle"], genuiMaxLabel); x != "" {
		out["xTitle"] = x
	}
	if y := genuiOptionalText(m["yTitle"], genuiMaxLabel); y != "" {
		out["yTitle"] = y
	}
	if u := genuiOptionalText(m["unit"], 16); u != "" {
		out["unit"] = u
	}
	return out, nil
}

func genuiPatchChart(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	gone := genuiRemoved(patch, "series")
	series := genuiAsMapSlice(next["series"])
	var kept []map[string]any
	for _, s := range series {
		if n, _ := s["name"].(string); !gone[n] {
			kept = append(kept, s)
		}
	}
	next["series"] = genuiUpsertByKey(kept, patch["series"], "name")
	genuiScalars(next, patch, []string{"type", "labels", "xTitle", "yTitle", "unit", "stacked", "live"})
	return genuiNormalizeChart(next)
}

func genuiSummaryChart(s *genuiSurface) string {
	typ, _ := s.Spec["type"].(string)
	series := genuiAsMapSlice(s.Spec["series"])
	labels := genuiAsList(s.Spec["labels"])
	count := ""
	if labels != nil {
		count = " over " + genuiPlural(len(labels), "label")
	}
	unit := ""
	if u, ok := s.Spec["unit"].(string); ok && u != "" {
		unit = " in " + u
	}
	lines := []string{fmt.Sprintf("Chart \"%s\" (%s, v%d) is shown to the user: %s chart, %d series%s%s.",
		s.Title, s.ID, s.Version, typ, len(series), count, unit)}
	lines = append(lines, "It is read-only; the user can hover values and ask about one in their next message.")
	return strings.Join(lines, "\n")
}

// ── html ────────────────────────────────────────────────────────────────────

func genuiNormalizeHTML(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec must be an object: { html, height?, csp?, data? }")
	}
	html, _ := m["html"].(string)
	if strings.TrimSpace(html) == "" {
		return nil, fmt.Errorf("invalid html spec: spec.html must be a non-empty string with the page")
	}
	if len(html) > genuiMaxHtml {
		return nil, fmt.Errorf("invalid html spec: spec.html is larger than %d KiB", genuiMaxHtml/1024)
	}
	out := map[string]any{"html": html}
	if n, ok := genuiNum(m["height"]); ok {
		h := int(n + 0.5)
		if h < 120 {
			h = 120
		}
		if h > 2000 {
			h = 2000
		}
		out["height"] = h
	}
	if csp, ok := m["csp"].(map[string]any); ok && len(csp) > 0 {
		out["csp"] = csp
	}
	if data, ok := m["data"].(map[string]any); ok {
		out["data"] = data
	}
	return out, nil
}

func genuiPatchHTML(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	for _, k := range []string{"html", "height", "csp"} {
		if v, ok := patch[k]; ok {
			if v == nil {
				delete(next, k)
			} else {
				next[k] = v
			}
		}
	}
	if v, ok := patch["data"]; ok {
		if v == nil {
			delete(next, "data")
		} else if dm, ok := v.(map[string]any); ok {
			data, _ := next["data"].(map[string]any)
			if data == nil {
				data = map[string]any{}
			}
			for k, x := range dm {
				if x == nil {
					delete(data, k)
				} else {
					data[k] = x
				}
			}
			next["data"] = data
		}
	}
	return genuiNormalizeHTML(next)
}

func genuiSummaryHTML(s *genuiSurface) string {
	html, _ := s.Spec["html"].(string)
	size := (len(html) + 1023) / 1024
	lines := []string{fmt.Sprintf("HTML UI \"%s\" (%s, v%d) is shown to the user as an isolated MCP App page (%d KiB).",
		s.Title, s.ID, s.Version, size)}
	lines = append(lines, fmt.Sprintf("The user opens it from the conversation. Messages it sends arrive as \"%s\" messages.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

// ── review ──────────────────────────────────────────────────────────────────

func genuiNormalizeReview(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec must be an object with a files array")
	}
	filesRaw := genuiAsList(m["files"])
	files := []map[string]any{}
	for _, f := range filesRaw {
		fm, ok := f.(map[string]any)
		if !ok {
			continue
		}
		path := genuiOptionalText(fm["path"], 300)
		if path == "" {
			continue
		}
		status := "modified"
		switch genuiLower(fm["status"]) {
		case "added", "add", "new", "created":
			status = "added"
		case "deleted", "delete", "removed":
			status = "deleted"
		case "renamed", "rename", "moved":
			status = "renamed"
		}
		hunks := []map[string]any{}
		for i, h := range genuiAsList(fm["hunks"]) {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			id := genuiIDText(hm["id"])
			if id == "" {
				id = "h" + strconv.Itoa(i+1)
			}
			oldStart, _ := genuiNum(hm["oldStart"])
			newStart, _ := genuiNum(hm["newStart"])
			hunks = append(hunks, map[string]any{
				"id": id, "oldStart": int(oldStart), "newStart": int(newStart),
				"lines": genuiAsList(hm["lines"]),
			})
		}
		files = append(files, map[string]any{"path": path, "status": status, "hunks": hunks})
	}
	out := map[string]any{"files": files}
	if sum := genuiOptionalText(m["summary"], genuiMaxText); sum != "" {
		out["summary"] = sum
	}
	return out, nil
}

func genuiPatchReview(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	genuiScalars(next, patch, []string{"summary"})
	return next, nil
}

func genuiSummaryReview(s *genuiSurface) string {
	files := genuiAsMapSlice(s.Spec["files"])
	lines := []string{fmt.Sprintf("Review \"%s\" (%s, v%d) is shown to the user (%s).", s.Title, s.ID, s.Version, genuiPlural(len(files), "file"))}
	parts := make([]string, 0, len(files))
	for _, f := range files {
		parts = append(parts, fmt.Sprintf("%s (%s, %d hunks)", f["path"], f["status"], len(genuiAsMapSlice(f["hunks"]))))
	}
	lines = append(lines, genuiListed("Files", parts))
	return strings.Join(lines, "\n")
}

// ── sequence ────────────────────────────────────────────────────────────────

func genuiNormalizeSequence(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.messages must be an array")
	}
	msgsRaw := genuiAsList(m["messages"])
	if msgsRaw == nil {
		return nil, fmt.Errorf("spec.messages must be an array")
	}
	participants := []map[string]any{}
	pseen := map[string]bool{}
	for i, p := range genuiAsList(m["participants"]) {
		var id, label string
		if s, ok := p.(string); ok {
			id = genuiIDText(s)
			label = genuiOptionalText(s, genuiMaxLabel)
		} else if pm, ok := p.(map[string]any); ok {
			id = genuiIDText(pm["id"])
			label = genuiOptionalText(pm["label"], genuiMaxLabel)
		}
		if id == "" {
			return nil, fmt.Errorf("invalid sequence spec: participant #%d has no id", i+1)
		}
		if pseen[id] {
			return nil, fmt.Errorf("invalid sequence spec: duplicate participant id %q", id)
		}
		pseen[id] = true
		if label == "" {
			label = id
		}
		participants = append(participants, map[string]any{"id": id, "label": label, "kind": "service"})
	}
	messages := []map[string]any{}
	for i, msg := range msgsRaw {
		mm, ok := msg.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid sequence spec: message #%d needs from and to", i+1)
		}
		from := genuiIDText(mm["from"])
		to := genuiIDText(mm["to"])
		if from == "" || to == "" {
			return nil, fmt.Errorf("invalid sequence spec: message #%d needs from and to", i+1)
		}
		id := genuiIDText(mm["id"])
		if id == "" {
			id = "m" + strconv.Itoa(i+1)
		}
		kind := genuiLower(mm["kind"])
		if !genuiContains(genuiMessageKinds, kind) {
			kind = "sync"
		}
		if from == to {
			kind = "self"
		}
		messages = append(messages, map[string]any{"id": id, "from": from, "to": to, "kind": kind})
	}
	return map[string]any{"participants": participants, "messages": messages, "fragments": []map[string]any{}}, nil
}

func genuiPatchSequence(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	genuiScalars(next, patch, []string{"participants", "messages", "fragments", "activations"})
	return genuiNormalizeSequence(next)
}

func genuiSummarySequence(s *genuiSurface) string {
	parts := genuiAsMapSlice(s.Spec["participants"])
	msgs := genuiAsMapSlice(s.Spec["messages"])
	lines := []string{fmt.Sprintf("Sequence diagram \"%s\" (%s, v%d) is shown to the user (%s, %s).",
		s.Title, s.ID, s.Version, genuiPlural(len(parts), "participant"), genuiPlural(len(msgs), "message"))}
	lines = append(lines, fmt.Sprintf("The user can reorder participants and messages; their edits arrive as \"%s\" messages.", genuiEventMessage))
	return strings.Join(lines, "\n")
}

// ── erd ─────────────────────────────────────────────────────────────────────

func genuiNormalizeERD(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.tables must be an array")
	}
	tablesRaw := genuiAsList(m["tables"])
	if tablesRaw == nil {
		return nil, fmt.Errorf("spec.tables must be an array")
	}
	tables := []map[string]any{}
	for _, t := range tablesRaw {
		tm, ok := t.(map[string]any)
		if !ok {
			continue
		}
		id := genuiIDText(tm["id"])
		if id == "" {
			continue
		}
		cols := []map[string]any{}
		for _, c := range genuiAsList(tm["columns"]) {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			name := genuiOptionalText(cm["name"], genuiMaxLabel)
			if name == "" {
				continue
			}
			col := map[string]any{"name": name}
			if ty := genuiOptionalText(cm["type"], genuiMaxLabel); ty != "" {
				col["type"] = ty
			}
			if cm["pk"] == true {
				col["pk"] = true
			}
			if cm["unique"] == true {
				col["unique"] = true
			}
			if cm["nullable"] == true {
				col["nullable"] = true
			}
			cols = append(cols, col)
		}
		tables = append(tables, map[string]any{"id": id, "columns": cols})
	}
	return map[string]any{"tables": tables, "relations": []map[string]any{}}, nil
}

func genuiPatchERD(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	genuiScalars(next, patch, []string{"tables", "relations"})
	return genuiNormalizeERD(next)
}

func genuiSummaryERD(s *genuiSurface) string {
	tables := genuiAsMapSlice(s.Spec["tables"])
	lines := []string{fmt.Sprintf("Data model \"%s\" (%s, v%d) is shown to the user (%s).", s.Title, s.ID, s.Version, genuiPlural(len(tables), "table"))}
	for _, t := range tables {
		cols := genuiAsMapSlice(t["columns"])
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			names = append(names, fmt.Sprint(c["name"]))
		}
		lines = append(lines, fmt.Sprintf("%s: %s", t["id"], strings.Join(names, ", ")))
	}
	return strings.Join(lines, "\n")
}

// ── state ───────────────────────────────────────────────────────────────────

func genuiNormalizeState(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.states must be an array")
	}
	statesRaw := genuiAsList(m["states"])
	if statesRaw == nil {
		return nil, fmt.Errorf("spec.states must be an array")
	}
	states := []map[string]any{}
	seen := map[string]bool{}
	for _, st := range statesRaw {
		var id, label, kind string
		switch sm := st.(type) {
		case string:
			id = genuiIDText(sm)
			label = genuiOptionalText(sm, genuiMaxLabel)
		case map[string]any:
			id = genuiIDText(sm["id"])
			label = genuiOptionalText(sm["label"], genuiMaxLabel)
			kind = genuiLower(sm["kind"])
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if label == "" {
			label = id
		}
		if !genuiContains(genuiStateKinds, kind) {
			kind = "normal"
		}
		states = append(states, map[string]any{"id": id, "label": label, "kind": kind})
	}
	transitions := []map[string]any{}
	for _, tr := range genuiAsList(m["transitions"]) {
		tm, ok := tr.(map[string]any)
		if !ok {
			continue
		}
		from := genuiIDText(tm["from"])
		to := genuiIDText(tm["to"])
		if from == "" || to == "" {
			continue
		}
		transitions = append(transitions, map[string]any{"from": from, "to": to})
	}
	out := map[string]any{"states": states, "transitions": transitions, "groups": []map[string]any{}}
	if cur := genuiIDText(m["current"]); cur != "" {
		out["current"] = cur
	}
	if dir := genuiLower(m["direction"]); dir == "tb" {
		out["direction"] = "TB"
	} else {
		out["direction"] = "LR"
	}
	return out, nil
}

func genuiPatchState(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	genuiScalars(next, patch, []string{"states", "transitions", "groups", "current", "direction"})
	return genuiNormalizeState(next)
}

func genuiSummaryState(s *genuiSurface) string {
	states := genuiAsMapSlice(s.Spec["states"])
	trans := genuiAsMapSlice(s.Spec["transitions"])
	lines := []string{fmt.Sprintf("State machine \"%s\" (%s, v%d) is shown to the user (%s, %s).",
		s.Title, s.ID, s.Version, genuiPlural(len(states), "state"), genuiPlural(len(trans), "transition"))}
	return strings.Join(lines, "\n")
}

// ── timeline ────────────────────────────────────────────────────────────────

func genuiNormalizeTimeline(raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("spec.tasks must be an array")
	}
	tasksRaw := genuiAsList(m["tasks"])
	if tasksRaw == nil {
		return nil, fmt.Errorf("spec.tasks must be an array")
	}
	tasks := []map[string]any{}
	for _, t := range tasksRaw {
		tm, ok := t.(map[string]any)
		if !ok {
			continue
		}
		label := genuiOptionalText(tm["label"], genuiMaxLabel)
		if label == "" {
			label = genuiIDText(tm["id"])
		}
		if label == "" {
			continue
		}
		id := genuiIDText(tm["id"])
		if id == "" {
			id = genuiSlugOf(label, "task", func(string) bool { return false })
		}
		start, _ := tm["start"].(string)
		if start == "" {
			continue
		}
		task := map[string]any{"id": id, "label": label, "start": start}
		if e, ok := tm["end"].(string); ok && e != "" {
			task["end"] = e
		}
		if n, ok := genuiNum(tm["duration"]); ok && n > 0 {
			task["duration"] = int(n)
		}
		if tm["milestone"] == true {
			task["milestone"] = true
		}
		tasks = append(tasks, task)
	}
	return map[string]any{"tasks": tasks}, nil
}

func genuiPatchTimeline(spec, patch map[string]any) (map[string]any, error) {
	next := genuiCloneMap(spec)
	genuiScalars(next, patch, []string{"tasks"})
	return genuiNormalizeTimeline(next)
}

func genuiSummaryTimeline(s *genuiSurface) string {
	tasks := genuiAsMapSlice(s.Spec["tasks"])
	lines := []string{fmt.Sprintf("Timeline \"%s\" (%s, v%d) is shown to the user (%s).", s.Title, s.ID, s.Version, genuiPlural(len(tasks), "task"))}
	return strings.Join(lines, "\n")
}
