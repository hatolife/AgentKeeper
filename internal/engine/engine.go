package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

type Outcome string
const (
	Continue Outcome = "continue"
	DecisionRequired Outcome = "decision_required"
	ReportedComplete Outcome = "reported_complete"
	Blocked Outcome = "blocked"
	HumanRequired Outcome = "human_required"
	Retry Outcome = "retry"
	OperationRequired Outcome = "operation_required"
)

type WorkerResult struct {
	SessionID string `json:"session_id"`
	Outcome Outcome `json:"outcome"`
	Report string `json:"report"`
	Recommendation string `json:"recommendation"`
	Progress bool `json:"progress"`
}

type Action string
const (
	Proceed Action = "proceed"
	Accept Action = "accept"
	Defer Action = "defer"
	AskHuman Action = "ask_human"
)

type Decision struct {
	SessionID string `json:"session_id"`
	Action Action `json:"action"`
	Instruction string `json:"instruction"`
	Reason string `json:"reason"`
}

var ErrHandoffRequired = errors.New("explicit agent handoff required")
var ErrNotStarted = errors.New("agent operation did not start")

type Worker interface { Run(context.Context, state.Task) (WorkerResult, error) }
type Supervisor interface { Review(context.Context, state.Task) (Decision, error) }

// ChecksはAIの自己申告とは独立した検証・操作照合の境界。
type Checks interface {
	Verify(context.Context, state.Task) (bool, string, error)
	Reconcile(context.Context, state.Task) (bool, string, error)
}

// ProgressChecksは信頼済みの検証手段から進捗の指紋を取得する。
type ProgressChecks interface { Progress(context.Context, state.Task) (string, error) }

type RevisionChecks interface { ReviewRevision(context.Context,state.Task)(string,error) }

type Engine struct {
	Store *state.Store
	Worker Worker
	Supervisor Supervisor
	Checks Checks
	MaxAttempts int
	Eligible func(state.Task)bool
	OnStart func(state.Task)
	OnFinish func(state.Task)
	Now func() time.Time
}

func (e *Engine) now() time.Time {
	if e.Now != nil { return e.Now() }
	return time.Now()
}

func (e *Engine) attempts() int {
	if e.MaxAttempts > 0 { return e.MaxAttempts }
	return 3
}

// Stepは実行可能な操作を一件処理する。モデルを呼び出す前に操作IDを永続化する。
func (e *Engine) Step(ctx context.Context) (bool, error) {
	if e.Store == nil || e.Worker == nil || e.Supervisor == nil || e.Checks == nil { return false, fmt.Errorf("engine dependencies are required") }
	if err := ctx.Err(); err != nil { return false, err }
	var task state.Task
	err := e.Store.Update(func(st *state.State) error {
		var err error
		task, err = st.ClaimWhere(e.now(),e.Eligible)
		return err
	})
	if errors.Is(err, state.ErrNoWork) || errors.Is(err, state.ErrPaused) { return false, nil }
	if err != nil { return false, err }
	if e.OnStart != nil { e.OnStart(task) }
	if e.OnFinish != nil { defer e.OnFinish(task) }
	// 操作確保後に停止指示が到着した場合は、外部処理を開始しない。
	if err:=ctx.Err();err!=nil{return true,e.failed(task,errors.Join(ErrNotStarted,err),task.Status==state.Running)}
	if task.WaitFor == "change" && task.UncertainOperation == "" { return true, e.probe(ctx, task) }
	if task.Status == state.Reviewing { return true, e.review(ctx, task) }
	return true, e.run(ctx, task)
}

func (e *Engine) resolve(task state.Task, apply func(*state.Task) error) error {
	return e.Store.Update(func(st *state.State) error { return st.Resolve(task.ID, task.OperationID, e.now(), apply) })
}

// runはWorkerの結果を記録し、完了報告を必ずレビューへ回す。
func (e *Engine) run(ctx context.Context, task state.Task) error {
	r, err := e.Worker.Run(ctx, task)
	if err != nil { return e.failed(task, err, true) }
	fingerprint := ""
	if checks, ok := e.Checks.(ProgressChecks); ok { fingerprint, err = checks.Progress(ctx, task) }
	return e.resolve(task, func(t *state.Task) error {
		if r.SessionID != "" { t.WorkerSession = r.SessionID }
		t.Decision = string(r.Outcome)
		t.LastReport = r.Report
		t.LastError = ""
		t.Failures = 0
		if err != nil {
			t.MeasurementFailures++
			t.LastError = "progress measurement unavailable"
		}else if fingerprint != "" && fingerprint != t.ProgressFingerprint {
			t.ProgressFingerprint = fingerprint
			t.NoProgress = 0
			if t.VerificationFailures == 0 { t.Replans = 0 }
		}else{ t.NoProgress++ }
		if err == nil { t.MeasurementFailures = 0 }
		if t.MeasurementFailures >= e.attempts() && (r.Outcome == Continue || r.Outcome == Retry) {
			t.Status = state.Blocked
			t.WaitFor = "change"
			t.ReviewReason = t.LastError
			t.RetryAt = e.now().Add(10*time.Minute)
			return nil
		}
		switch r.Outcome {
		case Continue:
			t.Status = state.Queued
			t.Instruction = "残作業を継続し、完了条件を検証してください。"
			if t.NoProgress >= e.attempts() { t.Status = state.Review; t.ReviewReason = "repeated lack of progress" }
		case DecisionRequired, ReportedComplete, Blocked, HumanRequired, OperationRequired:
			t.Status = state.Review
			t.ReviewReason = string(r.Outcome) + ": " + r.Recommendation
		case Retry:
			t.Status = state.Retrying
			t.RetryAt = e.now().Add(backoff(t.NoProgress + 1))
			t.Instruction = "一時障害の復旧状況を確認し、残作業を継続してください。"
			if t.NoProgress >= e.attempts() { t.Status = state.Review; t.ReviewReason = "repeated retry" }
		default:
			t.Status = state.Review
			t.ReviewReason = "invalid worker outcome"
		}
		return nil
	})
}

// reviewは独立した判断を取得し、必要な検証を経てから次の状態へ遷移する。
func (e *Engine) review(ctx context.Context, task state.Task) error {
	var revisionErr error
	if checks,ok:=e.Checks.(RevisionChecks);ok { task.ReviewCommit,revisionErr=checks.ReviewRevision(ctx,task) }
	d, err := e.Supervisor.Review(ctx, task)
	if err != nil { return e.failed(task, err, false) }
	if err:=ctx.Err();err!=nil{return e.failed(task,err,false)}
	if d.Action != Proceed && d.Action != Accept && d.Action != Defer && d.Action != AskHuman { return e.failed(task, fmt.Errorf("invalid supervisor action"), false) }
	if strings.TrimSpace(d.Reason) == "" || (d.Action == Proceed && strings.TrimSpace(d.Instruction) == "") { return e.failed(task, fmt.Errorf("supervisor decision missing reason or instruction"), false) }
	reconciled := task.UncertainOperation == ""
	checkDetail := ""
	if !reconciled && (d.Action == Proceed || d.Action == Accept) {
		reconciled, checkDetail, err = e.Checks.Reconcile(ctx, task)
		if err != nil { return e.failed(task, err, false) }
		if !reconciled { d.Action = Defer; d.Reason = "uncertain operation: " + checkDetail }
	}
	verified := false
	if d.Action == Accept {
		if err:=ctx.Err();err!=nil{return e.failed(task,err,false)}
		if revisionErr!=nil {
			checkDetail="review requires a clean task commit"
		}else{
			verified, checkDetail, err = e.Checks.Verify(ctx, task)
		}
		if err != nil { return e.failed(task, err, false) }
	}
	return e.resolve(task, func(t *state.Task) error {
		if d.SessionID != "" { t.SupervisorSession = d.SessionID }
		t.ReviewCommit = task.ReviewCommit
		t.Decision = string(d.Action)
		t.ReviewReason = d.Reason
		t.WaitFor = ""
		t.LastError = ""
		t.Failures = 0
		if reconciled { t.UncertainOperation = "" }
		switch d.Action {
		case Proceed:
			t.Status = state.Queued
			t.Instruction = d.Instruction
			if t.NoProgress >= e.attempts() || t.VerificationFailures > 0 { e.nextPlan(t) }
		case Accept:
			if checkDetail == state.Unavailable && !verified {
				t.VerificationUnavailable++
				t.Status = state.Review
				t.RetryAt = e.now().Add(backoff(t.VerificationUnavailable))
				t.ReviewReason = state.Unavailable
				if t.VerificationUnavailable >= e.attempts() { t.Status = state.Blocked; t.WaitFor = "change"; t.RetryAt = e.now().Add(10*time.Minute) }
				return nil
			}
			t.VerificationUnavailable = 0
			if verified { t.Finding = nil; t.VerificationFailures = 0; t.Status = state.Completed; t.NoProgress = 0; return nil }
			// 差分が変わっても独立検証の連続失敗を保持する。
			t.VerificationFailures++
			if t.Observe(state.ParseFinding(checkDetail)) { t.NoProgress = 0 }else{ t.NoProgress++ }
			t.Status = state.Queued
			t.Instruction = "完了条件の検証に失敗しました。原因を調査してください: " + checkDetail
			if (t.Finding != nil && !*t.Finding.Retryable) || t.VerificationFailures >= e.attempts() || t.NoProgress >= e.attempts() { t.Status = state.Blocked; t.WaitFor = "change"; t.ReviewReason = "verification repeatedly failed: " + checkDetail; t.RetryAt = e.now().Add(10*time.Minute); t.SupervisorSession = "" }
			if t.Status == state.Queued { e.nextPlan(t) }
		case Defer:
			if t.UncertainOperation == "" { t.WaitFor = "change" }
			t.Status = state.Blocked
			t.RetryAt = e.now().Add(10*time.Minute)
		case AskHuman:
			t.Status = state.WaitHuman
		}
		return nil
	})
}

// failedは結果不明のWorker操作を直接再試行せず、照合に回す。
func (e *Engine) failed(task state.Task, cause error, worker bool) error {
	return e.resolve(task, func(t *state.Task) error {
		t.Decision = "failed"
		t.LastError = cause.Error()
		if errors.Is(cause, ErrHandoffRequired) {
			t.Status = state.WaitHuman
			t.ReviewReason = cause.Error()
			t.RetryAt = time.Time{}
			return nil
		}
		t.Failures++
		if worker && t.UncertainOperation == "" && !errors.Is(cause, ErrNotStarted) { t.UncertainOperation = t.OperationID }
		t.Status = state.Review
		if worker && errors.Is(cause, ErrNotStarted) { t.Status = state.Retrying }
		if t.UncertainOperation != "" { t.Status = state.Reconcile }
		t.ReviewReason = "execution failure; inspect and replan"
		t.RetryAt = e.now().Add(backoff(t.Failures))
		if t.Failures >= e.attempts() { t.Status = state.Blocked; t.ReviewReason = "repeated failures; resume after recovery or independent investigation"; t.RetryAt = e.now().Add(10*time.Minute); t.SupervisorSession = "" }
		return nil
	})
}

func backoff(n int) time.Duration {
	if n < 1 { n = 1 }
	if n > 6 { n = 6 }
	return time.Duration(1<<uint(n-1)) * 5 * time.Second
}
