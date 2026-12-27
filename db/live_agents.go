package db

import (
	"context"
	"time"
)

type LiveAgent struct {
	Session      string     `json:"session"`
	Worker       string     `json:"worker"`
	Role         string     `json:"role,omitempty"`
	IntentID     string     `json:"intent_id,omitempty"`
	AssignedWork string     `json:"assigned_work,omitempty"`
	State        string     `json:"state"`
	Tool         string     `json:"tool,omitempty"`
	LastReport   string     `json:"last_report,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	LastAt       time.Time  `json:"last_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
}

// LiveAgents uses persisted run boundaries so a quiet agent stays visible even
// when another agent has emitted enough events to fill the recent history page.
func (s *ExplorationStore) LiveAgents(ctx context.Context, boot time.Time) ([]LiveAgent, error) {
	rows, err := s.db.QueryContext(ctx, `
WITH boundaries AS (
  SELECT DISTINCT ON (node_id, CASE WHEN node_id IS NULL THEN worker ELSE '' END, COALESCE(main_seg, 0))
    id, worker, node_id, COALESCE(main_seg, 0) AS segment, kind, created_at
  FROM activity
  WHERE exploration_id=$1 AND kind IN ('agent_start', 'agent_end')
  ORDER BY node_id, CASE WHEN node_id IS NULL THEN worker ELSE '' END, COALESCE(main_seg, 0), id DESC
), ranked AS (
  SELECT *, row_number() OVER (PARTITION BY (kind='agent_start' AND created_at >= $2) ORDER BY id DESC) AS rank
  FROM boundaries
)
SELECT CASE WHEN b.node_id IS NOT NULL THEN 'intent:' || b.node_id
            WHEN b.worker='mainagent' THEN 'main:' || b.segment
            ELSE 'plan' END,
       b.worker, COALESCE(b.node_id::text, ''),
       CASE WHEN b.kind='agent_end' THEN 'finished'
            WHEN b.created_at < $2 THEN 'interrupted'
            ELSE 'running' END,
       COALESCE(started.created_at, b.created_at),
       COALESCE(latest.created_at, b.created_at),
       CASE WHEN b.kind='agent_end' THEN b.created_at END,
       COALESCE(current_tool.tool, '')
FROM ranked b
LEFT JOIN LATERAL (
  SELECT a.id, a.created_at FROM activity a
  WHERE a.exploration_id=$1 AND a.worker=b.worker AND a.node_id IS NOT DISTINCT FROM b.node_id
    AND COALESCE(a.main_seg, 0)=b.segment AND a.kind='agent_start' AND a.id<=b.id
  ORDER BY a.id DESC LIMIT 1
) started ON true
LEFT JOIN LATERAL (
  SELECT a.created_at FROM activity a
  WHERE a.exploration_id=$1 AND a.worker=b.worker AND a.node_id IS NOT DISTINCT FROM b.node_id
    AND COALESCE(a.main_seg, 0)=b.segment
  ORDER BY a.id DESC LIMIT 1
) latest ON true
LEFT JOIN LATERAL (
  SELECT started_tool.tool
  FROM activity started_tool
  WHERE started_tool.exploration_id=$1 AND started_tool.worker=b.worker
    AND started_tool.node_id IS NOT DISTINCT FROM b.node_id
    AND COALESCE(started_tool.main_seg, 0)=b.segment AND started_tool.kind='tool_use'
    AND started_tool.id>=started.id AND NOT EXISTS (
      SELECT 1 FROM activity finished_tool
      WHERE finished_tool.exploration_id=$1 AND finished_tool.tool_use_id=started_tool.tool_use_id
        AND finished_tool.kind='tool_result' AND finished_tool.id>started_tool.id
    )
  ORDER BY started_tool.id DESC LIMIT 1
) current_tool ON b.kind='agent_start' AND b.created_at >= $2
WHERE (b.kind='agent_start' AND b.created_at >= $2) OR b.rank<=30
ORDER BY (b.kind='agent_start' AND b.created_at >= $2) DESC, b.id DESC`, s.expID, boot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LiveAgent, 0)
	for rows.Next() {
		var a LiveAgent
		if err := rows.Scan(&a.Session, &a.Worker, &a.IntentID, &a.State, &a.StartedAt, &a.LastAt, &a.EndedAt, &a.Tool); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.enrichLiveAgents(context.Background(), out)
	return out, nil
}

func (s *ExplorationStore) enrichLiveAgents(ctx context.Context, agents []LiveAgent) {
	if len(agents) == 0 {
		return
	}
	intentSummary := map[int64]string{}
	if rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(payload->>'summary', payload->>'text', '')
		FROM exploration_nodes WHERE exploration_id=$1 AND kind='intent'`, s.expID); err == nil {
		for rows.Next() {
			var id int64
			var summary string
			if rows.Scan(&id, &summary) == nil {
				intentSummary[id] = CleanGraphSummary(summary)
			}
		}
		rows.Close()
	}
	var taskID int64
	_ = s.db.QueryRowContext(ctx, `SELECT id FROM tasks WHERE exploration_id=$1 AND deleted_at IS NULL LIMIT 1`, s.expID).Scan(&taskID)
	lastReport := map[int64]string{}
	lastError := map[int64]string{}
	if taskID > 0 {
		if rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ON (intent_id) intent_id,
			COALESCE(NULLIF(observations,''), question, ''), report_state
			FROM task_worker_reports WHERE task_id=$1 ORDER BY intent_id, id DESC`, taskID); err == nil {
			for rows.Next() {
				var id int64
				var text, state string
				if rows.Scan(&id, &text, &state) == nil {
					if state == "no_report" || text == "" {
						lastReport[id] = "No report"
					} else {
						lastReport[id] = CleanGraphSummary(text)
					}
				}
			}
			rows.Close()
		}
	}
	if rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ON (node_id) node_id, COALESCE(summary,'')
		FROM activity WHERE exploration_id=$1 AND node_id IS NOT NULL AND kind='result' AND is_error
		ORDER BY node_id, id DESC`, s.expID); err == nil {
		for rows.Next() {
			var id int64
			var summary string
			if rows.Scan(&id, &summary) == nil {
				lastError[id] = CleanGraphSummary(summary)
			}
		}
		rows.Close()
	}
	for i := range agents {
		a := &agents[i]
		switch a.Worker {
		case "mainagent":
			a.Role = "main"
			if a.AssignedWork == "" {
				a.AssignedWork = "Task conversation"
			}
		case "planner":
			a.Role = "planner"
			if a.AssignedWork == "" {
				a.AssignedWork = "Planning round"
			}
		default:
			a.Role = "worker"
		}
		if a.IntentID != "" {
			var id int64
			for _, r := range a.IntentID {
				if r < '0' || r > '9' {
					id = 0
					break
				}
				id = id*10 + int64(r-'0')
			}
			if id > 0 {
				a.AssignedWork = intentSummary[id]
				if a.Role == "worker" {
					a.LastReport = lastReport[id]
					a.LastError = lastError[id]
				}
			}
		}
	}
}
