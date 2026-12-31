package agent

import (
	"strings"
	"testing"
)

// The active worker prompt is the CTF one: it names the current roles and tools,
// and keeps the rules the main agent relies on to judge a goal.
func TestWorkerCTFPrompt(t *testing.T) {
	tmpl := BuiltinPromptSeeds()["worker"]
	for _, marker := range []string{
		"CTF",
		"main agent",
		"record_challenge",
		"list_challenge_records",
		"flag_candidate",
		"Never submit a flag",
		"target_response, which cannot prove a goal by itself",
		"timeout can outlive",
		"one line, copy-pastable",
		"never batch",
		"not registering a duplicate",
	} {
		if !strings.Contains(tmpl, marker) {
			t.Errorf("worker CTF prompt missing %q", marker)
		}
	}
	overview := renderWorkerGraphOverview(map[string]any{"task": "x"}, newDataEnvelope())
	for name, text := range map[string]string{"prompt": workerSystem("", "", "/data", "/run"), "overview": overview} {
		if text == "" || strings.Contains(strings.ToLower(text), "planner") {
			t.Errorf("worker %s is empty or still names the removed planner", name)
		}
	}
	if tmpl == WorkerPentestPrompt || !strings.Contains(WorkerPentestPrompt, "authorized penetration testing system") {
		t.Error("the former pentest prompt must stay archived separately")
	}
}
