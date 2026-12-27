package db

import (
	"errors"
	"sync"
	"testing"
)

func TestAddIntentCheckedConcurrentDuplicate(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTaskWithOptions("main agent dedup", "find the flag", TaskCreateOptions{CTFName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	es := d.Exploration(task.ExplorationID)
	payload := map[string]any{"summary": "Inspect the supplied archive", "goal_id": int64(1), "direction_key": "archive-inspection"}
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			_, results[index] = es.AddIntentChecked(payload, 5, nil, "mainagent")
		}(i)
	}
	close(start)
	wg.Wait()
	success, duplicate := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrActiveIntentDuplicate):
			duplicate++
		default:
			t.Fatalf("unexpected insert error: %v", err)
		}
	}
	if success != 1 || duplicate != 1 {
		t.Fatalf("success=%d duplicate=%d", success, duplicate)
	}
	var count int
	if err := d.QueryRow(`SELECT count(*) FROM exploration_nodes WHERE exploration_id=$1 AND kind='intent' AND state='open'`, task.ExplorationID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("active intents=%d, want 1", count)
	}
	rows, err := es.ListActiveIntents(1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("active intents: %v, %v", rows, err)
	}
	if err := es.SetNodeState(rows[0].ID, "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := es.AddIntentChecked(payload, 5, nil, "mainagent"); err != nil {
		t.Fatalf("completed direction should be retryable: %v", err)
	}
	otherGoal := map[string]any{"summary": "Inspect the supplied archive", "goal_id": int64(2), "direction_key": "archive-inspection"}
	if _, err := es.AddIntentChecked(otherGoal, 5, nil, "mainagent"); err != nil {
		t.Fatalf("separate goal should be allowed: %v", err)
	}
}
