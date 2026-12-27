package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTaskGraphSnapshotFullStructure(t *testing.T) {
	ctx := context.Background()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("snapshot task", "snapshot goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := d.CreateTaskWithOptions("other task", "other goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.DeleteTask(task.ID)
		_ = d.DeleteTask(other.ID)
	})
	assets := d.Assets()
	baseDomain := fmt.Sprintf("snap%d.test", time.Now().UnixNano())
	rootID, err := assets.UpsertRootDomain(UpsertRootDomainReq{Domain: baseDomain, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	subID, err := assets.UpsertSubdomain(UpsertSubdomainReq{Domain: "app." + baseDomain, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	serviceID, err := assets.UpsertHTTPService(UpsertHTTPServiceReq{URL: "http://app." + baseDomain + ":80", TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	endpointID, err := assets.UpsertEndpoint(UpsertEndpointReq{URL: "http://app." + baseDomain + "/api", Method: "GET", TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	otherRoot, err := assets.UpsertRootDomain(UpsertRootDomainReq{Domain: fmt.Sprintf("other%d.test", time.Now().UnixNano()), TaskID: other.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = assets.DeleteByIDs([]int64{rootID, subID, serviceID, endpointID, otherRoot}) })

	es := d.Exploration(task.ExplorationID)
	goalID, err := es.AddGoal(map[string]any{"text": "find the admin flag"}, "human")
	if err != nil {
		t.Fatal(err)
	}
	intent1, err := es.AddIntent(map[string]any{"summary": "probe login", "asset_ids": []int64{rootID}}, 5, []int64{rootID}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	intent2, err := es.AddIntent(map[string]any{"summary": "probe upload"}, 5, []int64{serviceID}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	factSecret, err := es.AddNode("fact", map[string]any{
		"summary": "observed password=SUPERSECRET1234567890",
		"detail":  "SENSITIVE_MARKER_DO_NOT_COPY",
	}, 1, "confirmed", "worker", []int64{endpointID})
	if err != nil {
		t.Fatal(err)
	}
	// Isolated legacy node with no summary columns: must still be present with a
	// missing/fallback status rather than dropped or replaced by raw JSON.
	var legacyID int64
	if err := d.QueryRowContext(ctx, `INSERT INTO exploration_nodes(exploration_id, kind, payload, state, origin)
		VALUES ($1,'hint',$2,'active','human') RETURNING id`, task.ExplorationID, `{}`).Scan(&legacyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `UPDATE exploration_nodes SET summary='', summary_status='' WHERE id=$1`, legacyID); err != nil {
		t.Fatal(err)
	}
	if err := es.Link(intent1, "yields", factSecret); err != nil {
		t.Fatal(err)
	}
	if err := es.Link(intent2, "derived_from", intent1); err != nil {
		t.Fatal(err)
	}
	if err := es.Link(intent1, "derived_from", intent2); err != nil { // cycle preserved
		t.Fatal(err)
	}
	if err := es.Link(intent1, "yields", factSecret); err != nil { // duplicate insert is idempotent
		t.Fatal(err)
	}

	// CTF records: one bundle artifact and one derived artifact linked by parent_id.
	rawMembers := []CTFArtifactMember{
		{Name: "chall.zip", Path: "uploads/a/chall.zip", SHA256: strings.Repeat("a", 64), Bytes: 10, Source: "upload"},
		{Name: "notes.txt", Path: "uploads/b/notes.txt", SHA256: strings.Repeat("b", 64), Bytes: 4, Source: "upload"},
	}
	artifact, err := d.AddCTFReview(ctx, task.ID, CTFReviewRecord{
		Kind: "artifact", Title: "Supplied files (2)", Description: "bundle",
		Metadata: CTFReviewMetadata{Path: "uploads/bundle.json", SHA256: strings.Repeat("c", 64), Bytes: int64Ptr(100), Source: "manifest", Members: rawMembers},
	})
	if err != nil {
		t.Fatal(err)
	}
	derived, err := d.AddCTFReview(ctx, task.ID, CTFReviewRecord{
		Kind: "artifact", Title: "Extracted file", Description: "derived", ParentID: &artifact.ID,
		Metadata: CTFReviewMetadata{Path: "uploads/derived.bin", SHA256: strings.Repeat("d", 64), Bytes: int64Ptr(20), Source: "worker"},
	})
	if err != nil {
		t.Fatal(err)
	}

	snap, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	nodeByID := map[string]GraphNode{}
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	for _, id := range []string{
		fmt.Sprintf("asset:%d", rootID), fmt.Sprintf("asset:%d", subID),
		fmt.Sprintf("asset:%d", serviceID), fmt.Sprintf("asset:%d", endpointID),
		fmt.Sprintf("exploration:%d", goalID), fmt.Sprintf("exploration:%d", intent1),
		fmt.Sprintf("exploration:%d", intent2), fmt.Sprintf("exploration:%d", factSecret),
		fmt.Sprintf("exploration:%d", legacyID), fmt.Sprintf("ctf:%d", artifact.ID), fmt.Sprintf("ctf:%d", derived.ID),
	} {
		if _, ok := nodeByID[id]; !ok {
			t.Errorf("missing node %s", id)
		}
	}
	if _, exists := nodeByID[fmt.Sprintf("asset:%d", otherRoot)]; exists {
		t.Fatalf("other task asset leaked into snapshot")
	}
	// Sorted stable node IDs and full relation preservation (cycle + multiple edges).
	for i := 1; i < len(snap.Nodes); i++ {
		if snap.Nodes[i-1].ID >= snap.Nodes[i].ID {
			t.Fatalf("nodes not stably sorted at %d: %s >= %s", i, snap.Nodes[i-1].ID, snap.Nodes[i].ID)
		}
	}
	edgeKinds := map[string]bool{}
	cyclic := false
	for _, e := range snap.Edges {
		edgeKinds[e.Kind] = true
		if e.From == fmt.Sprintf("exploration:%d", intent1) && e.To == fmt.Sprintf("exploration:%d", intent2) && e.Kind == "derived_from" {
			cyclic = true
		}
	}
	if !cyclic {
		t.Fatal("cycle edge missing")
	}
	for _, kind := range []string{"anchors", "yields", "derived_from", "root_domain", "host", "endpoint_of", "parent"} {
		if !edgeKinds[kind] {
			t.Errorf("expected edge kind %q missing (have %v)", kind, edgeKinds)
		}
	}
	if snap.Totals.Nodes != len(snap.Nodes) || snap.Totals.Edges != len(snap.Edges) || snap.Totals.BySource["asset"] != 4 || snap.Totals.BySource["exploration"] != 6 || snap.Totals.BySource["ctf"] != 2 {
		t.Fatalf("unexpected totals: %+v", snap.Totals)
	}
	if snap.Totals.ByState["deleted"] != 0 {
		t.Fatalf("state totals computed incorrectly: %+v", snap.Totals.ByState)
	}
	legacy := nodeByID[fmt.Sprintf("exploration:%d", legacyID)]
	if legacy.SummaryStatus != "missing" || legacy.Summary == "" {
		t.Fatalf("legacy missing summary not represented: %+v", legacy)
	}
	secret := nodeByID[fmt.Sprintf("exploration:%d", factSecret)]
	if strings.Contains(secret.Summary, "SUPERSECRET1234567890") {
		t.Fatalf("secret leaked into summary: %q", secret.Summary)
	}
	blob, _ := json.Marshal(snap)
	if strings.Contains(string(blob), "SENSITIVE_MARKER_DO_NOT_COPY") {
		t.Fatalf("raw payload marker leaked into graph snapshot: %s", blob)
	}
	// Stable repeat read.
	snap2, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Revision != snap.Revision {
		t.Fatalf("revision changed without data change: %s -> %s", snap.Revision, snap2.Revision)
	}
	if len(snap2.Nodes) != len(snap.Nodes) || len(snap2.Edges) != len(snap.Edges) {
		t.Fatal("repeat snapshot differs")
	}
	// State-only change keeps names but advances revision.
	if err := es.SetNodeState(intent2, "done"); err != nil {
		t.Fatal(err)
	}
	snap3, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if snap3.Revision == snap.Revision {
		t.Fatal("revision did not change after state update")
	}
	// Delete a node; it disappears while unrelated isolated nodes remain.
	if err := es.SetNodeState(intent1, "deleted"); err != nil {
		t.Fatal(err)
	}
	snap4, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap4.Totals.ByState["deleted"]; !ok || snap4.Totals.ByState["deleted"] < 1 {
		t.Fatalf("deleted state not counted: %+v", snap4.Totals.ByState)
	}
	// Permission filter hides the asset and every relation touching it, without
	// marking a broken-reference failure.
	filtered, err := es.TaskGraphSnapshot(ctx, task.ID, GraphReadOptions{AllowedAssetIDs: map[int64]bool{rootID: true, subID: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range filtered.Nodes {
		if n.ID == fmt.Sprintf("asset:%d", serviceID) || n.ID == fmt.Sprintf("asset:%d", endpointID) {
			t.Fatalf("filtered asset leaked: %s", n.ID)
		}
	}
	for _, e := range filtered.Edges {
		if strings.Contains(e.From, fmt.Sprintf("asset:%d", serviceID)) || strings.Contains(e.To, fmt.Sprintf("asset:%d", serviceID)) {
			t.Fatalf("edge touching filtered asset leaked: %+v", e)
		}
	}
}

func TestTaskGraphSnapshotLargeFullSet(t *testing.T) {
	if testing.Short() {
		t.Skip("large snapshot fixture")
	}
	ctx := context.Background()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// 301 tasks: only the oldest task's graph belongs in the snapshot.
	target, err := d.CreateTaskWithOptions("oldest", "full graph", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	others := make([]int64, 0, 300)
	for i := 0; i < 300; i++ {
		task, err := d.CreateTaskWithOptions(fmt.Sprintf("other %d", i), "other", TaskCreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		others = append(others, task.ID)
	}
	t.Cleanup(func() {
		_ = d.DeleteTask(target.ID)
		for _, id := range others {
			_ = d.DeleteTask(id)
		}
	})
	// 1,200 facts and 5,001 distinct directed/multi-relation edges.
	const factCount, edgeCount = 1200, 5001
	ids := make([]int64, 0, factCount)
	for i := 0; i < factCount; i++ {
		var id int64
		if err := d.QueryRowContext(ctx, `INSERT INTO exploration_nodes(exploration_id, kind, payload, summary, summary_status, priority, state, origin)
			VALUES ($1,'fact',$2,$3,'current',1,'confirmed','worker') RETURNING id`,
			target.ExplorationID, fmt.Sprintf(`{"summary":"fact %d"}`, i), fmt.Sprintf("fact %d", i)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	type expectedEdge struct {
		from, to int64
		rel      string
		dir      string
	}
	rels := []string{"derived_from", "yields", "spawns", "proves", "covers"}
	expected := make([]expectedEdge, 0, edgeCount)
	seen := map[string]bool{}
	for k := 0; len(expected) < edgeCount; k++ {
		from := ids[k%factCount]
		to := ids[(k*7+13)%factCount]
		if from == to {
			continue
		}
		rel := rels[(k/7)%len(rels)]
		key := fmt.Sprintf("%d:%s:%d", from, rel, to)
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, err := d.ExecContext(ctx, `INSERT INTO exploration_edges(exploration_id, src_id, rel, dst_id) VALUES ($1,$2,$3,$4)`,
			target.ExplorationID, from, rel, to); err != nil {
			t.Fatal(err)
		}
		expected = append(expected, expectedEdge{from: from, to: to, rel: rel, dir: "forward"})
	}
	snap, err := d.Exploration(target.ExplorationID).TaskGraphSnapshot(ctx, target.ID, GraphReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gotEdges := map[string]int{}
	for _, e := range snap.Edges {
		gotEdges[e.From+"|"+e.To+"|"+e.Kind+"|"+e.Direction]++
	}
	for _, e := range expected {
		key := fmt.Sprintf("exploration:%d|exploration:%d|%s|%s", e.from, e.to, e.rel, e.dir)
		gotEdges[key]--
		if gotEdges[key] < 0 {
			t.Fatalf("missing/extra expected edge %s", key)
		}
	}
	extra := 0
	for _, n := range gotEdges {
		if n != 0 {
			extra += n
		}
	}
	if extra != 0 {
		t.Fatalf("edge multiset mismatch: %d unmatched", extra)
	}
	factSeen := 0
	for _, n := range snap.Nodes {
		if strings.HasPrefix(n.ID, "exploration:") {
			factSeen++
		}
	}
	// 1200 facts + the origin fact created with the task.
	if factSeen != factCount+1 {
		t.Fatalf("node set count=%d want %d", factSeen, factCount+1)
	}
	for i := 0; i < factCount; i += 97 {
		found := false
		want := fmt.Sprintf("exploration:%d", ids[i])
		for _, n := range snap.Nodes {
			if n.ID == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("oldest fact node %s omitted", want)
		}
	}
	if snap.Totals.Edges != edgeCount {
		t.Fatalf("edge total=%d want %d", snap.Totals.Edges, edgeCount)
	}
}

func int64Ptr(v int64) *int64 { return &v }
