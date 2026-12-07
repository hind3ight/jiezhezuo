package scheduler

import (
	"errors"
	"sort"
	"strings"
	"time"
)

const (
	Ready   = "ready"
	Active  = "active"
	Paused  = "paused"
	Waiting = "waiting"
	Blocked = "blocked"
	Done    = "done"
)

type Priority string

const (
	PriorityP0 Priority = "p0"
	PriorityP1 Priority = "p1"
	PriorityP2 Priority = "p2"
	PriorityP3 Priority = "p3"
	PriorityP4 Priority = "p4"
	PriorityP5 Priority = "p5"
	PriorityP6 Priority = "p6"
)

func (p Priority) rank() int {
	if len(p) == 2 && p[0] == 'p' && p[1] >= '0' && p[1] <= '6' {
		return int('7' - p[1])
	}
	return 0
}

func normalizePriority(p Priority, urgent bool) Priority {
	p = Priority(strings.ToLower(strings.TrimSpace(string(p))))
	switch p {
	case "":
		if urgent {
			return PriorityP0
		}
		return PriorityP3
	case "urgent":
		return PriorityP0
	case "high":
		return PriorityP1
	case "normal":
		return PriorityP3
	case "low":
		return PriorityP6
	default:
		return p
	}
}

type Task struct {
	ID            int64          `json:"id"`
	ParentID      int64          `json:"parentId"`
	Title         string         `json:"title"`
	Description   string         `json:"description,omitempty"`
	Start         string         `json:"start"`
	End           string         `json:"end"`
	Priority      Priority       `json:"priority"`
	Urgent        bool           `json:"urgent"` // Kept for compatibility with older data and clients.
	Status        string         `json:"status"`
	Resume        string         `json:"resume"`
	PausedAt      int64          `json:"pausedAt"`
	InterruptedBy *Interruption  `json:"interruptedBy,omitempty"`
	Reason        string         `json:"reason"`
	FollowUp      int64          `json:"followUp"`
	Notified      bool           `json:"notified"`
	Outcome       string         `json:"outcome"`
	Link          string         `json:"link"`
	CompletedAt   int64          `json:"completedAt"`
	Agents        []AgentRun     `json:"agents,omitempty"`
	Recovery      *recovery      `json:"recovery,omitempty"`
	HasProgress   bool           `json:"hasProgress,omitempty"`
	ChildProgress *ChildProgress `json:"childProgress,omitempty"`
	Tags          []TaskTag      `json:"tags,omitempty"`
}

type TaskTag struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type Interruption struct {
	TaskID int64  `json:"taskId"`
	Title  string `json:"title"`
}

type Settings struct {
	Focus          int  `json:"focus"`
	Break          int  `json:"break"`
	WidgetOpacity  int  `json:"widgetOpacity"`
	HideAIProgress bool `json:"hideAIProgress"`
}

const (
	MinWidgetOpacity     = 30
	MaxWidgetOpacity     = 100
	DefaultWidgetOpacity = 85
)

type Clock struct {
	FocusMS    int64 `json:"focusMS"`
	GoalMS     int64 `json:"goalMS"`
	BreakMS    int64 `json:"breakMS"`
	BreakUntil int64 `json:"breakUntil"`
	BreakDone  bool  `json:"breakDone"`
	ReturnID   int64 `json:"returnId"`
	Prompted   bool  `json:"prompted"`
}

type state struct {
	agentEnabled       bool
	Tasks              map[int64]*Task
	NextID             int64
	NextAgentID        int64
	ActiveID           int64
	Settings           Settings
	Clock              Clock
	LastResumeNoticeAt int64
	ProgressBackfilled bool
}

type Snapshot struct {
	AgentEnabled  bool     `json:"agentEnabled"`
	Today         string   `json:"today"`
	Now           int64    `json:"now"`
	Tasks         []*Task  `json:"tasks"`
	Suggestions   []int64  `json:"suggestions"`
	ReadyToResume []int64  `json:"readyToResume"`
	DueFollowUps  []int64  `json:"dueFollowUps"`
	ActiveID      int64    `json:"activeId"`
	Settings      Settings `json:"settings"`
	Clock         Clock    `json:"clock"`
	Queue         Queue    `json:"queue"`
}

type Command struct {
	Action          string     `json:"action"`
	ID              int64      `json:"id"`
	ActiveID        int64      `json:"activeId"`
	ParentID        int64      `json:"parentId"`
	Title           string     `json:"title"`
	Description     *string    `json:"description"`
	Start           string     `json:"start"`
	End             string     `json:"end"`
	Urgent          bool       `json:"urgent"`
	Priority        Priority   `json:"priority"`
	Note            *string    `json:"note"`
	Reason          string     `json:"reason"`
	FollowUp        int64      `json:"followUp"`
	Outcome         *string    `json:"outcome"`
	Link            *string    `json:"link"`
	Settings        Settings   `json:"settings"`
	HideAIProgress  *bool      `json:"hideAIProgress"`
	Agent           AgentRun   `json:"agent"`
	IncludeChildren bool       `json:"includeChildren"`
	Tags            *[]TaskTag `json:"tags"`
}

type event struct {
	TaskID int64  `json:"taskId"`
	Kind   string `json:"kind"`
	Note   string `json:"note,omitempty"`
	Reason string `json:"reason,omitempty"`
	Until  int64  `json:"until,omitempty"`
	Link   string `json:"link,omitempty"`
}

type Notice struct {
	Title string
	Body  string
	View  string
}

func newState() *state {
	return &state{Tasks: make(map[int64]*Task), NextID: 1, NextAgentID: 1,
		Settings: Settings{Focus: 50, Break: 10, WidgetOpacity: DefaultWidgetOpacity}}
}

func day(now time.Time) string { return now.Format(time.DateOnly) }

func (s *state) window(t *Task) (string, string) {
	if t.ParentID != 0 && t.Start == "" {
		parent := s.Tasks[t.ParentID]
		return parent.Start, parent.End
	}
	return t.Start, t.End
}

func (s *state) canStart(t *Task, today string) bool {
	if t == nil || (t.Status != Ready && t.Status != Paused) || (s.agentEnabled && t.hasPendingAgent()) {
		return false
	}
	start, _ := s.window(t)
	if start > today {
		return false
	}
	return t.ParentID == 0 || !s.Tasks[t.ParentID].onHold()
}

func (s *state) snapshot(now time.Time) Snapshot {
	today := day(now)
	groups := s.childProgress()
	result := Snapshot{
		AgentEnabled: s.agentEnabled,
		Today:        today, Now: now.UnixMilli(), ActiveID: s.ActiveID, Settings: s.Settings,
		Clock: s.Clock, Tasks: make([]*Task, 0, len(s.Tasks)), Suggestions: []int64{}, DueFollowUps: []int64{},
		ReadyToResume: []int64{},
		Queue:         Queue{Running: []int64{}, Blocked: []int64{}, Review: []int64{}, Waiting: []int64{}},
	}
	for _, t := range s.Tasks {
		visible := t
		if groups[t.ID] != nil || (!s.agentEnabled && len(t.Agents) > 0) {
			copy := *t
			copy.ChildProgress = groups[t.ID]
			if !s.agentEnabled {
				copy.Agents = nil
			}
			visible = &copy
		}
		result.Tasks = append(result.Tasks, visible)
		if s.canStart(t, today) {
			result.Suggestions = append(result.Suggestions, t.ID)
		}
	}
	sort.Slice(result.Tasks, func(i, j int) bool { return result.Tasks[i].ID < result.Tasks[j].ID })
	for _, t := range result.Tasks {
		if t.followUpDue(result.Now) {
			result.DueFollowUps = append(result.DueFollowUps, t.ID)
		}
		if t.Status == Done {
			continue
		}
		if t.Status == Active || t.hasAgentStatus(AgentRunning) {
			result.Queue.Running = append(result.Queue.Running, t.ID)
		}
		if t.Status == Waiting {
			result.Queue.Waiting = append(result.Queue.Waiting, t.ID)
		}
		if t.Status == Blocked || (s.agentEnabled && t.hasAgentStatus(AgentBlocked)) {
			result.Queue.Blocked = append(result.Queue.Blocked, t.ID)
		}
		if t.hasAgentStatus(AgentReview) {
			result.Queue.Review = append(result.Queue.Review, t.ID)
		}
	}
	for _, ids := range [][]int64{result.Queue.Running, result.Queue.Waiting, result.Queue.Blocked, result.Queue.Review} {
		sort.SliceStable(ids, func(i, j int) bool {
			a, b := s.Tasks[ids[i]], s.Tasks[ids[j]]
			if a.Priority != b.Priority {
				return a.Priority.rank() > b.Priority.rank()
			}
			if a.FollowUp != b.FollowUp {
				return a.FollowUp > 0 && (b.FollowUp == 0 || a.FollowUp < b.FollowUp)
			}
			return false
		})
	}
	sort.Slice(result.Suggestions, func(i, j int) bool {
		a, b := s.Tasks[result.Suggestions[i]], s.Tasks[result.Suggestions[j]]
		if a.Priority != b.Priority {
			return a.Priority.rank() > b.Priority.rank()
		}
		_, endA := s.window(a)
		_, endB := s.window(b)
		overdueA, overdueB := endA != "" && endA < today, endB != "" && endB < today
		if overdueA != overdueB {
			return overdueA
		}
		if (endA == today) != (endB == today) {
			return endA == today
		}
		if (a.Status == Paused) != (b.Status == Paused) {
			return a.Status == Paused
		}
		if a.Status == Paused && a.PausedAt != b.PausedAt {
			return a.PausedAt > b.PausedAt
		}
		if endA != endB {
			return endB == "" || (endA != "" && endA < endB)
		}
		return a.ID < b.ID
	})
	for _, id := range result.Suggestions {
		if recovery := s.Tasks[id].Recovery; recovery != nil && recovery.ReadyAt != 0 {
			result.ReadyToResume = append(result.ReadyToResume, id)
		}
	}
	return result
}

func (t *Task) followUpDue(now int64) bool {
	return t.onHold() && t.FollowUp > 0 && t.FollowUp <= now
}

func (t *Task) onHold() bool { return t.Status == Waiting || t.Status == Blocked }

func (s *state) setPlan(t *Task, c Command) error {
	title := strings.TrimSpace(c.Title)
	if title == "" || len([]rune(title)) > 160 {
		return errors.New("请输入 1 至 160 个字的任务标题")
	}
	if c.Description != nil && len([]rune(*c.Description)) > 2000 {
		return errors.New("任务说明最多 2000 字")
	}
	priority := normalizePriority(c.Priority, c.Urgent)
	if priority.rank() == 0 {
		return errors.New("请选择有效的任务优先级")
	}
	if t.ParentID == 0 {
		if c.Start == "" {
			c.Start = c.End
		}
		if c.End == "" {
			c.End = c.Start
		}
		if c.Start != "" && (!validDay(c.Start) || !validDay(c.End) || c.Start > c.End) {
			return errors.New("请选择有效的开始和截止日期")
		}
		for _, child := range s.Tasks {
			if c.Start != "" && child.ParentID == t.ID && child.Start != "" && (child.Start < c.Start || child.Start > c.End) {
				return errors.New("请先调整超出新日期范围的子任务")
			}
		}
	} else {
		parent := s.Tasks[t.ParentID]
		if parent == nil || parent.ParentID != 0 || (parent.Status == Done && c.Action == "create") {
			return errors.New("请选择一个尚未完成的大任务")
		}
		if c.Start != "" && (!validDay(c.Start) || (parent.Start != "" && (c.Start < parent.Start || c.Start > parent.End))) {
			return errors.New("子任务日期须在大任务的日期范围内")
		}
		c.End = c.Start
	}
	if c.Tags != nil {
		tags, err := validateTags(*c.Tags)
		if err != nil {
			return err
		}
		t.Tags = tags
	}
	t.Title, t.Start, t.End = title, c.Start, c.End
	if c.Description != nil {
		t.Description = strings.TrimSpace(*c.Description)
	}
	t.Priority, t.Urgent = priority, priority == PriorityP0
	return nil
}

func validDay(value string) bool {
	t, err := time.Parse(time.DateOnly, value)
	return err == nil && t.Year() > 0 && t.Format(time.DateOnly) == value
}

func (s *state) pause(t *Task, note *string, now int64) event {
	if note != nil {
		t.Resume = strings.TrimSpace(*note)
	}
	t.Status, t.PausedAt, s.ActiveID = Paused, now, 0
	t.InterruptedBy = nil
	return event{TaskID: t.ID, Kind: "paused", Note: t.Resume}
}

func (s *state) start(t *Task, now time.Time) (event, error) {
	if !s.canStart(t, day(now)) {
		return event{}, errors.New("这项任务当前无法开始")
	}
	t.Status, s.ActiveID = Active, t.ID
	t.InterruptedBy = nil
	s.recordProgress(t)
	return event{TaskID: t.ID, Kind: "started"}, nil
}

func (s *state) goal() int64 {
	if s.Clock.GoalMS != 0 {
		return s.Clock.GoalMS
	}
	return int64(s.Settings.Focus) * 60_000
}
