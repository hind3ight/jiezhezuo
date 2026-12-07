package scheduler

import (
	"sort"
	"time"
)

type recovery struct {
	ReadyAt int64 `json:"readyAt,omitempty"`
	Notify  bool  `json:"notify,omitempty"`
}

const resumeNoticeCooldown = 5 * time.Minute

func (s *state) blockedForResume(t *Task) bool {
	parent := s.Tasks[t.ParentID]
	return t.onHold() || (s.agentEnabled && t.hasPendingAgent()) || (parent != nil && parent.onHold())
}

func (s *state) blockedTasks() map[int64]bool {
	blocked := make(map[int64]bool)
	for id, task := range s.Tasks {
		if task.Status != Done && s.blockedForResume(task) {
			blocked[id] = true
		}
	}
	return blocked
}

func (s *state) trackRecovery(blockedBefore map[int64]bool, now time.Time) ([]event, bool) {
	var log []event
	dirty := false
	for _, task := range s.Tasks {
		if task.Status == Active || task.Status == Done || s.blockedForResume(task) {
			if task.Recovery != nil {
				task.Recovery = nil
				dirty = true
			}
			continue
		}
		if blockedBefore[task.ID] && task.Recovery == nil {
			task.Recovery = &recovery{}
			dirty = true
		}
		if task.Recovery == nil || task.Recovery.ReadyAt != 0 || !s.canStart(task, day(now)) {
			continue
		}
		task.Recovery.ReadyAt = now.UnixMilli()
		log = append(log, event{TaskID: task.ID, Kind: "resume_ready"})
		if task.Priority.rank() >= PriorityP1.rank() {
			if s.ActiveID == 0 {
				task.Recovery.Notify = true
			} else {
				log = append(log, event{TaskID: task.ID, Kind: "resume_notice_suppressed", Reason: "focus"})
			}
		}
		dirty = true
	}
	return log, dirty
}

func (s *state) resumeNotices(now time.Time) ([]Notice, []event) {
	var pending []*Task
	for _, task := range s.Tasks {
		if task.Recovery != nil && task.Recovery.Notify && s.canStart(task, day(now)) {
			pending = append(pending, task)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		a, b := pending[i], pending[j]
		if a.Priority != b.Priority {
			return a.Priority.rank() > b.Priority.rank()
		}
		if a.Recovery.ReadyAt != b.Recovery.ReadyAt {
			return a.Recovery.ReadyAt < b.Recovery.ReadyAt
		}
		return a.ID < b.ID
	})
	var notices []Notice
	var log []event
	stamp := now.UnixMilli()
	for _, task := range pending {
		if s.ActiveID == 0 && task.Priority.rank() >= PriorityP1.rank() &&
			s.LastResumeNoticeAt != 0 && stamp >= s.LastResumeNoticeAt && stamp-s.LastResumeNoticeAt < resumeNoticeCooldown.Milliseconds() {
			continue
		}
		task.Recovery.Notify = false
		entry := event{TaskID: task.ID, Kind: "resume_notice_suppressed"}
		switch {
		case task.Priority.rank() < PriorityP1.rank():
			entry.Reason = "priority"
		case s.ActiveID != 0:
			entry.Reason = "focus"
		default:
			entry.Kind = "resume_notice_requested"
			s.LastResumeNoticeAt = stamp
			notices = append(notices, Notice{Title: "任务可以继续", Body: task.Title, View: "queue"})
		}
		log = append(log, entry)
	}
	return notices, log
}
