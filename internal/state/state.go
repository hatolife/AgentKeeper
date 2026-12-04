package state

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	Queued Status = "queued"
	Running Status = "running"
	Review Status = "review"
	Reviewing Status = "reviewing"
	Retrying Status = "retrying"
	Blocked Status = "blocked"
	WaitHuman Status = "wait_human"
	Completed Status = "completed"
	Reconcile Status = "reconcile"
)

var ErrNoWork = errors.New("no runnable task")
var ErrPaused = errors.New("controller paused")
var ErrStaleOperation = errors.New("stale operation")

type Task struct {
	ID string `json:"id"`
	Title string `json:"title"`
	Instruction string `json:"instruction"`
	Acceptance string `json:"acceptance"`
	Priority int `json:"priority"`
	Dependencies []string `json:"dependencies,omitempty"`
	Status Status `json:"status"`
	OperationID string `json:"operation_id,omitempty"`
	UncertainOperation string `json:"uncertain_operation,omitempty"`
	WorkerSession string `json:"worker_session,omitempty"`
	SupervisorSession string `json:"supervisor_session,omitempty"`
	LastReport string `json:"last_report,omitempty"`
	LastError string `json:"last_error,omitempty"`
	ReviewReason string `json:"review_reason,omitempty"`
	Failures int `json:"failures"`
	NoProgress int `json:"no_progress"`
	RetryAt time.Time `json:"retry_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type State struct {
	Version int `json:"version"`
	Paused bool `json:"paused"`
	Tasks map[string]Task `json:"tasks"`
}

func New() State { return State{Version: 1, Tasks: make(map[string]Task)} }

// Validateは永続状態の構造と実行中の操作の一意性を検証する。
func (s State) Validate() error {
	if s.Version != 1 || s.Tasks == nil { return fmt.Errorf("invalid state version or tasks") }
	active := 0
	for id, task := range s.Tasks {
		if id == "" || task.ID != id || strings.TrimSpace(task.Title) == "" || strings.TrimSpace(task.Acceptance) == "" { return fmt.Errorf("invalid task %q", id) }
		switch task.Status {
		case Running, Reviewing:
			active++
			if task.OperationID == "" { return fmt.Errorf("missing operation id: %s", id) }
		case Queued, Review, Retrying, Blocked, WaitHuman, Completed, Reconcile:
			if task.OperationID != "" { return fmt.Errorf("unexpected operation id: %s", id) }
		default:
			return fmt.Errorf("invalid task status: %s", task.Status)
		}
		if task.UncertainOperation != "" && task.Status != Reconcile && task.Status != Reviewing && task.Status != WaitHuman && task.Status != Blocked { return fmt.Errorf("unresolved operation: %s", id) }
		for _, dep := range task.Dependencies {
			if dep == "" || dep == id { return fmt.Errorf("invalid dependency: %s", id) }
		}
	}
	if active > 1 { return fmt.Errorf("multiple active operations") }
	return nil
}

// Addは未登録のタスクを追加し、既存タスクを上書きしない。
func (s *State) Add(task Task, now time.Time) error {
	if _, exists := s.Tasks[task.ID]; exists { return fmt.Errorf("task already exists: %s", task.ID) }
	if task.Status != "" && task.Status != Queued { return fmt.Errorf("new task must be queued") }
	task.Status = Queued
	task.UpdatedAt = now
	s.Tasks[task.ID] = task
	if err := s.Validate(); err != nil { delete(s.Tasks, task.ID); return err }
	return nil
}

// Claimは依存関係が完了した実行可能なタスクを一件だけ確保する。
func (s *State) Claim(now time.Time) (Task, error) {
	if s.Paused { return Task{}, ErrPaused }
	ids := make([]string, 0, len(s.Tasks))
	for id, task := range s.Tasks {
		if task.Status == Running || task.Status == Reviewing { return Task{}, ErrNoWork }
		if task.Status != Queued && task.Status != Review && task.Status != Retrying && task.Status != Reconcile { continue }
		if task.RetryAt.After(now) { continue }
		ready := true
		for _, dep := range task.Dependencies {
			if s.Tasks[dep].Status != Completed { ready = false; break }
		}
		if ready { ids = append(ids, id) }
	}
	if len(ids) == 0 { return Task{}, ErrNoWork }
	sort.Slice(ids, func(i, j int) bool {
		a, b := s.Tasks[ids[i]], s.Tasks[ids[j]]
		if a.Priority != b.Priority { return a.Priority > b.Priority }
		return a.ID < b.ID
	})
	task := s.Tasks[ids[0]]
	var op [16]byte
	if _, err := rand.Read(op[:]); err != nil { return Task{}, err }
	task.OperationID = hex.EncodeToString(op[:])
	if task.Status == Review || task.Status == Reconcile { task.Status = Reviewing } else { task.Status = Running }
	task.UpdatedAt = now
	task.RetryAt = time.Time{}
	s.Tasks[task.ID] = task
	return task, nil
}

// Resolveは現在の操作IDと一致する結果だけを反映する。
func (s *State) Resolve(id, operation string, now time.Time, apply func(*Task) error) error {
	task, ok := s.Tasks[id]
	if !ok || operation == "" || task.OperationID != operation || (task.Status != Running && task.Status != Reviewing) { return ErrStaleOperation }
	if err := apply(&task); err != nil { return err }
	if task.ID != id || task.Status == Running || task.Status == Reviewing { return fmt.Errorf("operation must resolve to an inactive state") }
	task.OperationID = ""
	task.UpdatedAt = now
	previous := s.Tasks[id]
	s.Tasks[id] = task
	if err := s.Validate(); err != nil { s.Tasks[id] = previous; return err }
	return nil
}

// Recoverは中断した操作を結果不明として照合待ちに移す。
func (s *State) Recover(now time.Time) {
	for id, task := range s.Tasks {
		if task.Status != Running && task.Status != Reviewing { continue }
		if task.UncertainOperation == "" { task.UncertainOperation = task.OperationID }
		task.OperationID = ""
		task.Status = Reconcile
		task.ReviewReason = "interrupted operation; reconcile side effects before retrying"
		task.UpdatedAt = now
		s.Tasks[id] = task
	}
}
