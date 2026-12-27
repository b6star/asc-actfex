package db

import (
	"context"
	"testing"
)

func TestPlannerReportsAndPlansAtomicity(t *testing.T) {
	ctx := context.Background()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("plan task", "plan goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	es := d.Exploration(task.ExplorationID)
	snap, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Two reports; identical resend deduplicates.
	r1 := WorkerReport{IntentID: 11, Worker: "work#1", Question: "probe login", Observations: "found login form", Interpretation: "proceed", Unconfirmed: "not yet tested admin", EvidenceIDs: []int64{4}}
	id1, inserted, err := es.AppendWorkerReport(ctx, task.ID, r1)
	if err != nil || !inserted || id1 <= 0 {
		t.Fatalf("append r1: id=%d inserted=%v err=%v", id1, inserted, err)
	}
	id1dup, inserted, err := es.AppendWorkerReport(ctx, task.ID, r1)
	if err != nil || inserted || id1dup != id1 {
		t.Fatalf("duplicate report not deduped: id=%d inserted=%v err=%v", id1dup, inserted, err)
	}
	r2 := WorkerReport{IntentID: 12, Worker: "work#2", Question: "probe upload", ReportState: "no_report"}
	id2, inserted, err := es.AppendWorkerReport(ctx, task.ID, r2)
	if err != nil || !inserted {
		t.Fatalf("append r2: %v", err)
	}
	pending, err := es.UnreviewedReports(ctx, task.ID)
	if err != nil || len(pending) != 2 {
		t.Fatalf("unreviewed=%d err=%v", len(pending), err)
	}
	// First saved round consumes only r1; r2 remains unreviewed.
	plan1, stale, err := es.SavePlannerRound(ctx, SavePlanInput{
		TaskID: task.ID, Status: "saved", Decision: "plan one",
		GraphRevision: snap.Revision, InstructionVersion: snap.InstructionVersion,
		NodeCount: len(snap.Nodes), EdgeCount: len(snap.Edges),
		InputBytes: 1234, InputTokensEst: 321, ProviderInputTokens: 300, ProviderOutputTokens: 40,
		ReportIDs: []int64{id1},
	})
	if err != nil || stale || plan1 <= 0 {
		t.Fatalf("save plan1: id=%d stale=%v err=%v", plan1, stale, err)
	}
	// Identical retry returns the same plan id (no duplicate rows).
	plan1retry, _, err := es.SavePlannerRound(ctx, SavePlanInput{
		TaskID: task.ID, Status: "saved", Decision: "plan one",
		GraphRevision: snap.Revision, InstructionVersion: snap.InstructionVersion,
		NodeCount: len(snap.Nodes), EdgeCount: len(snap.Edges),
		InputBytes: 1234, InputTokensEst: 321, ProviderInputTokens: 300, ProviderOutputTokens: 40,
		ReportIDs: []int64{id1},
	})
	if err != nil || plan1retry != plan1 {
		t.Fatalf("retry duplicated plan: %d vs %d err=%v", plan1retry, plan1, err)
	}
	pending, err = es.UnreviewedReports(ctx, task.ID)
	if err != nil || len(pending) != 1 || pending[0].ID != id2 {
		t.Fatalf("r2 should remain unreviewed: %+v err=%v", pending, err)
	}
	current, err := es.CurrentPlannerPlan(ctx, task.ID)
	if err != nil || current == nil || current.ID != plan1 || current.Decision != "plan one" || current.InputTokensEst != 321 || current.ProviderInput != 300 {
		t.Fatalf("current plan=%+v err=%v", current, err)
	}
	// Failed round must not replace the current plan or acknowledge reports.
	failedID, stale, err := es.SavePlannerRound(ctx, SavePlanInput{
		TaskID: task.ID, Status: "failed", GraphRevision: snap.Revision + "x",
		NodeCount: len(snap.Nodes), EdgeCount: len(snap.Edges), InputBytes: 99999, InputTokensEst: 5000,
		Error: "context length exceeded",
	})
	if err != nil || stale || failedID <= 0 {
		t.Fatalf("save failed round: id=%d stale=%v err=%v", failedID, stale, err)
	}
	current, _ = es.CurrentPlannerPlan(ctx, task.ID)
	if current == nil || current.ID != plan1 {
		t.Fatalf("failed round overwrote current plan: %+v", current)
	}
	pending, _ = es.UnreviewedReports(ctx, task.ID)
	if len(pending) != 1 {
		t.Fatalf("failed round acknowledged reports: %d", len(pending))
	}
	latest, err := d.LatestPlannerRound(ctx, task.ID)
	if err != nil || latest == nil || latest.ID != failedID || latest.Error != "context length exceeded" || latest.InputTokensEst != 5000 {
		t.Fatalf("latest round=%+v err=%v", latest, err)
	}
	// User instruction change makes an in-flight round stale: it cannot overwrite
	// the current plan or acknowledge the pending report.
	if _, err := es.AddNode(KindHint, map[string]any{"text": "new instruction"}, 0, "active", "human", nil); err != nil {
		t.Fatal(err)
	}
	staleID, stale, err := es.SavePlannerRound(ctx, SavePlanInput{
		TaskID: task.ID, Status: "saved", Decision: "stale plan",
		GraphRevision: snap.Revision, InstructionVersion: snap.InstructionVersion,
		ReportIDs: []int64{id2},
	})
	if err != nil || !stale || staleID <= 0 {
		t.Fatalf("stale round: id=%d stale=%v err=%v", staleID, stale, err)
	}
	current, _ = es.CurrentPlannerPlan(ctx, task.ID)
	if current == nil || current.ID != plan1 {
		t.Fatalf("stale round overwrote current plan: %+v", current)
	}
	pending, _ = es.UnreviewedReports(ctx, task.ID)
	if len(pending) != 1 || pending[0].ID != id2 {
		t.Fatalf("stale round acknowledged report: %+v", pending)
	}
	// A fresh snapshot's instruction version saves plan2 and atomically consumes r2.
	fresh, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.InstructionVersion == snap.InstructionVersion {
		t.Fatal("instruction version did not change after new hint")
	}
	plan2, stale, err := es.SavePlannerRound(ctx, SavePlanInput{
		TaskID: task.ID, Status: "saved", Decision: "plan two",
		GraphRevision: fresh.Revision, InstructionVersion: fresh.InstructionVersion,
		ReportIDs: []int64{id2}, Unresolved: []string{"u1"}, HoldReasons: []string{"h1"},
	})
	if err != nil || stale || plan2 == plan1 {
		t.Fatalf("save plan2: id=%d stale=%v err=%v", plan2, stale, err)
	}
	pending, _ = es.UnreviewedReports(ctx, task.ID)
	if len(pending) != 0 {
		t.Fatalf("r2 not acknowledged: %+v", pending)
	}
	history, err := d.PlannerPlanHistory(ctx, task.ID, 20)
	if err != nil || len(history) < 4 {
		t.Fatalf("plan history=%d err=%v", len(history), err)
	}
}

func TestWorkerReportKeyDedupAndRedaction(t *testing.T) {
	ctx := context.Background()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("report task", "goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	es := d.Exploration(task.ExplorationID)
	report := WorkerReport{
		IntentID: 1, Worker: "w", Question: "q",
		Observations:   "Authorization: Bearer sk-abcdefghijklmnop password=TOPSECRET",
		Interpretation: "ok", EvidenceIDs: []int64{9, 2, 2},
	}
	if _, _, err := es.AppendWorkerReport(ctx, task.ID, report); err != nil {
		t.Fatal(err)
	}
	pending, err := es.UnreviewedReports(ctx, task.ID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	if containsAny(pending[0].Observations, "sk-abcdefghijklmnop", "TOPSECRET") {
		t.Fatalf("secret leaked into stored report: %q", pending[0].Observations)
	}
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if len(n) > 0 && len(s) >= len(n) {
			for i := 0; i+len(n) <= len(s); i++ {
				if s[i:i+len(n)] == n {
					return true
				}
			}
		}
	}
	return false
}
