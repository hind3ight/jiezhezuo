package scheduler

import "testing"

func TestParentProgressFollowsChildren(t *testing.T) {
	h := newHarness(t)
	h.run(Command{Action: "create", Title: "Project", Start: "2026-12-04", End: "2026-12-05"})
	h.run(Command{Action: "create", Title: "First", ParentID: 1})
	h.run(Command{Action: "create", Title: "Second", ParentID: 1})
	check := func(want ChildProgress, active int64, parentStatus string) {
		t.Helper()
		home := h.home()
		parent := home.Tasks[0]
		if parent.ChildProgress == nil || *parent.ChildProgress != want || home.ActiveID != active || parent.Status != parentStatus {
			t.Fatalf("summary = %+v, active = %d, parent = %s", parent.ChildProgress, home.ActiveID, parent.Status)
		}
	}
	check(ChildProgress{Status: "not_started", Total: 2}, 0, Ready)
	h.run(Command{Action: "start", ID: 1})
	h.run(Command{Action: "start", ID: 2, ActiveID: 1})
	check(ChildProgress{Status: "in_progress", ActiveChildID: 2, Total: 2}, 2, Paused)
	h.run(Command{Action: "pause", ID: 2})
	h.run(Command{Action: "wait", ID: 2, Reason: "Reply"})
	check(ChildProgress{Status: "started", Total: 2, Waiting: 1}, 0, Paused)
	h.run(Command{Action: "wait", ID: 3, Reason: "Reply"})
	check(ChildProgress{Status: "children_waiting", Total: 2, Waiting: 2}, 0, Paused)
	h.run(Command{Action: "unblock", ID: 3})
	h.run(Command{Action: "block", ID: 3, Reason: "Access"})
	check(ChildProgress{Status: "children_blocked", Total: 2, Waiting: 1, Blocked: 1}, 0, Paused)
	h.run(Command{Action: "block", ID: 1, Reason: "Parent access"})
	h.reject(Command{Action: "complete", ID: 3})
	h.run(Command{Action: "unblock", ID: 1})
	check(ChildProgress{Status: "children_blocked", Total: 2, Waiting: 1, Blocked: 1}, 0, Paused)
	for _, id := range []int64{2, 3} {
		h.run(Command{Action: "unblock", ID: id})
		h.run(Command{Action: "complete", ID: id})
	}
	check(ChildProgress{Status: "children_complete", Total: 2, Completed: 2}, 0, Paused)
	h.run(Command{Action: "complete", ID: 1})
	check(ChildProgress{Status: "children_complete", Total: 2, Completed: 2}, 0, Done)
}

func TestLegacyChildStartBackfillsParentProgress(t *testing.T) {
	h := newHarness(t)
	_, err := h.store.db.Exec(`
		INSERT INTO scheduler_state (id, payload) VALUES (1, '{"Tasks":{"1":{"id":1,"status":"ready"},"2":{"id":2,"parentId":1,"status":"paused"}},"NextID":3}');
		INSERT INTO activity (task_id, at_ms, kind, details) VALUES (2, 1, 'started', '{}');
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	h.open()
	if got := h.home().Tasks[0].ChildProgress; got == nil || got.Status != "started" {
		t.Fatalf("legacy parent summary = %+v", got)
	}
	h.run(Command{Action: "delete", ID: 2})
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	h.open()
	if parent := h.home().Tasks[0]; !parent.HasProgress || parent.ChildProgress != nil {
		t.Fatalf("parent progress after restart = %+v", parent)
	}
}
