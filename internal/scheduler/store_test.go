package scheduler

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type harness struct {
	testing *testing.T
	store   *Store
	path    string
	now     time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		testing: t, path: filepath.Join(t.TempDir(), "tasks.db"),
		now: time.Date(2026, 12, 4, 9, 0, 0, 0, time.FixedZone("HKT", 8*3600)),
	}
	h.open()
	t.Cleanup(func() { _ = h.store.Close() })
	return h
}

func (h *harness) open() {
	h.testing.Helper()
	store, err := open(h.path, func() time.Time { return h.now }, true)
	if err != nil {
		h.testing.Fatal(err)
	}
	h.store = store
	if err := store.Recover(); err != nil {
		h.testing.Fatal(err)
	}
}

func (h *harness) run(command Command) {
	h.testing.Helper()
	if err := h.store.Execute(command); err != nil {
		h.testing.Fatal(command.Action, err)
	}
}

func (h *harness) reject(command Command) {
	h.testing.Helper()
	if err := h.store.Execute(command); err == nil {
		h.testing.Fatal("expected error", command)
	}
}

func (h *harness) home() Snapshot {
	h.testing.Helper()
	snapshot, err := h.store.Home()
	if err != nil {
		h.testing.Fatal(err)
	}
	return snapshot
}

func (h *harness) poll() []Notice {
	h.testing.Helper()
	notices, err := h.store.Poll()
	if err != nil {
		h.testing.Fatal(err)
	}
	return notices
}

func TestTodayAcrossDatesAndRecommendationOrder(t *testing.T) {
	h := newHarness(t)
	h.run(Command{Action: "create", Title: "跨日", Start: "2026-12-04", End: "2026-12-06"})
	h.run(Command{Action: "create", Title: "逾期", Start: "2026-12-03", End: "2026-12-03"})
	h.run(Command{Action: "create", Title: "紧急", Start: "2026-12-04", End: "2026-12-06", Urgent: true})
	h.run(Command{Action: "create", Title: "今天截止", Start: "2026-12-04", End: "2026-12-04"})
	h.run(Command{Action: "create", Title: "明天做", ParentID: 1, Start: "2026-12-05"})
	h.run(Command{Action: "create", Title: "继承日期", ParentID: 1})
	h.reject(Command{Action: "create", Title: "越界", ParentID: 1, Start: "2026-12-07"})
	h.reject(Command{Action: "complete", ID: 1})
	h.reject(Command{Action: "start", ID: 5})
	if got := h.home().Suggestions; !reflect.DeepEqual(got, []int64{3, 2, 4, 1, 6}) {
		t.Fatalf("recommendations today: %v", got)
	}
	h.now = h.now.AddDate(0, 0, 1)
	if got := h.home().Suggestions; !reflect.DeepEqual(got, []int64{3, 2, 4, 5, 1, 6}) {
		t.Fatalf("recommendations tomorrow: %v", got)
	}
}

func TestSwitchIsAtomicAndRecoveryPreservesNotes(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"大任务", "插单"} {
		h.run(Command{Action: "create", Title: name, Start: day(h.now), End: day(h.now)})
	}
	h.run(Command{Action: "start", ID: 1})
	note := "从第四页开始"
	h.reject(Command{Action: "start", ID: 999, ActiveID: 1, Note: &note})
	if s := h.home(); s.ActiveID != 1 || s.Tasks[0].Status != Active || s.Tasks[0].Resume != "" {
		t.Fatalf("failed switch changed state: %+v", *s.Tasks[0])
	}
	h.run(Command{Action: "start", ID: 2, ActiveID: 1, Note: &note})
	h.reject(Command{Action: "start", ID: 1, ActiveID: 1})
	if s := h.home(); s.ActiveID != 2 || s.Tasks[0].Status != Paused || s.Tasks[0].Resume != note {
		t.Fatalf("switch did not preserve note: %+v", *s.Tasks[0])
	}
	h.run(Command{Action: "start", ID: 1, ActiveID: 2})
	_ = h.store.Close()
	h.open()
	if s := h.home(); s.ActiveID != 0 || s.Tasks[0].Status != Paused || s.Tasks[0].Resume != note {
		t.Fatalf("restart did not recover paused task: %+v", *s.Tasks[0])
	}
	var starts int
	err := h.store.db.QueryRow("SELECT COUNT(*) FROM activity WHERE kind = 'started'").Scan(&starts)
	if err != nil || starts != 3 {
		t.Fatalf("expected three persisted starts, got %d, %v", starts, err)
	}
}

func TestLegacyPriorityAndEdits(t *testing.T) {
	h := newHarness(t)
	// This is the JSON shape written by the release before priority was added.
	_, err := h.store.db.Exec("INSERT INTO scheduler_state (id, payload) VALUES (1, ?)", `{
		"NextID": 3,
		"Tasks": {
			"1": {"id":1,"title":"旧紧急任务","start":"2026-12-04","end":"2026-12-06","urgent":true,"status":"ready"},
			"2": {"id":2,"title":"旧普通任务","start":"2026-12-03","end":"2026-12-03","status":"ready"}
		}
	}`)
	if err != nil {
		t.Fatal(err)
	}
	today := day(h.now)
	h.run(Command{Action: "create", Title: "高优先级", Start: today, End: "2026-12-07", Priority: "high"})
	h.run(Command{Action: "create", Title: "低优先级", Start: today, End: today, Priority: PriorityP6})
	h.run(Command{Action: "create", Title: "普通任务", Start: today, End: today})
	h.run(Command{Action: "create", Title: "排期未到", Start: "2026-12-05", End: "2026-12-05", Priority: PriorityP0})
	snapshot := h.home()
	if snapshot.Tasks[0].Priority != PriorityP0 || snapshot.Tasks[1].Priority != PriorityP3 {
		t.Fatalf("legacy priorities were lost: %+v, %+v", snapshot.Tasks[0], snapshot.Tasks[1])
	}
	if want := []int64{1, 3, 2, 5, 4}; !reflect.DeepEqual(snapshot.Suggestions, want) {
		t.Fatalf("suggestions = %v, want %v", snapshot.Suggestions, want)
	}
	h.reject(Command{Action: "edit", ID: 4, Title: "低优先级", Start: today, End: today, Priority: "invalid"})
	h.run(Command{Action: "edit", ID: 4, Title: "现在优先", Start: today, End: today, Priority: PriorityP0})
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	h.open()
	if got, want := h.home().Suggestions, []int64{4, 1, 3, 2, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("suggestions after reopen = %v, want %v", got, want)
	}
}

func TestSevenPrioritiesSortFromP0ToP6(t *testing.T) {
	h := newHarness(t)
	today := day(h.now)
	for _, priority := range []Priority{PriorityP6, PriorityP4, PriorityP2, "P0", PriorityP5, PriorityP1, PriorityP3} {
		h.run(Command{Action: "create", Title: string(priority), Start: today, End: today, Priority: priority})
	}
	h.reject(Command{Action: "create", Title: "超出范围", Start: today, End: today, Priority: "p7"})
	snapshot := h.home()
	if want := []int64{4, 6, 3, 7, 2, 5, 1}; !reflect.DeepEqual(snapshot.Suggestions, want) {
		t.Fatalf("priority order = %v, want %v", snapshot.Suggestions, want)
	}
	if snapshot.Tasks[3].Priority != PriorityP0 {
		t.Fatalf("uppercase priority was not normalized: %q", snapshot.Tasks[3].Priority)
	}
}

func TestFollowUpsAfterReopenAndReschedule(t *testing.T) {
	h := newHarness(t)
	h.run(Command{Action: "create", Title: "跨日任务", Start: day(h.now), End: "2026-12-05"})
	for _, name := range []string{"审阅", "签字"} {
		h.run(Command{Action: "create", Title: name, ParentID: 1})
	}
	for _, id := range []int64{2, 3} {
		h.run(Command{Action: "wait", ID: id, Reason: "等回复", FollowUp: h.now.Add(time.Minute).UnixMilli()})
	}
	if got := h.home().Suggestions; !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("waiting child stopped parent: %v", got)
	}
	_ = h.store.Close()
	h.now = h.now.Add(time.Minute)
	h.open()
	if notices := h.poll(); len(notices) != 1 || notices[0].Body != "有 2 项任务到了跟进时间" || notices[0].View != "waiting" {
		t.Fatalf("catch-up not grouped: %+v", notices)
	}
	if got := h.home().DueFollowUps; !reflect.DeepEqual(got, []int64{2, 3}) {
		t.Fatalf("due follow-ups after poll: %v", got)
	}
	_ = h.store.Close()
	h.open()
	if notices := h.poll(); len(notices) != 0 {
		t.Fatalf("duplicated notification after reopen: %+v", notices)
	}
	h.run(Command{Action: "unblock", ID: 2})
	h.run(Command{Action: "snooze", ID: 3, FollowUp: h.now.Add(time.Minute).UnixMilli()})
	if got := h.home().DueFollowUps; len(got) != 0 {
		t.Fatalf("handled follow-ups still due: %v", got)
	}
	h.now = h.now.Add(time.Minute)
	if notices := h.poll(); len(notices) != 1 || notices[0].Body != "签字" {
		t.Fatalf("rescheduled follow-up: %+v", notices)
	}
	if snapshot := h.home(); snapshot.ActiveID != 0 || snapshot.Tasks[2].Status != Waiting {
		t.Fatal("follow-up should stay visible until handled")
	}
}

func TestFocusThroughSwitchSuspendAndBreak(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"一", "二"} {
		h.run(Command{Action: "create", Title: name, Start: day(h.now), End: day(h.now)})
	}
	h.run(Command{Action: "settings", Settings: Settings{Focus: 1, Break: 1}})
	h.run(Command{Action: "start", ID: 1})
	step := func(count int) []Notice {
		var notices []Notice
		for range count {
			h.now = h.now.Add(time.Second)
			notices = append(notices, h.poll()...)
		}
		return notices
	}
	step(25)
	h.run(Command{Action: "start", ID: 2, ActiveID: 1})
	h.store.SetSuspended(true)
	h.now = h.now.Add(8 * time.Hour)
	h.store.SetSuspended(false)
	if s := h.home(); s.Clock.FocusMS != 25_000 {
		t.Fatalf("sleep counted as focus: %d", s.Clock.FocusMS)
	}
	if notices := step(35); len(notices) != 1 || notices[0].Title != "该休息了" {
		t.Fatalf("focus did not continue across switch: %+v", notices)
	}
	h.run(Command{Action: "later"})
	if c := h.home().Clock; c.GoalMS-c.FocusMS != 600_000 {
		t.Fatalf("expected ten more active minutes: %+v", c)
	}
	h.run(Command{Action: "break", ActiveID: 2})
	h.reject(Command{Action: "start", ID: 1})
	h.now = h.now.Add(time.Minute)
	if notices := h.poll(); len(notices) != 1 || notices[0].Title != "休息结束" {
		t.Fatalf("missing break completion: %+v", notices)
	}
	if s := h.home(); s.ActiveID != 0 || s.Tasks[1].Status != Paused {
		t.Fatal("break should wait for confirmation")
	}
	h.run(Command{Action: "return"})
	if s := h.home(); s.ActiveID != 2 || s.Clock.FocusMS != 0 {
		t.Fatal("return did not resume task and restart cycle")
	}
}
