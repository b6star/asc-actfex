package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GraphNode is one node in the planner's dedicated read model. IDs carry their
// source prefix (asset:/exploration:/ctf:) so numeric IDs from different stores
// never collide. State is null for nodes without an execution state.
type GraphNode struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	State         *string `json:"state"`
	Summary       string  `json:"summary"`
	SummaryStatus string  `json:"summary_status"`
}

// GraphEdge is one directed relation in the read model. Edges are never
// collapsed into a tree; multi-edges, cycles and both directions are preserved.
type GraphEdge struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Kind      string `json:"kind"`
	Direction string `json:"direction"`
}

type GraphTotals struct {
	Nodes    int            `json:"nodes"`
	Edges    int            `json:"edges"`
	BySource map[string]int `json:"by_source"`
	ByState  map[string]int `json:"by_state"`
}

type GraphSnapshot struct {
	TaskID         string         `json:"task_id"`
	Revision       string         `json:"revision"`
	Nodes          []GraphNode    `json:"nodes"`
	Edges          []GraphEdge    `json:"edges"`
	Totals         GraphTotals    `json:"totals"`
	ReportingScope map[string]any `json:"reporting_scope"`
	Incomplete     bool           `json:"incomplete,omitempty"`
	IncompleteNote string         `json:"incomplete_reason,omitempty"`

	TaskDescription    string `json:"-"`
	TaskGoal           string `json:"-"`
	InstructionVersion string `json:"-"`
	ExplorationID      int64  `json:"-"`
	RealTaskID         int64  `json:"-"`
}

// GraphReadOptions narrows the read to what the caller is allowed to see. A nil
// allow-map means every node owned by the task is permitted. Filtered nodes and
// every edge touching them are omitted; a broken reference inside the allowed
// scope is reported as an incomplete snapshot (never as an empty graph).
type GraphReadOptions struct {
	AllowedAssetIDs map[int64]bool
	AllowedNodeIDs  map[int64]bool
}

type GraphIncompleteError struct {
	Reason string
}

func (e GraphIncompleteError) Error() string { return "incomplete graph input: " + e.Reason }

func (d *DB) TaskGraphSnapshot(ctx context.Context, taskID, explorationID int64, opts GraphReadOptions) (*GraphSnapshot, error) {
	if d == nil {
		return nil, errors.New("graph snapshot: database unavailable")
	}
	tx, err := d.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("graph snapshot begin: %w", err)
	}
	defer tx.Rollback()

	var realTaskID int64
	var desc, goal string
	hasTask := false
	err = tx.QueryRowContext(ctx, `SELECT id, COALESCE(description,''), goal, exploration_id
		FROM tasks WHERE id=$1 AND exploration_id=$2 AND deleted_at IS NULL`, taskID, explorationID).
		Scan(&realTaskID, &desc, &goal, &explorationID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT id, COALESCE(description,''), goal, exploration_id
			FROM tasks WHERE exploration_id=$1 AND deleted_at IS NULL ORDER BY id LIMIT 1`, explorationID).
			Scan(&realTaskID, &desc, &goal, &explorationID)
	}
	if err == nil {
		hasTask = true
	} else if errors.Is(err, sql.ErrNoRows) {
		realTaskID = 0
		if e := tx.QueryRowContext(ctx, `SELECT COALESCE(description,''), goal FROM explorations WHERE id=$1`, explorationID).
			Scan(&desc, &goal); e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, fmt.Errorf("graph snapshot task: %w", e)
		}
	} else {
		return nil, fmt.Errorf("graph snapshot task: %w", err)
	}
	reportedTaskID := taskID
	if hasTask {
		reportedTaskID = realTaskID
	}

	snap := &GraphSnapshot{
		TaskID:          strconv.FormatInt(reportedTaskID, 10),
		TaskDescription: desc,
		TaskGoal:        goal,
		ExplorationID:   explorationID,
		RealTaskID:      realTaskID,
	}
	nodeMap := map[string]GraphNode{}
	nodeUpdated := map[string]string{}
	excludedNodes := map[string]bool{}
	excludedAssets := map[int64]bool{}
	bySource := map[string]int{}
	byState := map[string]int{}

	addNode := func(n GraphNode, updated time.Time, source string) {
		if strings.HasPrefix(n.ID, "asset:") {
			id := strings.TrimPrefix(n.ID, "asset:")
			if opts.AllowedAssetIDs != nil {
				raw, _ := strconv.ParseInt(id, 10, 64)
				if !opts.AllowedAssetIDs[raw] {
					excludedNodes[n.ID] = true
					excludedAssets[raw] = true
					return
				}
			}
		}
		if strings.HasPrefix(n.ID, "exploration:") {
			raw, _ := strconv.ParseInt(strings.TrimPrefix(n.ID, "exploration:"), 10, 64)
			if opts.AllowedNodeIDs != nil && !opts.AllowedNodeIDs[raw] {
				excludedNodes[n.ID] = true
				return
			}
		}
		if _, exists := nodeMap[n.ID]; exists {
			return
		}
		nodeMap[n.ID] = n
		nodeUpdated[n.ID] = updated.UTC().Format(time.RFC3339Nano)
		bySource[source]++
		stateKey := "null"
		if n.State != nil {
			stateKey = *n.State
		}
		byState[stateKey]++
	}

	// ---- Exploration graph nodes / edges / anchors ----
	rows, err := tx.QueryContext(ctx, `SELECT id, kind, state, COALESCE(summary,''), COALESCE(summary_status,''), payload, updated_at
		FROM exploration_nodes WHERE exploration_id=$1 ORDER BY id`, explorationID)
	if err != nil {
		return nil, fmt.Errorf("graph snapshot exploration nodes: %w", err)
	}
	for rows.Next() {
		var id int64
		var kind, state, summary, status string
		var payload []byte
		var updated time.Time
		if err := rows.Scan(&id, &kind, &state, &summary, &status, &payload, &updated); err != nil {
			rows.Close()
			return nil, fmt.Errorf("graph snapshot exploration node scan: %w", err)
		}
		var p map[string]any
		_ = json.Unmarshal(payload, &p)
		if summary == "" {
			if derived := DeriveNodeSummary(p); derived != "" {
				summary, status = derived, "fallback"
			} else {
				summary, status = "Summary unavailable", "missing"
			}
		} else {
			summary = CleanGraphSummary(summary)
			if status == "" {
				status = "current"
			}
		}
		st := state
		addNode(GraphNode{
			ID:            "exploration:" + strconv.FormatInt(id, 10),
			Kind:          kind,
			State:         &st,
			Summary:       summary,
			SummaryStatus: status,
		}, updated, "exploration")
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("graph snapshot exploration nodes: %w", err)
	}
	rows.Close()

	type expEdge struct {
		from, to int64
		rel      string
	}
	var explorationEdges []expEdge
	rows, err = tx.QueryContext(ctx, `SELECT src_id, rel, dst_id FROM exploration_edges WHERE exploration_id=$1 ORDER BY src_id, rel, dst_id`, explorationID)
	if err != nil {
		return nil, fmt.Errorf("graph snapshot exploration edges: %w", err)
	}
	for rows.Next() {
		var e expEdge
		if err := rows.Scan(&e.from, &e.rel, &e.to); err != nil {
			rows.Close()
			return nil, fmt.Errorf("graph snapshot exploration edge scan: %w", err)
		}
		explorationEdges = append(explorationEdges, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("graph snapshot exploration edges: %w", err)
	}
	rows.Close()

	type anchorRow struct {
		nodeID, assetID int64
	}
	var anchors []anchorRow
	rows, err = tx.QueryContext(ctx, `SELECT ea.node_id, ea.asset_id
		FROM exploration_anchors ea
		JOIN exploration_nodes n ON n.id=ea.node_id AND n.exploration_id=$1
		ORDER BY ea.node_id, ea.asset_id`, explorationID)
	if err != nil {
		return nil, fmt.Errorf("graph snapshot anchors: %w", err)
	}
	for rows.Next() {
		var a anchorRow
		if err := rows.Scan(&a.nodeID, &a.assetID); err != nil {
			rows.Close()
			return nil, fmt.Errorf("graph snapshot anchor scan: %w", err)
		}
		anchors = append(anchors, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("graph snapshot anchors: %w", err)
	}
	rows.Close()

	// ---- Asset graph nodes (task-owned, linked, anchored, or CTF-referenced) ----
	type assetRow struct {
		ID          int64
		Type        string
		Domain      string
		RootDomain  string
		IP          string
		Port        int
		URL         string
		ServiceType string
		ServiceName string
		AppName     string
		BundleID    string
		PageTitle   string
		Method      string
		Updated     time.Time
	}
	var assets []assetRow
	assetArgs := []any{realTaskID, explorationID}
	assetQuery := `SELECT id, type, COALESCE(domain,''), COALESCE(root_domain,''), COALESCE(ip,''), COALESCE(port,0),
		COALESCE(url,''), COALESCE(service_type,''), COALESCE(service_name,''), COALESCE(app_name,''), COALESCE(bundle_id,''),
		COALESCE(page_title,''), COALESCE(method,''), updated_at
		FROM assets a
		WHERE ($1::bigint > 0 AND ($1::bigint = ANY(a.task_ids)
			OR EXISTS (SELECT 1 FROM task_asset_links l WHERE l.task_id=$1 AND l.asset_id=a.id)
			OR EXISTS (SELECT 1 FROM ctf_review_records r WHERE r.task_id=$1 AND r.web_asset_id=a.id)))
		   OR EXISTS (SELECT 1 FROM exploration_anchors ea JOIN exploration_nodes n ON n.id=ea.node_id
			WHERE n.exploration_id=$2 AND ea.asset_id=a.id)
		ORDER BY a.id`
	rows, err = tx.QueryContext(ctx, assetQuery, assetArgs...)
	if err != nil {
		return nil, fmt.Errorf("graph snapshot assets: %w", err)
	}
	for rows.Next() {
		var a assetRow
		if err := rows.Scan(&a.ID, &a.Type, &a.Domain, &a.RootDomain, &a.IP, &a.Port,
			&a.URL, &a.ServiceType, &a.ServiceName, &a.AppName, &a.BundleID,
			&a.PageTitle, &a.Method, &a.Updated); err != nil {
			rows.Close()
			return nil, fmt.Errorf("graph snapshot asset scan: %w", err)
		}
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("graph snapshot assets: %w", err)
	}
	rows.Close()

	for _, a := range assets {
		summary := assetGraphSummary(a.Type, a.Domain, a.RootDomain, a.IP, a.Port, a.URL,
			a.ServiceType, a.ServiceName, a.AppName, a.BundleID, a.PageTitle, a.Method)
		addNode(GraphNode{
			ID:            "asset:" + strconv.FormatInt(a.ID, 10),
			Kind:          a.Type,
			State:         nil,
			Summary:       summary,
			SummaryStatus: "current",
		}, a.Updated, "asset")
	}

	// ---- CTF record nodes (task-local) ----
	type ctfRow struct {
		ID            int64
		Kind          string
		Title         string
		ParentID      *int64
		AssetRecordID *int64
		WebAssetID    *int64
		Metadata      CTFReviewMetadata
	}
	var ctfRecords []ctfRow
	if hasTask {
		rows, err = tx.QueryContext(ctx, "SELECT "+ctfReviewColumns+" FROM ctf_review_records WHERE task_id=$1 ORDER BY id", realTaskID)
		if err != nil {
			return nil, fmt.Errorf("graph snapshot ctf records: %w", err)
		}
		for rows.Next() {
			rec, err := scanCTFReview(rows)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("graph snapshot ctf record scan: %w", err)
			}
			ctfRecords = append(ctfRecords, ctfRow{
				ID: rec.ID, Kind: rec.Kind, Title: rec.Title, ParentID: rec.ParentID,
				AssetRecordID: rec.AssetRecordID, WebAssetID: rec.WebAssetID, Metadata: rec.Metadata,
			})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("graph snapshot ctf records: %w", err)
		}
		rows.Close()
	}
	for _, r := range ctfRecords {
		var st *string
		if r.Metadata.State != "" {
			v := r.Metadata.State
			st = &v
		}
		summary := ctfGraphSummary(r.Kind, r.Title, r.Metadata, r.ParentID != nil)
		addNode(GraphNode{
			ID:            "ctf:" + strconv.FormatInt(r.ID, 10),
			Kind:          r.Kind,
			State:         st,
			Summary:       summary,
			SummaryStatus: "current",
		}, time.Time{}, "ctf")
	}

	// ---- Edges ----
	edgeByID := map[string]GraphEdge{}
	incomplete := ""
	markIncomplete := func(reason string) {
		if incomplete == "" {
			incomplete = reason
		}
	}
	addEdge := func(id, from, to, kind string) {
		if from == "" || to == "" || from == to {
			return
		}
		// Permission-filtered endpoints silently drop the relation.
		if excludedNodes[from] || excludedNodes[to] {
			return
		}
		if id == "" {
			id = "relation:" + from + ":" + kind + ":" + to
		}
		if _, ok := nodeMap[from]; !ok {
			markIncomplete("edge " + id + " references missing source " + from)
			return
		}
		if _, ok := nodeMap[to]; !ok {
			markIncomplete("edge " + id + " references missing target " + to)
			return
		}
		if _, exists := edgeByID[id]; exists {
			return
		}
		edgeByID[id] = GraphEdge{ID: id, From: from, To: to, Kind: kind, Direction: "forward"}
	}

	for _, e := range explorationEdges {
		from := "exploration:" + strconv.FormatInt(e.from, 10)
		to := "exploration:" + strconv.FormatInt(e.to, 10)
		addEdge("relation:exploration:"+strconv.FormatInt(e.from, 10)+":"+e.rel+":"+strconv.FormatInt(e.to, 10), from, to, e.rel)
	}
	for _, a := range anchors {
		node := "exploration:" + strconv.FormatInt(a.nodeID, 10)
		asset := "asset:" + strconv.FormatInt(a.assetID, 10)
		addEdge("relation:anchor:"+strconv.FormatInt(a.nodeID, 10)+":"+strconv.FormatInt(a.assetID, 10), node, asset, "anchors")
	}
	for _, r := range ctfRecords {
		from := "ctf:" + strconv.FormatInt(r.ID, 10)
		if r.ParentID != nil {
			addEdge("relation:ctf:"+strconv.FormatInt(r.ID, 10)+":parent:"+strconv.FormatInt(*r.ParentID, 10),
				from, "ctf:"+strconv.FormatInt(*r.ParentID, 10), "parent")
		}
		if r.AssetRecordID != nil {
			addEdge("relation:ctf:"+strconv.FormatInt(r.ID, 10)+":references:"+strconv.FormatInt(*r.AssetRecordID, 10),
				from, "ctf:"+strconv.FormatInt(*r.AssetRecordID, 10), "references")
		}
		if r.WebAssetID != nil {
			addEdge("relation:ctf:"+strconv.FormatInt(r.ID, 10)+":web_asset:"+strconv.FormatInt(*r.WebAssetID, 10),
				from, "asset:"+strconv.FormatInt(*r.WebAssetID, 10), "web_asset")
		}
		if r.Metadata.IntentID != nil {
			addEdge("relation:ctf:"+strconv.FormatInt(r.ID, 10)+":intent:"+strconv.FormatInt(*r.Metadata.IntentID, 10),
				from, "exploration:"+strconv.FormatInt(*r.Metadata.IntentID, 10), "intent")
		}
	}

	// Derived asset relationships from the existing structured fields.
	rootByDomain := map[string]int64{}
	hostByDomain := map[string]int64{}
	ipByValue := map[string]int64{}
	serviceByHost := map[string]int64{}
	for _, a := range assets {
		if excludedAssets[a.ID] {
			continue
		}
		domain := strings.ToLower(strings.TrimSpace(a.Domain))
		if a.Type == "root_domain" && domain != "" {
			rootByDomain[domain] = a.ID
		}
		if (a.Type == "subdomain" || a.Type == "root_domain") && domain != "" {
			if _, ok := hostByDomain[domain]; !ok || a.Type == "subdomain" {
				hostByDomain[domain] = a.ID
			}
		}
		if a.Type == "ip" && strings.TrimSpace(a.IP) != "" {
			ipByValue[strings.ToLower(strings.TrimSpace(a.IP))] = a.ID
		}
		if a.Type == "service" {
			if h := urlHost(a.URL); h != "" {
				serviceByHost[h] = a.ID
			}
		}
	}
	assetID := func(id int64) string { return "asset:" + strconv.FormatInt(id, 10) }
	for _, a := range assets {
		if excludedAssets[a.ID] {
			continue
		}
		fromID := assetID(a.ID)
		root := strings.ToLower(strings.TrimSpace(a.RootDomain))
		if a.Type != "root_domain" && root != "" {
			if rid, ok := rootByDomain[root]; ok && rid != a.ID {
				addEdge("relation:asset:"+strconv.FormatInt(a.ID, 10)+":root_domain:"+strconv.FormatInt(rid, 10),
					fromID, assetID(rid), "root_domain")
			}
		}
		domain := strings.ToLower(strings.TrimSpace(a.Domain))
		if (a.Type == "service" || a.Type == "app" || a.Type == "endpoint") && domain != "" {
			if hid, ok := hostByDomain[domain]; ok && hid != a.ID {
				addEdge("relation:asset:"+strconv.FormatInt(a.ID, 10)+":host:"+strconv.FormatInt(hid, 10),
					fromID, assetID(hid), "host")
			}
		}
		ip := strings.ToLower(strings.TrimSpace(a.IP))
		if a.Type == "service" && ip != "" {
			if iid, ok := ipByValue[ip]; ok && iid != a.ID {
				addEdge("relation:asset:"+strconv.FormatInt(a.ID, 10)+":host_ip:"+strconv.FormatInt(iid, 10),
					fromID, assetID(iid), "host")
			}
		}
		if a.Type == "endpoint" {
			if h := urlHost(a.URL); h != "" {
				if sid, ok := serviceByHost[h]; ok && sid != a.ID {
					addEdge("relation:asset:"+strconv.FormatInt(a.ID, 10)+":endpoint_of:"+strconv.FormatInt(sid, 10),
						fromID, assetID(sid), "endpoint_of")
				}
			}
		}
	}

	// Stable ordering and revision.
	nodes := make([]GraphNode, 0, len(nodeMap))
	for _, n := range nodeMap {
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	edges := make([]GraphEdge, 0, len(edgeByID))
	for _, e := range edgeByID {
		edges = append(edges, e)
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })

	h := fnv.New64a()
	for _, n := range nodes {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\n",
			n.ID, n.Kind, stateText(n.State), n.Summary, n.SummaryStatus, nodeUpdated[n.ID])
	}
	for _, e := range edges {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\n", e.ID, e.From, e.To, e.Kind, e.Direction)
	}
	snap.Nodes = nodes
	snap.Edges = edges
	snap.Revision = fmt.Sprintf("%016x", h.Sum64())
	snap.Totals = GraphTotals{Nodes: len(nodes), Edges: len(edges), BySource: bySource, ByState: byState}
	snap.ReportingScope = map[string]any{
		"task_id":        snap.TaskID,
		"exploration_id": strconv.FormatInt(explorationID, 10),
		"asset_scope":    "task-owned, linked, anchored and CTF-referenced assets",
		"includes":       []string{"assets", "exploration_edges", "exploration_anchors", "ctf_records"},
	}
	iv, err := instructionVersionTx(ctx, tx, explorationID, realTaskID, desc, goal)
	if err != nil {
		return nil, fmt.Errorf("graph snapshot instruction version: %w", err)
	}
	snap.InstructionVersion = iv
	if incomplete != "" {
		snap.Incomplete = true
		snap.IncompleteNote = incomplete
		_ = tx.Rollback()
		return snap, GraphIncompleteError{Reason: incomplete}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("graph snapshot commit: %w", err)
	}
	return snap, nil
}

// TaskGraphSnapshot reads the task's full graph via this exploration handle.
func (s *ExplorationStore) TaskGraphSnapshot(ctx context.Context, taskID int64, opts GraphReadOptions) (*GraphSnapshot, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("graph snapshot: store unavailable")
	}
	return s.db.TaskGraphSnapshot(ctx, taskID, s.expID, opts)
}

// UnreviewedReports lists this exploration's unreviewed worker reports.
func (s *ExplorationStore) UnreviewedReports(ctx context.Context, taskID int64) ([]WorkerReport, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return s.db.UnreviewedReports(ctx, taskID)
}

// TaskWorkerStatuses lists all intents' current worker status rows.
func (s *ExplorationStore) TaskWorkerStatuses(ctx context.Context) ([]WorkerStatus, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return s.db.TaskWorkerStatuses(ctx, s.expID)
}

// CurrentPlannerPlan returns the current persisted plan for the task.
func (s *ExplorationStore) CurrentPlannerPlan(ctx context.Context, taskID int64) (*PlannerPlan, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return s.db.CurrentPlannerPlan(ctx, taskID)
}

// SavePlannerRound persists a planner round through this store's database.
func (s *ExplorationStore) SavePlannerRound(ctx context.Context, in SavePlanInput) (int64, bool, error) {
	if s == nil || s.db == nil {
		return 0, false, nil
	}
	return s.db.SavePlannerRound(ctx, in)
}

// AppendWorkerReport stores a structured worker report through this store.
func (s *ExplorationStore) AppendWorkerReport(ctx context.Context, taskID int64, r WorkerReport) (int64, bool, error) {
	if s == nil || s.db == nil {
		return 0, false, nil
	}
	return s.db.AppendWorkerReport(ctx, taskID, r)
}

func stateText(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func urlHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func assetGraphSummary(typ, domain, rootDomain, ip string, port int, rawURL, serviceType, serviceName, appName, bundleID, pageTitle, method string) string {
	var s string
	switch typ {
	case "root_domain":
		s = "Root domain " + domain
	case "ip":
		s = "IP address " + ip
	case "subdomain":
		s = "Subdomain " + domain
	case "app":
		name := appName
		if name == "" {
			name = bundleID
		}
		if name == "" {
			name = domain
		}
		s = "Application " + name
	case "service":
		name := rawURL
		if name == "" {
			host := domain
			if host == "" {
				host = ip
			}
			name = host
			if port > 0 {
				name += ":" + strconv.Itoa(port)
			}
		}
		if serviceType == "" {
			serviceType = "network"
		}
		s = strings.ToUpper(serviceType[:1]) + serviceType[1:] + " service " + name
	case "endpoint":
		s = "Endpoint " + strings.TrimSpace(method+" "+rawURL)
	default:
		if domain != "" {
			s = typ + " " + domain
		} else if ip != "" {
			s = typ + " " + ip
		} else {
			s = typ
		}
	}
	if pageTitle != "" && (typ == "app" || typ == "service") {
		s += " (" + pageTitle + ")"
	}
	return CleanGraphSummary(s)
}

func ctfGraphSummary(kind, title string, m CTFReviewMetadata, derived bool) string {
	fileType := func(path string) string {
		lower := strings.ToLower(path)
		switch {
		case strings.HasSuffix(lower, ".zip"), strings.HasSuffix(lower, ".tar"), strings.HasSuffix(lower, ".gz"), strings.HasSuffix(lower, ".7z"), strings.HasSuffix(lower, ".rar"):
			return "archive"
		case strings.HasSuffix(lower, ".png"), strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"), strings.HasSuffix(lower, ".gif"), strings.HasSuffix(lower, ".webp"):
			return "image"
		case strings.HasSuffix(lower, ".txt"), strings.HasSuffix(lower, ".md"), strings.HasSuffix(lower, ".py"), strings.HasSuffix(lower, ".js"), strings.HasSuffix(lower, ".c"), strings.HasSuffix(lower, ".cpp"), strings.HasSuffix(lower, ".json"), strings.HasSuffix(lower, ".html"):
			return "text"
		default:
			return "binary"
		}
	}
	var s string
	switch kind {
	case "artifact":
		count := len(m.Members)
		if count == 0 {
			count = 1
		}
		origin := "Supplied"
		if derived || m.Origin == "derived" {
			origin = "Derived"
		}
		if count > 1 {
			seenTypes := map[string]bool{}
			var types []string
			for _, member := range m.Members {
				typ := fileType(member.Path)
				if !seenTypes[typ] {
					seenTypes[typ] = true
					types = append(types, typ)
				}
			}
			sort.Strings(types)
			s = fmt.Sprintf("%s bundle of %d files (%s)", origin, count, strings.Join(types, ", "))
		} else {
			path := m.Path
			if len(m.Members) == 1 {
				path = m.Members[0].Path
			}
			s = fmt.Sprintf("%s %s file, 1 file", origin, fileType(path))
		}
	case "attempt":
		s = fmt.Sprintf("Attempt %s (%s)", title, m.State)
	case "evidence":
		s = fmt.Sprintf("Evidence from %s: %s", m.Source, title)
	case "fact":
		s = fmt.Sprintf("Fact (%s): %s", m.State, title)
	case "flag_candidate":
		s = fmt.Sprintf("Flag candidate (%s) found at %s", m.State, m.Location)
	case "instance", "resource":
		label := strings.ToUpper(kind[:1]) + kind[1:]
		s = fmt.Sprintf("%s provided by %s: %s", label, m.Source, title)
	default:
		s = kind + ": " + title
	}
	return CleanGraphSummary(s)
}
