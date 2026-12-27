package agent

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"sync"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

type plannerCaptureProvider struct {
	mu   sync.Mutex
	text []string
	fail error
}

func (p *plannerCaptureProvider) Stream(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	p.mu.Lock()
	var b strings.Builder
	for _, s := range req.System {
		b.WriteString(s)
		b.WriteByte('\n')
	}
	for _, m := range req.Messages {
		b.WriteString(m.Text())
		b.WriteByte('\n')
	}
	p.text = append(p.text, b.String())
	fail := p.fail
	p.mu.Unlock()
	return func(yield func(llm.StreamEvent, error) bool) {
		if fail != nil {
			yield(llm.StreamEvent{}, fail)
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "Plan complete."}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil)
	}
}

func (p *plannerCaptureProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	acc := llm.NewAccumulator()
	for ev, err := range p.Stream(ctx, req) {
		if err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
		acc.Add(ev)
	}
	return acc.Message(), acc.StopReason, acc.Usage, nil
}

func (p *plannerCaptureProvider) last() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.text) == 0 {
		return ""
	}
	return p.text[len(p.text)-1]
}

func TestPlannerReceivesFullGraphReportsAndPersistsPlan(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	ctx := context.Background()
	task, err := d.CreateTaskWithOptions("full graph task", "find the flag", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	assets := d.Assets()
	assetID, err := assets.UpsertRootDomain(db.UpsertRootDomainReq{Domain: "planner.example.test", TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = assets.DeleteByIDs([]int64{assetID}) })
	es := d.Exploration(task.ExplorationID)
	goalID, err := es.AddGoal(map[string]any{"text": "get flag"}, "human")
	if err != nil {
		t.Fatal(err)
	}
	intentID, err := es.AddIntent(map[string]any{"summary": "probe planner endpoint"}, 5, []int64{assetID}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	factID, err := es.AddNode("fact", map[string]any{
		"summary": "login page observed",
		"detail":  "LONG_DETAIL_MARKER_" + strings.Repeat("X", 20000),
	}, 1, "confirmed", "work#1", []int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := es.AppendWorkerReport(ctx, task.ID, db.WorkerReport{
		IntentID: intentID, Worker: "work#1", Question: "unique report question one",
		Observations: "unique observation one", Interpretation: "keep going",
		Unconfirmed: "admin path unknown", EvidenceIDs: []int64{factID},
	}); err != nil {
		t.Fatal(err)
	}
	snapBefore, err := es.TaskGraphSnapshot(ctx, task.ID, db.GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	prov := &plannerCaptureProvider{}
	planner := NewPlanner(prov, "test-model", t.TempDir(), nil, 0, 3)
	if _, _, err := planner.Plan(ctx, task.ID, assets, es, task.Goal, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	input := prov.last()
	for _, marker := range []string{
		"field=graph]]", "field=worker_statuses]]", "field=worker_reports]]",
		"asset:" + i64String(assetID), "exploration:" + i64String(goalID),
		"exploration:" + i64String(intentID), "exploration:" + i64String(factID),
		"unique report question one", "unique observation one",
		snapBefore.Revision,
	} {
		if !strings.Contains(input, marker) {
			t.Errorf("planner request missing %q", marker)
		}
	}
	if strings.Contains(input, "LONG_DETAIL_MARKER_") {
		t.Fatal("raw fact detail leaked into planner input")
	}
	pending, _ := es.UnreviewedReports(ctx, task.ID)
	if len(pending) != 0 {
		t.Fatalf("report not acknowledged after successful plan: %d", len(pending))
	}
	plan, err := es.CurrentPlannerPlan(ctx, task.ID)
	if err != nil || plan == nil || plan.Decision != "Plan complete." || plan.GraphRevision != snapBefore.Revision || plan.InputTokensEst <= 0 || len(plan.LinkedReportIDs) != 1 || len(plan.Unresolved) != 1 {
		t.Fatalf("persisted plan=%+v err=%v", plan, err)
	}
	// Second round: full graph is still included and the already-processed report
	// is not repeated; a new report is included.
	if _, _, err := es.AppendWorkerReport(ctx, task.ID, db.WorkerReport{
		IntentID: intentID, Worker: "work#1", Question: "unique report question two",
		Observations: "unique observation two", Interpretation: "done",
	}); err != nil {
		t.Fatal(err)
	}
	prov.fail = errors.New("context length exceeded")
	if _, _, err := planner.Plan(ctx, task.ID, assets, es, task.Goal, nil, nil, nil); err == nil {
		t.Fatal("expected planner error")
	}
	second := prov.last()
	if strings.Contains(second, "unique report question one") {
		t.Fatal("already processed report repeated in next planner input")
	}
	if !strings.Contains(second, "unique report question two") || !strings.Contains(second, "field=graph]]") {
		t.Fatal("new report or full graph missing from retry input")
	}
	pending, _ = es.UnreviewedReports(ctx, task.ID)
	if len(pending) != 1 {
		t.Fatalf("failed call must preserve unreviewed report, got %d", len(pending))
	}
	current, _ := es.CurrentPlannerPlan(ctx, task.ID)
	if current == nil || current.ID != plan.ID {
		t.Fatalf("failed call replaced current plan: %+v", current)
	}
	latest, err := d.LatestPlannerRound(ctx, task.ID)
	if err != nil || latest == nil || latest.Status != "failed" || !strings.Contains(latest.Error, "context length exceeded") || latest.NodeCount == 0 || latest.InputTokensEst <= 0 {
		t.Fatalf("failed round status=%+v err=%v", latest, err)
	}
}

func i64String(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
