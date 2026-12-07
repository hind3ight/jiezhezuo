package scheduler

import (
	"reflect"
	"testing"
	"time"
)

func TestResumeNoticeRepeatsAfterNewBlockAndRespectsCooldown(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"一", "二"} {
		h.run(Command{Action: "create", Title: name, Start: "2026-12-04", End: "2026-12-04", Priority: PriorityP1})
	}
	cycle := func(id int64) {
		h.run(Command{Action: "wait", ID: id, Reason: "等回复"})
		h.run(Command{Action: "unblock", ID: id})
	}
	checkNotice := func(title string) {
		t.Helper()
		if got := h.poll(); len(got) != 1 || got[0].Title != "任务可以继续" || got[0].Body != title {
			t.Fatalf("通知应为 %s，得到 %+v", title, got)
		}
	}
	cycle(1)
	checkNotice("一")
	cycle(2)
	if got := h.poll(); len(got) != 0 {
		t.Fatalf("冷却中弹出通知：%+v", got)
	}
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	h.open()
	if snapshot := h.home(); snapshot.ActiveID != 0 || !reflect.DeepEqual(snapshot.ReadyToResume, []int64{1, 2}) {
		t.Fatalf("待继续列表或执行状态不正确：%+v", snapshot)
	}
	h.now = h.now.Add(5 * time.Minute)
	checkNotice("二")
	h.run(Command{Action: "start", ID: 1})
	if snapshot := h.home(); snapshot.ActiveID != 1 || !reflect.DeepEqual(snapshot.ReadyToResume, []int64{2}) {
		t.Fatalf("点继续后状态不正确：%+v", snapshot)
	}
	cycle(1)
	h.now = h.now.Add(5 * time.Minute)
	checkNotice("一")
	if got := h.poll(); len(got) != 0 {
		t.Fatalf("同一轮重复通知：%+v", got)
	}
}

func TestBlockedTaskRecoveryAndPriorityInterruption(t *testing.T) {
	h := newHarness(t)
	for _, priority := range []Priority{PriorityP3, PriorityP1, PriorityP1} {
		h.run(Command{Action: "create", Title: string(priority), Start: day(h.now), End: day(h.now), Priority: priority})
	}
	h.run(Command{Action: "start", ID: 1})
	note := "从第三页继续"
	h.run(Command{Action: "start", ID: 2, ActiveID: 1, Note: &note})
	prior := h.home().Tasks[0]
	if prior.Status != Paused || prior.Resume != note || prior.InterruptedBy == nil || prior.InterruptedBy.TaskID != 2 {
		t.Fatalf("missing interruption: %+v", prior)
	}
	h.run(Command{Action: "start", ID: 3, ActiveID: 2})
	if h.home().Tasks[1].InterruptedBy != nil {
		t.Fatal("equal priority switch recorded an interruption")
	}
	h.run(Command{Action: "block", ID: 3, Reason: "缺权限"})
	h.reject(Command{Action: "complete", ID: 3})
	h.run(Command{Action: "snooze", ID: 3, FollowUp: h.now.Add(time.Minute).UnixMilli()})
	h.now = h.now.Add(time.Minute)
	if snapshot := h.home(); !reflect.DeepEqual(snapshot.Queue.Blocked, []int64{3}) ||
		!reflect.DeepEqual(snapshot.DueFollowUps, []int64{3}) || snapshot.ActiveID != 0 {
		t.Fatalf("blocked task is not in follow-up queue: %+v", snapshot)
	}
	h.run(Command{Action: "unblock", ID: 3})
	if snapshot := h.home(); snapshot.ActiveID != 0 || !reflect.DeepEqual(snapshot.ReadyToResume, []int64{3}) {
		t.Fatalf("unblocked task should await manual resume: %+v", snapshot)
	}
	h.run(Command{Action: "start", ID: 1})
	if h.home().Tasks[0].InterruptedBy != nil {
		t.Fatal("resuming did not clear interruption")
	}
}

func TestRecoveryDuringFocusStaysVisibleWithoutToast(t *testing.T) {
	h := newHarness(t)
	h.run(Command{Action: "create", Title: "正在做", Start: "2026-12-04", End: "2026-12-04"})
	h.run(Command{Action: "create", Title: "等 Agent", Start: "2026-12-04", End: "2026-12-04", Priority: PriorityP0})
	h.run(Command{Action: "start", ID: 1})
	h.run(Command{Action: "agent_link", ID: 2, Agent: AgentRun{Name: "Agent", Step: "收集", Provider: "custom", SessionID: "step-1"}})
	if err := h.store.SignalAgent(AgentSignal{Provider: "custom", SessionID: "step-1", Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if snapshot := h.home(); len(snapshot.ReadyToResume) != 0 {
		t.Fatalf("待验收时不应进入待继续：%+v", snapshot.ReadyToResume)
	}
	h.poll()
	h.run(Command{Action: "agent_accept", ID: 2, Agent: AgentRun{ID: 1}})
	if snapshot := h.home(); snapshot.ActiveID != 1 || !reflect.DeepEqual(snapshot.ReadyToResume, []int64{2}) {
		t.Fatalf("验收后待继续状态不正确：%+v", snapshot)
	}
	h.run(Command{Action: "pause", ID: 1})
	if got := h.poll(); len(got) != 0 {
		t.Fatalf("专注期间发生的恢复事件补发了通知：%+v", got)
	}
	var count int
	if err := h.store.db.QueryRow("SELECT COUNT(*) FROM activity WHERE task_id = 2 AND kind = 'resume_notice_suppressed'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("静默记录数量为 %d，错误 %v", count, err)
	}
}
