package scheduler

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const (
	AgentRunning  = "running"
	AgentBlocked  = "blocked"
	AgentReview   = "review"
	AgentAccepted = "accepted"
)

type AgentRun struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Step      string `json:"step"`
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId,omitempty"`
	URL       string `json:"url,omitempty"`
	Status    string `json:"status"`
	Detail    string `json:"detail,omitempty"`
	Notified  bool   `json:"notified,omitempty"`
	TurnID    string `json:"turnId,omitempty"`
}

type Queue struct {
	Waiting []int64 `json:"waiting"`
	Running []int64 `json:"running"`
	Blocked []int64 `json:"blocked"`
	Review  []int64 `json:"review"`
}

type AgentSignal struct {
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId"`
	Event     string `json:"event"`
}

var sessionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

func (t *Task) hasAgentStatus(status string) bool {
	for _, agent := range t.Agents {
		if agent.Status == status {
			return true
		}
	}
	return false
}

func (t *Task) hasPendingAgent() bool {
	for _, agent := range t.Agents {
		if agent.Status != AgentAccepted {
			return true
		}
	}
	return false
}

func (s *state) agentCommand(t *Task, c Command) ([]event, error) {
	if t == nil || t.Status == Done {
		return nil, errors.New("请选择未完成的任务")
	}
	input := c.Agent
	entry := event{TaskID: t.ID, Kind: c.Action, Note: input.Detail}
	if c.Action == "agent_link" {
		input.Name, input.Step = strings.TrimSpace(input.Name), strings.TrimSpace(input.Step)
		input.SessionID, input.URL = strings.TrimSpace(input.SessionID), strings.TrimSpace(input.URL)
		if input.Name == "" || input.Step == "" || len([]rune(input.Name)) > 80 || len([]rune(input.Step)) > 200 {
			return nil, errors.New("请输入 Agent 名称和步骤（最多 80 字和 200 字）")
		}
		switch input.Provider {
		case "codex", "claude", "workbuddy", "custom":
		default:
			return nil, errors.New("请选择 Agent 来源")
		}
		if input.SessionID != "" && (!sessionPattern.MatchString(input.SessionID) || (input.Provider == "codex" && input.SessionID == "new")) {
			return nil, errors.New("请输入有效的会话 ID")
		}
		if input.URL != "" {
			link, err := url.Parse(input.URL)
			if err != nil || (link.Scheme != "http" && link.Scheme != "https") || link.Hostname() == "" || len(input.URL) > 2048 {
				return nil, errors.New("请输入有效的 HTTP 或 HTTPS 会话地址")
			}
		} else if input.SessionID != "" {
			switch input.Provider {
			case "codex":
				input.URL = "codex://threads/" + input.SessionID
			case "workbuddy":
				input.URL = "workbuddy://chat/" + input.SessionID
			}
		}
		if input.SessionID != "" {
			if other, _ := s.findAgent(input.Provider, input.SessionID); other != nil {
				return nil, errors.New("此会话已关联一个待处理的步骤")
			}
		}
		input.ID, input.Status, input.Detail, input.TurnID, input.Notified = s.NextAgentID, AgentRunning, "", "", false
		s.NextAgentID++
		t.Agents = append(t.Agents, input)
		entry.Note = input.Step
		return []event{entry}, nil
	}
	for i := range t.Agents {
		run := &t.Agents[i]
		if run.ID != input.ID {
			continue
		}
		switch c.Action {
		case "agent_update":
			if run.Status == AgentAccepted || (input.Status != AgentRunning && input.Status != AgentBlocked && input.Status != AgentReview) {
				return nil, errors.New("此 Agent 步骤无法更新到该状态")
			}
			if len([]rune(input.Detail)) > 1000 {
				return nil, errors.New("Agent 说明最多 1000 字")
			}
			detail := strings.TrimSpace(input.Detail)
			if run.Status == input.Status && run.Detail == detail {
				return nil, nil
			}
			run.setStatus(input.Status, detail)
		case "agent_accept":
			if run.Status != AgentReview {
				return nil, errors.New("此 Agent 步骤尚待提交结果")
			}
			run.setStatus(AgentAccepted, run.Detail)
		case "agent_unlink":
			t.Agents = append(t.Agents[:i], t.Agents[i+1:]...)
		}
		return []event{entry}, nil
	}
	return nil, errors.New("此 Agent 关联已不存在")
}

func (s *state) findAgent(provider, session string) (*Task, *AgentRun) {
	for _, task := range s.Tasks {
		if task.Status == Done {
			continue
		}
		for i := range task.Agents {
			run := &task.Agents[i]
			if run.Provider == provider && run.SessionID == session && run.Status != AgentAccepted {
				return task, run
			}
		}
	}
	return nil, nil
}

func (run *AgentRun) setStatus(status, detail string) {
	if run.Status != status {
		run.Notified = false
	}
	run.Status, run.Detail = status, detail
}

func (s *state) applyAgentSignal(signal AgentSignal) []event {
	if !sessionPattern.MatchString(signal.SessionID) {
		return nil
	}
	task, run := s.findAgent(signal.Provider, signal.SessionID)
	if run == nil || run.Status == AgentReview {
		return nil
	}
	if signal.TurnID != "" && signal.Event != "UserPromptSubmit" {
		for _, item := range s.Tasks {
			for _, prior := range item.Agents {
				if prior.Status == AgentAccepted && prior.Provider == signal.Provider && prior.TurnID == signal.TurnID && prior.SessionID == signal.SessionID {
					return nil
				}
			}
		}
	}
	status, detail := "", ""
	switch signal.Event {
	case "UserPromptSubmit":
		status = AgentRunning
	case "PermissionRequest":
		status, detail = AgentBlocked, "等待你批准操作"
	case "PostToolUse":
		if run.Status == AgentBlocked && run.Detail == "等待你批准操作" {
			status = AgentRunning
		}
	case "Interrupt", "StopFailure":
		status, detail = AgentBlocked, "会话已中断，请查看原会话"
	case "Stop":
		status, detail = AgentReview, "Agent 回合已结束，请查看结果"
	}
	if status == "" || (signal.Event != "UserPromptSubmit" && run.TurnID != "" && signal.TurnID != "" && run.TurnID != signal.TurnID) {
		return nil
	}
	if run.Status == status && run.Detail == detail && run.TurnID == signal.TurnID {
		return nil
	}
	if signal.TurnID != "" {
		run.TurnID = signal.TurnID
	}
	run.setStatus(status, detail)
	return []event{{TaskID: task.ID, Kind: "agent_signal", Note: status}}
}
