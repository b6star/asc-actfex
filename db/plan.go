package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WorkerReport is the structured record of one settled worker run, or a
// no_report marker when the worker stopped without reporting. It is stored
// separately from transient notifications and LLM activity logs.
type WorkerReport struct {
	ID             int64      `json:"id"`
	IntentID       int64      `json:"intent_id,omitempty"`
	Worker         string     `json:"worker,omitempty"`
	ReportKey      string     `json:"-"`
	Question       string     `json:"question"`
	Observations   string     `json:"observations"`
	Interpretation string     `json:"interpretation"`
	Unconfirmed    string     `json:"unconfirmed,omitempty"`
	EvidenceIDs    []int64    `json:"evidence_ids"`
	ReportState    string     `json:"report_state"` // reported | no_report
	Status         string     `json:"status"`       // unreviewed | reviewed
	CreatedAt      time.Time  `json:"created_at"`
	ReviewedAt     *time.Time `json:"reviewed_at,omitempty"`
}

// WorkerStatus is one row of the planner's worker status table.
type WorkerStatus struct {
	WorkerID    string `json:"worker_id"`
	IntentID    string `json:"intent_id,omitempty"`
	State       string `json:"state"`
	UpdatedAt   string `json:"updated_at"`
	CurrentTool string `json:"current_tool,omitempty"`
}

// PlannerPlan is one persisted planner decision/plan round.
type PlannerPlan struct {
	ID                 int64     `json:"id"`
	TaskID             int64     `json:"task_id"`
	Revision           int64     `json:"revision"`
	RoundKey           string    `json:"-"`
	Status             string    `json:"status"` // saved | failed | stale
	IsCurrent          bool      `json:"is_current"`
	Decision           string    `json:"decision"`
	GraphRevision      string    `json:"graph_revision"`
	InstructionVersion string    `json:"instruction_version,omitempty"`
	NodeCount          int       `json:"node_count"`
	EdgeCount          int       `json:"edge_count"`
	InputBytes         int64     `json:"input_bytes"`
	InputTokensEst     int       `json:"input_tokens_estimated"`
	ProviderInput      int       `json:"provider_input_tokens"`
	ProviderOutput     int       `json:"provider_output_tokens"`
	LinkedReportIDs    []int64   `json:"linked_report_ids"`
	Unresolved         []string  `json:"unresolved"`
	HoldReasons        []string  `json:"hold_reasons"`
	Error              string    `json:"error,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

type SavePlanInput struct {
	TaskID               int64
	RoundKey             string
	Status               string // saved | failed | stale
	Decision             string
	GraphRevision        string
	InstructionVersion   string
	NodeCount            int
	EdgeCount            int
	InputBytes           int64
	InputTokensEst       int
	ProviderInputTokens  int
	ProviderOutputTokens int
	ReportIDs            []int64
	Unresolved           []string
	HoldReasons          []string
	Error                string
}

// AppendWorkerReport stores a report idempotently per task. Identical resends
// collapse via report_key; inserted=false means the row already existed.
func (d *DB) AppendWorkerReport(ctx context.Context, taskID int64, r WorkerReport) (int64, bool, error) {
	if d == nil || taskID <= 0 {
		return 0, false, nil
	}
	r.Question = SanitizeGraphText(r.Question, 0)
	r.Observations = SanitizeGraphText(r.Observations, 8000)
	r.Interpretation = SanitizeGraphText(r.Interpretation, 1000)
	r.Unconfirmed = SanitizeGraphText(r.Unconfirmed, 1000)
	if r.ReportState != "no_report" {
		r.ReportState = "reported"
	}
	if len(r.EvidenceIDs) == 0 {
		r.EvidenceIDs = []int64{}
	}
	key := r.ReportKey
	if key == "" {
		key = workerReportKey(r)
	}
	evidence, _ := json.Marshal(r.EvidenceIDs)
	var id int64
	err := d.QueryRowContext(ctx, `INSERT INTO task_worker_reports
		(task_id, intent_id, worker, report_key, question, observations, interpretation, unconfirmed, evidence_ids, report_state)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (task_id, report_key) DO NOTHING RETURNING id`,
		taskID, r.IntentID, r.Worker, key, r.Question, r.Observations, r.Interpretation, r.Unconfirmed, string(evidence), r.ReportState).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	if err := d.QueryRowContext(ctx, `SELECT id FROM task_worker_reports WHERE task_id=$1 AND report_key=$2`, taskID, key).Scan(&id); err != nil {
		return 0, false, err
	}
	return id, false, nil
}

func workerReportKey(r WorkerReport) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s",
		r.IntentID, r.Worker, r.Question, r.Observations, r.Interpretation, r.Unconfirmed, r.ReportState)
	if len(r.EvidenceIDs) > 0 {
		ids := append([]int64(nil), r.EvidenceIDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			_, _ = fmt.Fprintf(h, "\x00%d", id)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// UnreviewedReports lists reports that no successful planner round has consumed
// yet, oldest first.
func (d *DB) UnreviewedReports(ctx context.Context, taskID int64) ([]WorkerReport, error) {
	if d == nil || taskID <= 0 {
		return nil, nil
	}
	rows, err := d.QueryContext(ctx, `SELECT id, intent_id, COALESCE(worker,''), question, observations,
		interpretation, COALESCE(unconfirmed,''), evidence_ids, report_state, status, created_at, reviewed_at
		FROM task_worker_reports WHERE task_id=$1 AND status='unreviewed' ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkerReport
	for rows.Next() {
		var r WorkerReport
		var evidence []byte
		if err := rows.Scan(&r.ID, &r.IntentID, &r.Worker, &r.Question, &r.Observations,
			&r.Interpretation, &r.Unconfirmed, &evidence, &r.ReportState, &r.Status, &r.CreatedAt, &r.ReviewedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(evidence, &r.EvidenceIDs)
		if r.EvidenceIDs == nil {
			r.EvidenceIDs = []int64{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// TaskWorkerStatuses returns one row per intent (including terminal, stopped and
// isolated intents) with the latest activity worker/tool/time.
func (d *DB) TaskWorkerStatuses(ctx context.Context, explorationID int64) ([]WorkerStatus, error) {
	if d == nil || explorationID <= 0 {
		return nil, nil
	}
	rows, err := d.QueryContext(ctx, `
SELECT n.id, n.state, n.updated_at,
       COALESCE(last.worker, ''), COALESCE(last.created_at, n.updated_at),
       COALESCE(tool.tool, '')
FROM exploration_nodes n
LEFT JOIN LATERAL (
  SELECT a.worker, a.created_at
  FROM activity a
  WHERE a.exploration_id=n.exploration_id AND a.node_id=n.id
  ORDER BY a.id DESC LIMIT 1
) last ON true
LEFT JOIN LATERAL (
  SELECT st.tool
  FROM activity st
  WHERE st.exploration_id=n.exploration_id AND st.node_id=n.id AND st.kind='tool_use'
    AND NOT EXISTS (
      SELECT 1 FROM activity fin
      WHERE fin.exploration_id=st.exploration_id AND fin.tool_use_id=st.tool_use_id
        AND fin.kind='tool_result' AND fin.id>st.id
    )
  ORDER BY st.id DESC LIMIT 1
) tool ON n.state='running'
WHERE n.exploration_id=$1 AND n.kind='intent'
ORDER BY n.id`, explorationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkerStatus
	for rows.Next() {
		var id int64
		var state string
		var nodeUpdated, lastAt time.Time
		var worker, tool string
		if err := rows.Scan(&id, &state, &nodeUpdated, &worker, &lastAt, &tool); err != nil {
			return nil, err
		}
		updated := nodeUpdated
		if lastAt.After(updated) {
			updated = lastAt
		}
		workerID := worker
		if workerID == "" {
			workerID = "intent#" + strconv.FormatInt(id, 10)
		}
		out = append(out, WorkerStatus{
			WorkerID:    workerID,
			IntentID:    strconv.FormatInt(id, 10),
			State:       state,
			UpdatedAt:   updated.UTC().Format(time.RFC3339),
			CurrentTool: tool,
		})
	}
	return out, rows.Err()
}

func instructionVersionTx(ctx context.Context, tx *sql.Tx, explorationID, taskID int64, desc, goal string) (string, error) {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "task:%d:%s:%s\n", taskID, desc, goal)
	rows, err := tx.QueryContext(ctx, `SELECT id, kind, state, COALESCE(payload->>'text',''), COALESCE(payload->>'summary','')
		FROM exploration_nodes WHERE exploration_id=$1 AND kind IN ('goal','hint') ORDER BY id`, explorationID)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var id int64
		var kind, state, text, summary string
		if err := rows.Scan(&id, &kind, &state, &text, &summary); err != nil {
			rows.Close()
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%d:%s:%s:%s:%s\n", id, kind, state, text, summary)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT id, kind, text FROM task_constraints WHERE exploration_id=$1 ORDER BY id`, explorationID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var kind, text string
		if err := rows.Scan(&id, &kind, &text); err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%d:%s:%s\n", id, kind, text)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return strconv.FormatUint(h.Sum64(), 10), nil
}

// SavePlannerRound inserts a plan/decision row. A successful saved round is
// atomic with acknowledging only the report IDs passed in; failed or stale
// rounds are recorded for diagnosis without touching the current plan or any
// report status. A concurrent instruction edit makes the round stale instead of
// overwriting the newer instruction's plan.
func (d *DB) SavePlannerRound(ctx context.Context, in SavePlanInput) (int64, bool, error) {
	if d == nil || in.TaskID <= 0 {
		return 0, false, nil
	}
	if in.Status == "" {
		in.Status = "saved"
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var explorationID int64
	var desc, goal string
	err = tx.QueryRowContext(ctx, `SELECT exploration_id, COALESCE(description,''), goal
		FROM tasks WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, in.TaskID).Scan(&explorationID, &desc, &goal)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	stale := false
	if in.Status == "saved" && in.InstructionVersion != "" {
		current, err := instructionVersionTx(ctx, tx, explorationID, in.TaskID, desc, goal)
		if err != nil {
			return 0, false, err
		}
		if current != in.InstructionVersion {
			in.Status = "stale"
			in.Error = "stale instruction version: a newer user instruction replaced the plan input"
			stale = true
		}
	}
	roundKey := strings.TrimSpace(in.RoundKey)
	if roundKey == "" {
		h := sha256.New()
		_, _ = fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%s",
			in.TaskID, in.Status, in.GraphRevision, in.InstructionVersion, in.Decision, in.NodeCount, in.EdgeCount, in.Error)
		ids := append([]int64(nil), in.ReportIDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			_, _ = fmt.Fprintf(h, "\x00%d", id)
		}
		roundKey = hex.EncodeToString(h.Sum(nil))
	}
	// Idempotent retry: an identical successful round already exists.
	if in.Status == "saved" {
		var existing int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM task_plans WHERE task_id=$1 AND round_key=$2 AND status='saved' LIMIT 1`,
			in.TaskID, roundKey).Scan(&existing)
		if err == nil {
			return existing, false, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, false, err
		}
	}
	var rev int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision),0)+1 FROM task_plans WHERE task_id=$1`, in.TaskID).Scan(&rev); err != nil {
		return 0, false, err
	}
	linked, _ := json.Marshal(nonNilInt64(in.ReportIDs))
	unresolved, _ := json.Marshal(nonNilStrings(in.Unresolved))
	holds, _ := json.Marshal(nonNilStrings(in.HoldReasons))
	isCurrent := in.Status == "saved" && !stale
	if isCurrent {
		if _, err := tx.ExecContext(ctx, `UPDATE task_plans SET is_current=false WHERE task_id=$1 AND is_current`, in.TaskID); err != nil {
			return 0, false, err
		}
	}
	var planID int64
	err = tx.QueryRowContext(ctx, `INSERT INTO task_plans
		(task_id, revision, round_key, status, is_current, decision, graph_revision, instruction_version,
		 node_count, edge_count, input_bytes, input_tokens_estimated, provider_input_tokens, provider_output_tokens,
		 linked_report_ids, unresolved, hold_reasons, error)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		ON CONFLICT (task_id, round_key) DO UPDATE SET
			status=EXCLUDED.status, is_current=EXCLUDED.is_current, decision=EXCLUDED.decision,
			graph_revision=EXCLUDED.graph_revision, instruction_version=EXCLUDED.instruction_version,
			node_count=EXCLUDED.node_count, edge_count=EXCLUDED.edge_count,
			input_bytes=EXCLUDED.input_bytes, input_tokens_estimated=EXCLUDED.input_tokens_estimated,
			provider_input_tokens=EXCLUDED.provider_input_tokens, provider_output_tokens=EXCLUDED.provider_output_tokens,
			linked_report_ids=EXCLUDED.linked_report_ids, unresolved=EXCLUDED.unresolved,
			hold_reasons=EXCLUDED.hold_reasons, error=EXCLUDED.error
		RETURNING id`,
		in.TaskID, rev, roundKey, in.Status, isCurrent, SanitizeGraphText(in.Decision, 0), in.GraphRevision, in.InstructionVersion,
		in.NodeCount, in.EdgeCount, in.InputBytes, in.InputTokensEst, in.ProviderInputTokens, in.ProviderOutputTokens,
		string(linked), string(unresolved), string(holds), SanitizeGraphText(in.Error, 2000)).Scan(&planID)
	if err != nil {
		return 0, false, err
	}
	if isCurrent {
		for _, rid := range in.ReportIDs {
			if rid <= 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO task_plan_reports(plan_id, report_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, planID, rid); err != nil {
				return 0, false, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE task_worker_reports
				SET status='reviewed', reviewed_at=now(), reviewed_plan_id=$1
				WHERE task_id=$2 AND id=$3 AND status='unreviewed'`, planID, in.TaskID, rid); err != nil {
				return 0, false, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return planID, stale, nil
}

func nonNilInt64(v []int64) []int64 {
	if v == nil {
		return []int64{}
	}
	return v
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

const plannerPlanCols = `id, task_id, revision, round_key, status, is_current, decision, graph_revision,
	instruction_version, node_count, edge_count, input_bytes, input_tokens_estimated,
	provider_input_tokens, provider_output_tokens, linked_report_ids, unresolved, hold_reasons, error, created_at`

func scanPlannerPlan(sc interface{ Scan(...any) error }) (*PlannerPlan, error) {
	var p PlannerPlan
	var linked, unresolved, holds []byte
	err := sc.Scan(&p.ID, &p.TaskID, &p.Revision, &p.RoundKey, &p.Status, &p.IsCurrent, &p.Decision, &p.GraphRevision,
		&p.InstructionVersion, &p.NodeCount, &p.EdgeCount, &p.InputBytes, &p.InputTokensEst,
		&p.ProviderInput, &p.ProviderOutput, &linked, &unresolved, &holds, &p.Error, &p.CreatedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(linked, &p.LinkedReportIDs)
	_ = json.Unmarshal(unresolved, &p.Unresolved)
	_ = json.Unmarshal(holds, &p.HoldReasons)
	if p.LinkedReportIDs == nil {
		p.LinkedReportIDs = []int64{}
	}
	if p.Unresolved == nil {
		p.Unresolved = []string{}
	}
	if p.HoldReasons == nil {
		p.HoldReasons = []string{}
	}
	return &p, nil
}

// CurrentPlannerPlan returns the latest successful current plan, if any.
func (d *DB) CurrentPlannerPlan(ctx context.Context, taskID int64) (*PlannerPlan, error) {
	if d == nil || taskID <= 0 {
		return nil, nil
	}
	p, err := scanPlannerPlan(d.QueryRowContext(ctx, `SELECT `+plannerPlanCols+` FROM task_plans WHERE task_id=$1 AND is_current LIMIT 1`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// LatestPlannerRound returns the latest planner round (saved, failed or stale)
// for Status Board input token / error / graph revision display.
func (d *DB) LatestPlannerRound(ctx context.Context, taskID int64) (*PlannerPlan, error) {
	if d == nil || taskID <= 0 {
		return nil, nil
	}
	p, err := scanPlannerPlan(d.QueryRowContext(ctx, `SELECT `+plannerPlanCols+` FROM task_plans WHERE task_id=$1 ORDER BY id DESC LIMIT 1`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// PlannerPlanHistory returns recent plan/decision rows newest first.
func (d *DB) PlannerPlanHistory(ctx context.Context, taskID int64, limit int) ([]PlannerPlan, error) {
	if d == nil || taskID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := d.QueryContext(ctx, `SELECT `+plannerPlanCols+` FROM task_plans WHERE task_id=$1 ORDER BY id DESC LIMIT $2`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlannerPlan
	for rows.Next() {
		p, err := scanPlannerPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}
