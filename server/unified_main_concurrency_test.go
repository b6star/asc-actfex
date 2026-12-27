package server

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

func TestHumanTurnPreemptsAutomaticReviewWithoutBlockingWorkerEvent(t *testing.T) {
	e := &Engine{}
	const taskID = "main-review-overlap"
	decision := e.decisionLock(taskID)
	reviewCtx, cancel := context.WithCancelCause(context.Background())
	decision.Lock() // automatic review owns the task decision lane
	e.setReviewCancel(taskID, cancel)
	workerDone := make(chan struct{})
	go close(workerDone) // worker completion does not acquire that lane
	chatAcquired := make(chan bool, 1)
	go func() {
		interrupted := e.InterruptReview(taskID)
		decision.Lock()
		chatAcquired <- interrupted
		decision.Unlock()
	}()
	select {
	case <-workerDone:
	case <-time.After(time.Second):
		t.Fatal("worker completion waited for main decision")
	}
	select {
	case <-reviewCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("human turn did not interrupt the automatic review")
	}
	decision.Unlock()
	select {
	case interrupted := <-chatAcquired:
		if !interrupted {
			t.Fatal("review interruption was not reported")
		}
	case <-time.After(time.Second):
		t.Fatal("human turn could not acquire the decision lane")
	}
}

func TestWorkerCompletionBypassesQuietMode(t *testing.T) {
	e := &Engine{}
	task := &Task{PlanQuietMode: true}
	task.NotifyDone(42)
	triggers := task.drainTriggers()
	if len(triggers) != 1 || triggers[0].IntentID != 42 {
		t.Fatalf("worker completion trigger lost: %+v", triggers)
	}
	if e.quietSkipRound("edge", task, triggers) {
		t.Fatal("worker completion was hidden by quiet mode")
	}
}

func TestOneWorkerLimitPersistsAndGatesClaims(t *testing.T) {
	skipWithoutDSN(t)
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	row, err := pg.CreateTaskWithOptions("worker limit", "find the flag", db.TaskCreateOptions{CTFName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteTask(row.ID) })
	e := &Engine{m: &Manager{pg: pg}}
	if err := e.SetTaskWorkerLimit(row.ID, 1); err != nil {
		t.Fatal(err)
	}
	if limit, err := pg.TaskWorkerLimit(row.ID); err != nil || limit != 1 {
		t.Fatalf("persisted limit=%d err=%v", limit, err)
	}
	id := strconv.FormatInt(row.ID, 10)
	if !e.reserveWorker(id) {
		t.Fatal("first worker was denied")
	}
	if e.reserveWorker(id) {
		t.Fatal("second worker bypassed task cap")
	}
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
		return nil, &agent.Worker{}
	})
	if err := e.runDetachedIntent(context.Background(), &Task{ID: id}, 999, "request", "message", "message"); err == nil || !strings.Contains(err.Error(), "worker limit reached") {
		t.Fatalf("detached worker bypassed task cap: %v", err)
	}
	e.releaseWorker(id)
	if !e.reserveWorker(id) {
		t.Fatal("slot was not returned")
	}
	e.releaseWorker(id)
	e2 := &Engine{m: &Manager{pg: pg}}
	if !e2.reserveWorker(id) || e2.reserveWorker(id) {
		t.Fatal("persisted limit was not loaded after restart")
	}
	e2.releaseWorker(id)
}
