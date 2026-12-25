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
	StartedAt time.Time `json:"started_at,omitempty"`
	Attempts int `json:"attempts,omitempty"`
	Elapsed time.Duration `json:"elapsed_ns,omitempty"`
	ReviewCommit string `json:"review_commit,omitempty"`
	InputVersion string `json:"input_version,omitempty"`
	Decision string `json:"decision,omitempty"`
	WaitFor string `json:"wait_for,omitempty"`
	Finding *Finding `json:"finding,omitempty"`
	Trends map[string]Trend `json:"trends,omitempty"`
	MeasurementFailures int `json:"measurement_failures,omitempty"`
	VerificationUnavailable int `json:"verification_unavailable,omitempty"`
	ID string `json:"id"`
	Title string `json:"title"`
	Objective string `json:"objective"`
	Instruction string `json:"instruction"`
	Acceptance string `json:"acceptance"`
	Priority int `json:"priority"`
	Dependencies []string `json:"dependencies,omitempty"`
	Status Status `json:"status"`
	OperationID string `json:"operation_id,omitempty"`
	UncertainOperation string `json:"uncertain_operation,omitempty"`
	WorkerSession string `json:"worker_session,omitempty"`
	SupervisorSession string `json:"supervisor_session,omitempty"`
	WorkerProfile string `json:"worker_profile,omitempty"`
	SupervisorProfile string `json:"supervisor_profile,omitempty"`
	SessionHistory []SessionRecord `json:"session_history,omitempty"`
	HandoffNote string `json:"handoff_note,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	SourceRepository string `json:"source_repository,omitempty"`
	SourceIssue int `json:"source_issue,omitempty"`
	SourceRevision string `json:"source_revision,omitempty"`
	VerifiedCommit string `json:"verified_commit,omitempty"`
	PublishedPR int `json:"published_pr,omitempty"`
	LastReport string `json:"last_report,omitempty"`
	LastError string `json:"last_error,omitempty"`
	ReviewReason string `json:"review_reason,omitempty"`
	Failures int `json:"failures"`
	VerificationFailures int `json:"verification_failures,omitempty"`
	QueueOrder uint64 `json:"queue_order,omitempty"`
	QueueSteps int `json:"queue_steps,omitempty"`
	NoProgress int `json:"no_progress"`
	Replans int `json:"replans"`
	ProgressFingerprint string `json:"progress_fingerprint,omitempty"`
	RetryAt time.Time `json:"retry_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type State struct {
	History []Event `json:"history,omitempty"`
	Version int `json:"version"`
	Paused bool `json:"paused"`
	DiscordScope string `json:"discord_scope,omitempty"`
	DiscordCursor string `json:"discord_cursor,omitempty"`
	DiscordSlashScope string `json:"discord_slash_scope,omitempty"`
	DiscordSlashCursor string `json:"discord_slash_cursor,omitempty"`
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

// nextOrderは新規タスクと実行枠を使い切ったタスクを待ち行列の末尾に置く。
func (s *State) nextOrder() uint64 {
	var last uint64
	for _, other := range s.Tasks {
		if other.QueueOrder > last { last = other.QueueOrder }
	}
	return last + 1
}

// Addは未登録のタスクを追加し、既存タスクを上書きしない。
func (s *State) Add(task Task, now time.Time) error {
	if _, exists := s.Tasks[task.ID]; exists { return fmt.Errorf("task already exists: %s", task.ID) }
	if task.Status != "" && task.Status != Queued { return fmt.Errorf("new task must be queued") }
	if task.Objective == "" { task.Objective = task.Instruction }
	if task.Instruction == "" { task.Instruction = task.Objective }
	task.Status = Queued
	task.QueueOrder = s.nextOrder()
	task.UpdatedAt = now
	s.Tasks[task.ID] = task
	if err := s.Validate(); err != nil { delete(s.Tasks, task.ID); return err }
	return nil
}

// Claimは依存関係が完了した実行可能なタスクを一件だけ確保する。
func (s *State) Claim(now time.Time) (Task, error) {
	return s.ClaimWhere(now,nil)
}

// ClaimWhereは外部で実行許可を確認したタスクに限定する。
func (s *State) ClaimWhere(now time.Time, allowed func(Task)bool) (Task,error) {
	if s.Paused { return Task{}, ErrPaused }
	ids := make([]string, 0, len(s.Tasks))
	for id, task := range s.Tasks {
		if task.Status == Running || task.Status == Reviewing { return Task{}, ErrNoWork }
		if allowed != nil && !allowed(task) { continue }
		if task.Status == Blocked && task.RetryAt.IsZero() { continue }
		if task.Status != Queued && task.Status != Review && task.Status != Retrying && task.Status != Reconcile && task.Status != Blocked { continue }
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
		if a.QueueOrder != b.QueueOrder { return a.QueueOrder < b.QueueOrder }
		return a.ID < b.ID
	})
	task := s.Tasks[ids[0]]
	var op [16]byte
	if _, err := rand.Read(op[:]); err != nil { return Task{}, err }
	// Workerの継続とレビューを合わせて最大3回で同順位の末尾に回す。
	task.QueueSteps++
	if task.QueueSteps >= 3 {
		task.QueueOrder = s.nextOrder()
		task.QueueSteps = 0
	}
	task.InputVersion = s.input(task)
	task.ReviewCommit = ""
	task.Decision = ""
	if task.WaitFor != "change" || task.UncertainOperation != "" { task.Attempts++ }
	task.StartedAt = now
	task.OperationID = hex.EncodeToString(op[:])
	if task.Status == Review || task.Status == Reconcile || task.Status == Blocked { task.Status = Reviewing } else { task.Status = Running }
	task.UpdatedAt = now
	task.RetryAt = time.Time{}
	s.Tasks[task.ID] = task
	return task, nil
}

// Resolveは現在の操作IDと一致する結果だけを反映する。
func (s *State) Resolve(id, operation string, now time.Time, apply func(*Task) error) error {
	task, ok := s.Tasks[id]
	if !ok || operation == "" || task.OperationID != operation || (task.Status != Running && task.Status != Reviewing) { return ErrStaleOperation }
	originalInput := task.InputVersion
	if err := apply(&task); err != nil { return err }
	if task.ID != id || task.Status == Running || task.Status == Reviewing { return fmt.Errorf("operation must resolve to an inactive state") }
	if task.Status == Completed && originalInput != "" && originalInput != s.input(task) {
		task.Status = Review
		task.Decision = "invalidated"
		task.VerifiedCommit = ""
		task.SupervisorSession = ""
		task.ReviewReason = "レビュー中に入力版が更新されました。"
	}
	if !task.StartedAt.IsZero() && now.After(task.StartedAt) { task.Elapsed += now.Sub(task.StartedAt) }
	task.StartedAt = time.Time{}
	task.OperationID = ""
	task.UpdatedAt = now
	previous := s.Tasks[id]
	s.Tasks[id] = task
	if err := s.Validate(); err != nil { s.Tasks[id] = previous; return err }
	s.record(previous,task,now)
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
		task.StartedAt = time.Time{}
		task.Decision = "interrupted"
		s.record(s.Tasks[id],task,now)
		s.Tasks[id] = task
	}
}

// Requeueは保留中の作業を再評価する。結果不明の操作は照合を省略しない。
func (s *State) Requeue(id, instruction string, human bool, now time.Time) error {
	task, ok := s.Tasks[id]
	if !ok { return fmt.Errorf("unknown task: %s", id) }
	if task.Status != Blocked && task.Status != WaitHuman { return fmt.Errorf("task is not blocked: %s", id) }
	if task.Status == WaitHuman && !human { return fmt.Errorf("human response required") }
	if strings.TrimSpace(instruction) != "" { task.Instruction = instruction }
	task.Status = Review
	if task.UncertainOperation != "" { task.Status = Reconcile }
	task.RetryAt = time.Time{}
	task.WaitFor = ""
	task.Failures = 0
	task.Replans = 0
	task.UpdatedAt = now
	s.Tasks[id] = task
	return s.Validate()
}

// SessionRecordは引き継ぎ前の再開情報をローカルに保存する。
type SessionRecord struct {
	Role string `json:"role"`
	Profile string `json:"profile"`
	SessionID string `json:"session_id"`
	At time.Time `json:"at"`
}

// Handoffは停止中のタスクの文脈を維持しつつ対象セッションを切り替える。
func (s *State) Handoff(id,role,note string,now time.Time) error {
	t,ok := s.Tasks[id]
	if !ok { return fmt.Errorf("unknown task: %s",id) }
	if t.Status == Running || t.Status == Reviewing || t.Status == Completed || t.UncertainOperation != "" { return fmt.Errorf("active, completed or uncertain task cannot be handed off") }
	if strings.TrimSpace(note) == "" { return fmt.Errorf("handoff requires an explicit instruction") }
	var record SessionRecord
	record.Role,record.At = role,now
	switch role {
	case "worker":
		record.Profile,record.SessionID = t.WorkerProfile,t.WorkerSession
		t.WorkerProfile,t.WorkerSession = "",""
	case "supervisor":
		record.Profile,record.SessionID = t.SupervisorProfile,t.SupervisorSession
		t.SupervisorProfile,t.SupervisorSession = "",""
	default:
		return fmt.Errorf("invalid handoff role")
	}
	if record.Profile != "" || record.SessionID != "" { t.SessionHistory = append(t.SessionHistory,record) }
	if t.WorkerSession == "" && t.SupervisorSession == "" && t.WorkerProfile == "" && t.SupervisorProfile == "" { t.Workspace = "" }
	t.HandoffNote = note
	t.UpdatedAt = now
	s.Tasks[id] = t
	return s.Validate()
}
