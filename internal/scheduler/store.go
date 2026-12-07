package scheduler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	agentEnabled bool
	db           *sql.DB
	now          func() time.Time
	mu           sync.Mutex
	sample       time.Time
	suspended    bool
}

type ValidationError struct{ err error }

func (e ValidationError) Error() string { return e.err.Error() }
func (e ValidationError) Unwrap() error { return e.err }

func Open(path string, agentEnabled bool) (*Store, error) {
	return open(path, time.Now, agentEnabled)
}

func open(path string, now func() time.Time, agentEnabled bool) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		PRAGMA busy_timeout = 5000;
		PRAGMA journal_mode = WAL;
		CREATE TABLE IF NOT EXISTS scheduler_state (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			payload TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS activity (
			id INTEGER PRIMARY KEY,
			task_id INTEGER NOT NULL,
			at_ms INTEGER NOT NULL,
			kind TEXT NOT NULL,
			details TEXT NOT NULL
		);
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	store := &Store{db: db, now: now, agentEnabled: agentEnabled}
	if err := store.backfillProgress(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (store *Store) backfillProgress() error {
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := readState(tx)
	if err != nil || s.ProgressBackfilled {
		return err
	}
	var hasState bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM scheduler_state WHERE id = 1)").Scan(&hasState); err != nil || !hasState {
		return err
	}
	rows, err := tx.Query("SELECT DISTINCT task_id FROM activity WHERE kind IN ('started', 'completed')")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if task := s.Tasks[id]; task != nil {
			s.recordProgress(task)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, task := range s.Tasks {
		if task.ID == s.ActiveID || task.Status == Done {
			s.recordProgress(task)
		}
	}
	s.ProgressBackfilled = true
	if err := writeState(tx, s); err != nil {
		return err
	}
	return tx.Commit()
}

func (store *Store) Close() error {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.db.Close()
}

func (store *Store) Home() (Snapshot, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	s, err := readState(store.db)
	if err != nil {
		return Snapshot{}, err
	}
	s.agentEnabled = store.agentEnabled
	now := store.now()
	store.advance(s, now)
	result := s.snapshot(now)
	result.Clock.GoalMS = s.goal()
	return result, nil
}

func (store *Store) Execute(command Command) error {
	_, err := store.ExecuteWithResult(command)
	return err
}

type CommandResult struct {
	TaskID  int64 `json:"taskId"`
	AgentID int64 `json:"agentId,omitempty"`
}

func (store *Store) ExecuteWithResult(command Command) (CommandResult, error) {
	result := CommandResult{TaskID: command.ID}
	err := store.update(func(s *state, now time.Time) ([]event, bool, error) {
		log, err := s.apply(command, now)
		if err != nil {
			return nil, false, ValidationError{err}
		}
		if command.Action == "create" {
			result.TaskID = s.NextID - 1
		}
		if command.Action == "agent_link" {
			result.AgentID = s.NextAgentID - 1
		}
		return log, len(log) > 0 || command.Action == "settings" || command.Action == "widget_opacity" || command.Action == "later", nil
	})
	if err != nil {
		return CommandResult{}, err
	}
	return result, nil
}

func (store *Store) Recover() error {
	return store.update(func(s *state, now time.Time) ([]event, bool, error) {
		if s.ActiveID == 0 {
			return nil, false, nil
		}
		return []event{s.pause(s.Tasks[s.ActiveID], nil, now.UnixMilli())}, true, nil
	})
}

func (store *Store) SignalAgent(signal AgentSignal) error {
	if !store.agentEnabled {
		return nil
	}
	return store.update(func(s *state, _ time.Time) ([]event, bool, error) {
		log := s.applyAgentSignal(signal)
		return log, len(log) > 0, nil
	})
}

func (store *Store) SetSuspended(suspended bool) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.suspended = suspended
	store.sample = store.now()
}

func (store *Store) Poll() ([]Notice, error) {
	var notices []Notice
	err := store.update(func(s *state, now time.Time) ([]event, bool, error) {
		if store.suspended {
			return nil, false, nil
		}
		stamp := now.UnixMilli()
		resume, log := s.resumeNotices(now)
		notices = append(notices, resume...)
		count := 0
		title := ""
		for _, t := range s.Tasks {
			if t.followUpDue(stamp) && !t.Notified {
				t.Notified = true
				count++
				title = t.Title
			}
			if !store.agentEnabled || t.Status == Done {
				continue
			}
			for i := range t.Agents {
				run := &t.Agents[i]
				if run.Notified || (run.Status != AgentReview && run.Status != AgentBlocked) {
					continue
				}
				run.Notified = true
				title := "Agent 结果待验收"
				if run.Status == AgentBlocked {
					title = "Agent 等待处理"
				}
				notices = append(notices, Notice{Title: title, Body: t.Title + " · " + run.Step, View: "queue"})
			}
		}
		switch {
		case count == 1:
			notices = append(notices, Notice{Title: "待跟进", Body: title, View: "waiting"})
		case count > 1:
			notices = append(notices, Notice{Title: "待跟进", Body: fmt.Sprintf("有 %d 项任务到了跟进时间", count), View: "waiting"})
		}
		switch {
		case s.Clock.BreakUntil != 0 && s.Clock.BreakUntil <= stamp && !s.Clock.BreakDone:
			s.Clock.BreakDone = true
			notices = append(notices, Notice{Title: "休息结束", Body: "准备好后，打开「接着做」继续。"})
		case s.Clock.BreakUntil == 0 && s.Clock.FocusMS >= s.goal() && !s.Clock.Prompted:
			s.Clock.Prompted = true
			notices = append(notices, Notice{Title: "该休息了", Body: "打开「接着做」开始休息，或延后 10 分钟。"})
		}
		return log, len(log) != 0 || len(notices) != 0, nil
	})
	if err != nil {
		return nil, err
	}
	return notices, nil
}

type stateReader interface {
	QueryRow(query string, args ...any) *sql.Row
}

func readState(query stateReader) (*state, error) {
	s := newState()
	var payload string
	err := query.QueryRow("SELECT payload FROM scheduler_state WHERE id = 1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(payload), s); err != nil {
		return nil, err
	}
	for _, task := range s.Tasks {
		task.Priority = normalizePriority(task.Priority, task.Urgent)
		task.Urgent = task.Priority == PriorityP0
	}
	return s, nil
}

func (store *Store) update(change func(*state, time.Time) ([]event, bool, error)) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	now := store.now()
	tx, err := store.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := readState(tx)
	if err != nil {
		return err
	}
	s.agentEnabled = store.agentEnabled
	advanced := store.advance(s, now)
	blockedBefore := s.blockedTasks()
	log, dirty, err := change(s, now)
	if err != nil {
		return err
	}
	recoveryLog, recoveryChanged := s.trackRecovery(blockedBefore, now)
	log = append(log, recoveryLog...)
	if dirty || advanced || recoveryChanged {
		s.ProgressBackfilled = true
		if err := writeState(tx, s); err != nil {
			return err
		}
	}
	for _, entry := range log {
		details, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO activity (task_id, at_ms, kind, details) VALUES (?, ?, ?, ?)", entry.TaskID, now.UnixMilli(), entry.Kind, string(details)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	store.sample = now
	return nil
}

func writeState(tx *sql.Tx, s *state) error {
	payload, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO scheduler_state (id, payload) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET payload = excluded.payload", string(payload))
	return err
}

func (store *Store) advance(s *state, now time.Time) bool {
	if store.suspended || s.ActiveID == 0 || store.sample.IsZero() {
		return false
	}
	elapsed := now.Sub(store.sample)
	// A missed power event must not charge a sleep or clock jump to focus time.
	wall := now.UnixMilli() - store.sample.UnixMilli()
	if elapsed <= 0 || elapsed > 5*time.Second || wall < 0 || wall > 5000 {
		return false
	}
	s.Clock.FocusMS += elapsed.Milliseconds()
	return elapsed.Milliseconds() > 0
}
