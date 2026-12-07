package scheduler

import (
	"reflect"
	"testing"
	"time"
)

func TestDisabledAgentLinkDoesNotBlockManualWorkOrEraseAssociations(t *testing.T) {
	h := newHarness(t)
	for _, title := range []string{"手动完成", "保留关联"} {
		h.run(Command{Action: "create", Title: title, Start: "2026-12-04", End: "2026-12-04"})
	}
	for id, session := range []string{"first", "second"} {
		h.run(Command{Action: "agent_link", ID: int64(id + 1), Agent: AgentRun{Name: "Agent", Step: "检查", Provider: "custom", SessionID: session}})
	}
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	h.store, err = open(h.path, func() time.Time { return h.now }, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.SignalAgent(AgentSignal{Provider: "custom", SessionID: "second", Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	snapshot := h.home()
	if snapshot.AgentEnabled || len(snapshot.Tasks[1].Agents) != 0 || len(snapshot.Queue.Running) != 0 || len(h.poll()) != 0 {
		t.Fatalf("disabled Agent integration is visible: %+v", snapshot)
	}
	h.reject(Command{Action: "agent_unlink", ID: 2, Agent: AgentRun{ID: 2}})
	h.run(Command{Action: "start", ID: 1})
	h.run(Command{Action: "complete", ID: 1})
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	h.open()
	snapshot = h.home()
	if !snapshot.AgentEnabled || snapshot.Tasks[0].Status != Done || len(snapshot.Tasks[1].Agents) != 1 || snapshot.Tasks[1].Agents[0].Status != AgentRunning {
		t.Fatalf("stored association or manual completion changed unexpectedly: %+v", snapshot)
	}
}

func TestParallelAgentStepsAndPriorityQueue(t *testing.T) {
	h := newHarness(t)
	for _, p := range []Priority{PriorityP6, PriorityP0} {
		h.run(Command{Action: "create", Title: string(p), Start: day(h.now), End: day(h.now), Priority: p})
	}
	h.run(Command{Action: "wait", ID: 1, Reason: "等待外部回复"})
	first, err := h.store.ExecuteWithResult(Command{Action: "agent_link", ID: 2,
		Agent: AgentRun{Name: "前端", Step: "检查页面", Provider: "codex", SessionID: "front"}})
	if err != nil || first.AgentID == 0 {
		t.Fatalf("associate first agent: %+v, %v", first, err)
	}
	h.run(Command{Action: "agent_link", ID: 2,
		Agent: AgentRun{Name: "后端", Step: "检查 API", Provider: "claude", SessionID: "back"}})
	h.reject(Command{Action: "agent_link", ID: 1,
		Agent: AgentRun{Name: "前端", Step: "其他检查", Provider: "codex", SessionID: "front"}})
	signal := func(provider, session, turn, kind string) {
		t.Helper()
		if err := h.store.SignalAgent(AgentSignal{Provider: provider, SessionID: session, TurnID: turn, Event: kind}); err != nil {
			t.Fatal(err)
		}
	}
	signal("codex", "front", "turn-a", "PermissionRequest")
	if s := h.home(); !reflect.DeepEqual(s.Queue.Blocked, []int64{2}) || !reflect.DeepEqual(s.Queue.Waiting, []int64{1}) ||
		!reflect.DeepEqual(s.Queue.Running, []int64{2}) || len(s.DueFollowUps) != 0 {
		t.Fatalf("queue after waiting for permission: %+v", s.Queue)
	}
	signal("codex", "front", "turn-a", "PostToolUse")
	signal("codex", "front", "turn-a", "Stop")
	signal("codex", "front", "turn-a", "Stop")
	if notices := h.poll(); len(notices) != 1 || notices[0].View != "queue" {
		t.Fatalf("expected one review notice: %+v", notices)
	}
	signal("claude", "back", "", "Stop")
	h.reject(Command{Action: "complete", ID: 2})
	h.run(Command{Action: "agent_accept", ID: 2, Agent: AgentRun{ID: first.AgentID}})
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	h.open()
	s := h.home()
	if !reflect.DeepEqual(s.Queue.Review, []int64{2}) || s.Tasks[1].Agents[0].Status != AgentAccepted ||
		s.Tasks[1].Agents[1].Status != AgentReview || s.Tasks[1].Status == Done {
		t.Fatalf("acceptance should only advance one agent step: %+v", s.Tasks[1])
	}
}

func TestDeleteParentWithActiveChild(t *testing.T) {
	h := newHarness(t)
	h.run(Command{Action: "create", Title: "父任务", Start: day(h.now), End: day(h.now)})
	h.run(Command{Action: "create", Title: "子任务", ParentID: 1})
	h.run(Command{Action: "start", ID: 2})
	h.reject(Command{Action: "delete", ID: 1})
	if s := h.home(); s.ActiveID != 2 || len(s.Tasks) != 2 {
		t.Fatalf("rejected deletion modified state: %+v", s)
	}
	h.run(Command{Action: "delete", ID: 1, IncludeChildren: true})
	if s := h.home(); s.ActiveID != 0 || len(s.Tasks) != 0 || len(s.Queue.Running) != 0 {
		t.Fatalf("orphaned state after parent deletion: %+v", s)
	}
}
