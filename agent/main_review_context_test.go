package agent

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestMainReviewContextOmitsFullGraphAndOldWorkerOutput(t *testing.T) {
	open, done := "open", "done"
	snap := &db.GraphSnapshot{Revision: "rev-1", Nodes: []db.GraphNode{
		{ID: "exploration:1", Kind: "goal", State: &open, Summary: "find flag"},
		{ID: "exploration:2", Kind: "intent", State: &open, Summary: "inspect archive"},
		{ID: "exploration:3", Kind: "intent", State: &done, Summary: "old completed direction"},
	}}
	input := renderMainReviewContext(snap, []db.WorkerStatus{{WorkerID: "work#1", State: "done", CurrentTool: "old output"}},
		[]db.WorkerReport{{ID: 9, IntentID: 2, Observations: strings.Repeat("x", 2000)}}, nil, newDataEnvelope())
	for _, text := range []string{"rev-1", "find flag", "inspect archive", "worker_reports"} {
		if !strings.Contains(input, text) {
			t.Fatalf("missing %q", text)
		}
	}
	for _, text := range []string{"old completed direction", "old output", strings.Repeat("x", 600)} {
		if strings.Contains(input, text) {
			t.Fatalf("unneeded context transferred: %q", text[:min(len(text), 30)])
		}
	}
}
