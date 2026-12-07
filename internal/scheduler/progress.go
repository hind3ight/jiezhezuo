package scheduler

type ChildProgress struct {
	Status        string `json:"status"`
	ActiveChildID int64  `json:"activeChildId,omitempty"`
	Total         int    `json:"total"`
	Completed     int    `json:"completed"`
	Waiting       int    `json:"waiting"`
	Blocked       int    `json:"blocked"`
}

func (s *state) recordProgress(task *Task) {
	task.HasProgress = true
	if parent := s.Tasks[task.ParentID]; parent != nil {
		parent.HasProgress = true
	}
}

func (s *state) childProgress() map[int64]*ChildProgress {
	groups := make(map[int64]*ChildProgress)
	for _, child := range s.Tasks {
		if child.ParentID == 0 {
			continue
		}
		group := groups[child.ParentID]
		if group == nil {
			group = &ChildProgress{}
			groups[child.ParentID] = group
		}
		group.Total++
		switch child.Status {
		case Done:
			group.Completed++
		case Waiting:
			group.Waiting++
		case Blocked:
			group.Blocked++
		}
		if child.ID == s.ActiveID {
			group.ActiveChildID = child.ID
		}
	}
	for parentID, group := range groups {
		switch remaining := group.Total - group.Completed; {
		case group.ActiveChildID != 0:
			group.Status = "in_progress"
		case remaining == 0:
			group.Status = "children_complete"
		case group.Waiting == remaining:
			group.Status = "children_waiting"
		case group.Waiting+group.Blocked == remaining:
			group.Status = "children_blocked"
		case s.Tasks[parentID].HasProgress:
			group.Status = "started"
		default:
			group.Status = "not_started"
		}
	}
	return groups
}
