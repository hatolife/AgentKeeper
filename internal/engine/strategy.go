package engine

import (
	"context"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

// nextPlanは親の予算内で別方式、独立調査、分割の順に進める。
func (e *Engine) nextPlan(t *state.Task) {
	plans := []string{"前の方法を繰り返さず別方式を試してください。", "新規セッションで原因を独立調査し、結果を報告してください。", "作業を小さな検証可能な単位に分割し、最初の単位を確認してください。"}
	if t.Replans >= len(plans) || t.Replans >= e.attempts() {
		t.Status = state.Blocked
		t.WaitFor = "change"
		t.RetryAt = e.now().Add(10 * time.Minute)
		return
	}
	if t.Replans == 1 {
		t.WorkerSession = ""
	}
	t.Instruction = plans[t.Replans] + " " + t.Instruction
	t.Replans++
}

// probeは条件が変わるまでモデルを呼ばず、信頼済みの計測だけを行う。
func (e *Engine) probe(ctx context.Context, task state.Task) error {
	changed := false
	var observed string
	if p, ok := e.Checks.(ProgressChecks); ok {
		fp, err := p.Progress(ctx, task)
		if err == nil {
			observed = fp
		}
		changed = err == nil && fp != "" && (task.MeasurementFailures > 0 || fp != task.ProgressFingerprint)
	}
	if !changed && (task.VerificationFailures > 0 || task.VerificationUnavailable > 0) && ctx.Err() == nil {
		ok, detail, err := e.Checks.Verify(ctx, task)
		if err == nil && detail != state.Unavailable {
			changed = ok || task.VerificationUnavailable > 0
			if f := state.ParseFinding(detail); f != nil && task.Finding != nil {
				old := task.Finding
				changed = changed || old.ID != f.ID || old.Class != f.Class || *old.Remaining != *f.Remaining || *old.Retryable != *f.Retryable
			}
		}
	}
	return e.resolve(task, func(t *state.Task) error {
		t.Decision = "probe"
		if changed && ctx.Err() == nil {
			if observed != "" {
				t.ProgressFingerprint = observed
			}
			t.Status = state.Review
			t.WaitFor = ""
			t.ReviewReason = "条件が変化しました。別方式、独立調査、分割を順に評価してください。"
			t.Replans = 0
			t.NoProgress = 0
			t.VerificationFailures = 0
			t.MeasurementFailures = 0
			t.VerificationUnavailable = 0
		} else {
			t.Status = state.Blocked
			t.RetryAt = e.now().Add(10 * time.Minute)
		}
		return nil
	})
}
