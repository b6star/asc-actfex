package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
)

// PG: an existing database moves to the CTF worker prompt only when its worker
// prompt is the untouched old default, and stored tool texts stop naming the
// planner without losing operator edits.
func TestWorkerCTFPromptUpgrade(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	t.Cleanup(func() { agent.ToolResolve = nil })
	pg := m.pg
	const flag = "worker_prompt_ctf_v1"
	ctf := agent.BuiltinPromptSeeds()["worker"]

	a, err := pg.GetAgentByKey("worker")
	if err != nil || a == nil {
		t.Fatal("missing worker agent", err)
	}
	before, err := pg.CurrentPrompt(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.SavePrompt(a.ID, before, "test restore", "test"); pg.SetSetting(flag, "true") })
	run := func(stored, flagValue, want string) {
		t.Helper()
		if _, err := pg.SavePrompt(a.ID, stored, "test", "test"); err != nil {
			t.Fatal(err)
		}
		if err := pg.SetSetting(flag, flagValue); err != nil {
			t.Fatal(err)
		}
		s.reseedWorkerCTFPrompt()
		if got, err := pg.CurrentPrompt(a.ID); err != nil || got != want {
			t.Fatalf("unexpected worker prompt (err=%v): %.80q", err, got)
		}
	}
	run(agent.WorkerPentestPrompt, "", ctf)
	run("operator prompt", "", "operator prompt")
	run(agent.WorkerPentestPrompt, "true", agent.WorkerPentestPrompt) // restored by hand later

	// Put the old wording back into every affected row, plus one operator edit.
	type text struct {
		desc   string
		schema any
	}
	code := map[string]text{}
	for _, sd := range agent.BuiltinToolSeeds() {
		code[sd.Key] = text{sd.Desc, sd.Schema}
	}
	for _, tl := range s.orchestrationTools() {
		code[tl.Name()] = text{tl.Description(), tl.InputSchema()}
	}
	for _, w := range plannerToolWording {
		if _, done := code[w.key]; !done {
			continue // several phrases share one tool: reset its row once
		}
		row, err := pg.GetTool(w.key)
		if err != nil || row == nil {
			t.Fatal("missing tool", w.key, err)
		}
		bindings, _ := json.Marshal(row.Agents)
		t.Cleanup(func() { pg.UpdateTool(row.Key, row.Description, row.Schema, bindings, row.Enabled) })
		schema, _ := json.Marshal(code[w.key].schema)
		if err := pg.RefreshToolDefaults(w.key, code[w.key].desc, schema); err != nil {
			t.Fatal(err)
		}
		delete(code, w.key)
	}
	for _, w := range plannerToolWording {
		old, err := pg.GetTool(w.key)
		if err != nil || old == nil {
			t.Fatal("missing tool", w.key, err)
		}
		if !strings.Contains(old.Description+string(old.Schema), w.new) {
			t.Errorf("%s: code text lacks %q", w.key, w.new)
		}
		if _, err := pg.Exec(`UPDATE tools SET description=replace(description,$2,$3)||' operator note', schema=replace(schema::text,$2,$3)::jsonb WHERE key=$1`, w.key, w.new, w.old); err != nil {
			t.Fatal(err)
		}
	}
	s.seedMainAgentToolWording()
	for _, w := range plannerToolWording {
		got, err := pg.GetTool(w.key)
		if err != nil {
			t.Fatal(err)
		}
		if text := got.Description + string(got.Schema); strings.Contains(strings.ToLower(text), "planner") || !strings.Contains(text, w.new) || !strings.Contains(got.Description, "operator note") {
			t.Errorf("%s wording not upgraded cleanly: %s", w.key, text)
		}
	}
}
