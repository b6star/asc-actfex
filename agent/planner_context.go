package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
)

// renderMainReviewContext keeps automatic reviews small. Complete records remain
// available through graph and node lookup tools when a decision needs them.
func renderMainReviewContext(snapshot *db.GraphSnapshot, statuses []db.WorkerStatus, reports []db.WorkerReport, current *db.PlannerPlan, env dataEnvelope) string {
	var b strings.Builder
	if snapshot != nil {
		nodes := make([]db.GraphNode, 0, 20)
		for _, n := range snapshot.Nodes {
			state := ""
			if n.State != nil {
				state = *n.State
			}
			if n.Kind == "goal" || (n.Kind == "intent" && (state == "open" || state == "running")) {
				n.Summary = shortReviewText(n.Summary, 180)
				nodes = append(nodes, n)
			}
		}
		// A small recent sample signals relevant changes without transferring the graph.
		for i := len(snapshot.Nodes) - 1; i >= 0 && len(nodes) < 32; i-- {
			n := snapshot.Nodes[i]
			if n.Kind != "fact" && n.Kind != "flag_candidate" && n.Kind != "evidence" {
				continue
			}
			n.Summary = shortReviewText(n.Summary, 180)
			nodes = append(nodes, n)
		}
		brief, _ := json.Marshal(map[string]any{"revision": snapshot.Revision, "totals": snapshot.Totals, "key_nodes": nodes})
		b.WriteString("\n\n[Task graph summary; inspect graph_overview/node_detail for more]:\n")
		b.WriteString(env.wrap("graph", string(brief)))
	}
	active := make([]db.WorkerStatus, 0, len(statuses))
	for _, s := range statuses {
		if s.State == "running" || s.State == "queued" {
			active = append(active, s)
		}
	}
	statusJSON, _ := json.Marshal(active)
	b.WriteString("\n\n[Active workers]:\n")
	b.WriteString(env.wrap("worker_statuses", string(statusJSON)))
	briefReports := make([]map[string]any, 0, len(reports))
	for _, r := range reports {
		briefReports = append(briefReports, map[string]any{"id": r.ID, "intent_id": r.IntentID, "state": r.ReportState, "observations": shortReviewText(r.Observations, 500), "interpretation": shortReviewText(r.Interpretation, 250), "unconfirmed": shortReviewText(r.Unconfirmed, 250), "evidence_ids": r.EvidenceIDs})
	}
	reportJSON, _ := json.Marshal(briefReports)
	b.WriteString("\n\n[New worker reports; full output via get_worker_output/get_worker_trace]:\n")
	b.WriteString(env.wrap("worker_reports", string(reportJSON)))
	if current != nil {
		planJSON, _ := json.Marshal(map[string]any{"revision": current.Revision, "decision": shortReviewText(current.Decision, 500), "unresolved": current.Unresolved, "hold_reasons": current.HoldReasons})
		b.WriteString("\n\n[Previous decision]:\n")
		b.WriteString(env.wrap("current_plan", string(planJSON)))
	}
	return b.String()
}

func shortReviewText(s string, max int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

// renderPlannerGraphContext adds the dedicated full read model, every worker's
// status and all unreviewed structured reports. The graph is intentionally not
// capped, filtered by recency or folded; source-qualified IDs and stable order
// make equal snapshots byte-identical. Reports are kept separate from transient
// trigger notifications, so draining a trigger queue never counts as review.
func renderPlannerGraphContext(snapshot *db.GraphSnapshot, statuses []db.WorkerStatus, reports []db.WorkerReport, current *db.PlannerPlan, env dataEnvelope) string {
	var b strings.Builder
	if snapshot != nil {
		graphJSON, _ := json.Marshal(snapshot)
		b.WriteString("\n\n[Full graph read model (complete task-owned Asset Graph + Exploration Graph + CTF records and their links; source-qualified stable IDs, all nodes/edges regardless of age/state/filter, no count or token cap)]:\n")
		b.WriteString(env.wrap("graph", string(graphJSON)))
		b.WriteString(fmt.Sprintf("\n(graph revision %s, nodes %d, edges %d, instruction version %s)",
			snapshot.Revision, snapshot.Totals.Nodes, snapshot.Totals.Edges, snapshot.InstructionVersion))
	}
	if statuses == nil {
		statuses = []db.WorkerStatus{}
	}
	statusJSON, _ := json.Marshal(statuses)
	b.WriteString("\n\n[All worker statuses (every assigned intent, including running, finished, failed, stopped and isolated workers)]:\n")
	b.WriteString(env.wrap("worker_statuses", string(statusJSON)))

	if reports == nil {
		reports = []db.WorkerReport{}
	}
	reportJSON, _ := json.Marshal(reports)
	b.WriteString("\n\n[Unreviewed worker reports since the last successful plan (structured reports, not notification fragments; only reports acknowledged with the saved plan are removed from this list)]:\n")
	b.WriteString(env.wrap("worker_reports", string(reportJSON)))

	if current != nil {
		planJSON, _ := json.Marshal(map[string]any{
			"revision":          current.Revision,
			"decision":          current.Decision,
			"graph_revision":    current.GraphRevision,
			"linked_report_ids": current.LinkedReportIDs,
			"unresolved":        current.Unresolved,
			"hold_reasons":      current.HoldReasons,
			"created_at":        current.CreatedAt,
		})
		b.WriteString("\n\n[Current persisted plan and decisions from the last successful main agent review (history is preserved per task)]:\n")
		b.WriteString(env.wrap("current_plan", string(planJSON)))
	}
	return b.String()
}

// plannerReportFollowups turns report unconfirmed items and no_report markers
// into durable unresolved/hold lists saved with the plan that reviews them.
func plannerReportFollowups(reports []db.WorkerReport) (unresolved, holds []string) {
	for _, r := range reports {
		if r.Unconfirmed != "" {
			unresolved = append(unresolved, fmt.Sprintf("intent #%d: %s", r.IntentID, r.Unconfirmed))
		}
		if r.ReportState == "no_report" {
			holds = append(holds, fmt.Sprintf("intent #%d: worker stopped without a report", r.IntentID))
		}
	}
	return unresolved, holds
}

// estimatePlannerInputTokens estimates the complete outgoing request size
// (system + user input), separate from provider-reported usage. The rough 4
// runes/token ratio is only an estimator, never enforcement.
func estimatePlannerInputTokens(system []string, input string) int {
	runes := utf8.RuneCountInString(input)
	for _, s := range system {
		runes += utf8.RuneCountInString(s)
	}
	if runes <= 0 {
		return 0
	}
	return (runes + 3) / 4
}

func recordPlannerFailure(ctx context.Context, ts *db.ExplorationStore, taskID int64, snap *db.GraphSnapshot, inputBytes int64, inputTokens int, cause error) {
	if ts == nil || taskID <= 0 || cause == nil || ctx.Err() != nil {
		return
	}
	in := db.SavePlanInput{
		TaskID:         taskID,
		Status:         "failed",
		InputBytes:     inputBytes,
		InputTokensEst: inputTokens,
		Error:          cause.Error(),
	}
	if snap != nil {
		in.GraphRevision = snap.Revision
		in.InstructionVersion = snap.InstructionVersion
		in.NodeCount = len(snap.Nodes)
		in.EdgeCount = len(snap.Edges)
	}
	_, _, _ = ts.SavePlannerRound(ctx, in)
}
