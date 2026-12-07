package scheduler

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

func (s *state) apply(c Command, now time.Time) ([]event, error) {
	if c.Note != nil && len([]rune(*c.Note)) > 500 {
		return nil, errors.New("续做备注最多 500 字")
	}
	stamp := now.UnixMilli()
	current := s.Tasks[s.ActiveID]
	task := s.Tasks[c.ID]
	var log []event
	switch c.Action {
	case "agent_link", "agent_update", "agent_accept", "agent_unlink":
		if !s.agentEnabled {
			return nil, errors.New("AI 关联功能未启用")
		}
		return s.agentCommand(task, c)
	case "delete":
		if task == nil {
			return nil, errors.New("任务已不存在")
		}
		log = append(log, event{TaskID: task.ID, Kind: "deleted", Note: task.Title})
		for _, child := range s.Tasks {
			if child.ParentID != task.ID {
				continue
			}
			if !c.IncludeChildren {
				return nil, errors.New("此任务包含子任务，请确认一并删除")
			}
			log = append(log, event{TaskID: child.ID, Kind: "deleted", Note: child.Title})
		}
		for _, item := range log {
			delete(s.Tasks, item.TaskID)
			if s.ActiveID == item.TaskID {
				s.ActiveID = 0
			}
			if s.Clock.ReturnID == item.TaskID {
				s.Clock.ReturnID = 0
			}
		}
	case "create", "edit":
		if c.Action == "create" {
			task = &Task{ID: s.NextID, ParentID: c.ParentID, Status: Ready}
		} else if task == nil {
			return nil, errors.New("任务已不存在")
		}
		if err := s.setPlan(task, c); err != nil {
			return nil, err
		}
		if c.Action == "edit" && task.Status == Done {
			if err := task.setOutcome(c); err != nil {
				return nil, err
			}
		}
		if c.Action == "create" {
			s.Tasks[task.ID] = task
			s.NextID++
		}
		log = append(log, event{TaskID: task.ID, Kind: c.Action, Note: task.Title})
	case "start":
		if s.Clock.BreakUntil != 0 {
			return nil, errors.New("请先结束休息")
		}
		if c.ActiveID != s.ActiveID {
			return nil, errors.New("当前专注已变更，请重新确认切换")
		}
		if task != nil && task == current {
			return nil, errors.New("这项任务已经在专注中")
		}
		if current != nil {
			log = append(log, s.pause(current, c.Note, stamp))
			if task != nil && task.Priority.rank() > current.Priority.rank() {
				current.InterruptedBy = &Interruption{TaskID: task.ID, Title: task.Title}
			}
		}
		started, err := s.start(task, now)
		if err != nil {
			return nil, err
		}
		log = append(log, started)
	case "pause":
		if task == nil || task != current {
			return nil, errors.New("这项任务没有在专注中")
		}
		log = append(log, s.pause(task, c.Note, stamp))
	case "wait", "block":
		if task == nil || task.Status == Done || task.onHold() {
			return nil, errors.New("这项任务当前无法标记等待或卡住")
		}
		reason := strings.TrimSpace(c.Reason)
		if reason == "" || len([]rune(reason)) > 500 || (c.FollowUp != 0 && c.FollowUp <= stamp) {
			return nil, errors.New("请填写原因。如需提醒，请选择未来的跟进时间")
		}
		if current != nil && current.ParentID == task.ID {
			return nil, errors.New("请先暂停正在专注的子任务")
		}
		if current == task {
			log = append(log, s.pause(task, c.Note, stamp))
		} else if c.Note != nil {
			task.Resume = strings.TrimSpace(*c.Note)
		}
		task.Status, task.Reason, task.FollowUp, task.Notified = Waiting, reason, c.FollowUp, false
		if c.Action == "block" {
			task.Status = Blocked
		}
		task.InterruptedBy = nil
		log = append(log, event{TaskID: task.ID, Kind: task.Status, Reason: reason, Until: c.FollowUp, Note: task.Resume})
	case "snooze", "unblock":
		if task == nil || !task.onHold() {
			return nil, errors.New("这项任务没有在等待或卡住")
		}
		if c.Action == "snooze" {
			if c.FollowUp <= stamp {
				return nil, errors.New("请选择未来的跟进时间")
			}
			task.FollowUp, task.Notified = c.FollowUp, false
		} else {
			task.Status, task.Reason, task.FollowUp, task.Notified = Ready, "", 0, false
			if task.PausedAt != 0 || task.Resume != "" {
				task.Status, task.PausedAt = Paused, stamp
			}
		}
		log = append(log, event{TaskID: task.ID, Kind: c.Action, Until: task.FollowUp})
	case "complete":
		if task == nil || task.Status == Done || task.onHold() {
			return nil, errors.New("这项任务当前无法完成")
		}
		if task.ParentID != 0 && s.Tasks[task.ParentID].onHold() {
			return nil, errors.New("请先解除大任务的等待或卡住")
		}
		if s.agentEnabled && task.hasPendingAgent() {
			return nil, errors.New("请先验收或解除未结束的 Agent 步骤")
		}
		for _, child := range s.Tasks {
			if child.ParentID == task.ID && child.Status != Done {
				return nil, errors.New("请先完成大任务下的所有子任务")
			}
		}
		if err := task.setOutcome(c); err != nil {
			return nil, err
		}
		if current == task {
			s.ActiveID = 0
		}
		task.Status, task.CompletedAt = Done, stamp
		s.recordProgress(task)
		task.InterruptedBy = nil
		log = append(log, event{TaskID: task.ID, Kind: "completed", Note: task.Outcome, Link: task.Link})
	case "settings":
		if c.Settings.Focus < 1 || c.Settings.Focus > 240 || c.Settings.Break < 1 || c.Settings.Break > 120 {
			return nil, errors.New("专注可设 1–240 分钟，休息可设 1–120 分钟")
		}
		if c.Settings.Focus != s.Settings.Focus {
			s.Clock.GoalMS, s.Clock.Prompted = 0, false
		}
		s.Settings.Focus, s.Settings.Break = c.Settings.Focus, c.Settings.Break
		if c.HideAIProgress != nil {
			s.Settings.HideAIProgress = *c.HideAIProgress
		}
	case "widget_opacity":
		if c.Settings.WidgetOpacity < MinWidgetOpacity || c.Settings.WidgetOpacity > MaxWidgetOpacity {
			return nil, errors.New("小窗不透明度可设为 30% 至 100%")
		}
		s.Settings.WidgetOpacity = c.Settings.WidgetOpacity
	case "break", "later", "return":
		return s.changeBreak(c, now, current)
	default:
		return nil, errors.New("未知操作")
	}
	return log, nil
}

func (task *Task) setOutcome(c Command) error {
	if c.Outcome != nil && len([]rune(*c.Outcome)) > 2000 {
		return errors.New("成果说明最多 2000 字")
	}
	if c.Link != nil {
		link := strings.TrimSpace(*c.Link)
		if len(link) > 2048 {
			return errors.New("成果链接过长")
		}
		if link != "" {
			parsed, err := url.Parse(link)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
				return errors.New("请输入有效的 HTTP 或 HTTPS 链接")
			}
		}
		task.Link = link
	}
	if c.Outcome != nil {
		task.Outcome = strings.TrimSpace(*c.Outcome)
	}
	return nil
}

func (s *state) changeBreak(c Command, now time.Time, current *Task) ([]event, error) {
	stamp := now.UnixMilli()
	switch c.Action {
	case "break":
		if s.Clock.BreakUntil != 0 || c.ActiveID != s.ActiveID {
			return nil, errors.New("计时状态已变更，请重新确认")
		}
		var log []event
		if current != nil {
			log = append(log, s.pause(current, c.Note, stamp))
		}
		duration := int64(s.Settings.Break) * 60_000
		s.Clock = Clock{BreakMS: duration, BreakUntil: stamp + duration, ReturnID: c.ActiveID}
		return append(log, event{Kind: "break_started", Until: s.Clock.BreakUntil}), nil
	case "later":
		if s.Clock.BreakUntil != 0 || s.Clock.FocusMS < s.goal() {
			return nil, errors.New("休息提醒尚未到时")
		}
		s.Clock.GoalMS, s.Clock.Prompted = s.Clock.FocusMS+10*60_000, false
	case "return":
		if s.Clock.BreakUntil == 0 || stamp < s.Clock.BreakUntil {
			return nil, errors.New("休息时间尚未结束")
		}
		target := s.Tasks[s.Clock.ReturnID]
		s.Clock = Clock{}
		log := []event{{Kind: "break_ended"}}
		if s.canStart(target, day(now)) && target.Recovery == nil {
			started, err := s.start(target, now)
			if err != nil {
				return nil, err
			}
			log = append(log, started)
		}
		return log, nil
	}
	return nil, nil
}
