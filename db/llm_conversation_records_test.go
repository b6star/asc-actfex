package db

import (
	"fmt"
	"testing"
	"time"
)

func TestDeleteSelectedLLMConversationRecords(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	if err := d.EnsureLLMRecordsTable(); err != nil {
		t.Fatal(err)
	}
	id := time.Now().UnixNano()
	selected := fmt.Sprintf("conv-%d", id)
	other := fmt.Sprintf("conv-%d", id+1)
	defer d.Exec(`DELETE FROM llm_records WHERE session_id IN ($1,$2)`, selected, other)
	for _, record := range []LLMRecord{
		{SessionID: selected, Status: "ok", RequestBody: "selected"},
		{SessionID: selected, Status: "ok", TaskID: "test-task", RequestBody: "task"},
		{SessionID: other, Status: "ok", RequestBody: "other"},
	} {
		if err := d.InsertLLMRecord(&record); err != nil {
			t.Fatal(err)
		}
	}
	list, total, err := d.ListLLMRecords("", "", "", selected, 0, 50)
	if err != nil || total != 1 || len(list) != 1 || list[0].TaskID != "" {
		t.Fatalf("exact chat filter: total=%d records=%+v err=%v", total, list, err)
	}
	conversations, err := d.LLMConversations()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, conversation := range conversations {
		if conversation.SessionID == selected && conversation.Count == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("selected chat missing from picker")
	}
	deleted, err := d.DeleteLLMConversationRecords(selected)
	if err != nil || deleted != 1 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
	var taskCount, otherCount int
	if err := d.QueryRow(`SELECT COUNT(*) FROM llm_records WHERE session_id=$1 AND task_id='test-task'`, selected).Scan(&taskCount); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM llm_records WHERE session_id=$1`, other).Scan(&otherCount); err != nil {
		t.Fatal(err)
	}
	if taskCount != 1 || otherCount != 1 {
		t.Fatalf("unselected records changed: task=%d other=%d", taskCount, otherCount)
	}
}
