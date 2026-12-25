package engine

import (
	"context"
	"fmt"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/state"
)

type changingChecks struct {
	checks
	version int
}

// Progressは検証結果が同じでも毎回差分が変わる状況を再現する。
func (c *changingChecks) Progress(context.Context, state.Task) (string, error) {
	c.version++
	return fmt.Sprint(c.version), nil
}

// TestChangingDiffCannotHideFailuresは独立検証の連続失敗と後続の実行を確認する。
func TestChangingDiffCannotHideFailures(t *testing.T) {
	c := &changingChecks{}
	runs := map[string]int{}
	e := makeEngine(t, workerFunc(func(_ context.Context, task state.Task) (WorkerResult, error) {
		runs[task.ID]++
		return WorkerResult{Outcome: ReportedComplete}, nil
	}), supervisorFunc(func(context.Context, state.Task) (Decision, error) {
		return Decision{Action: Accept, Reason: "candidate"}, nil
	}), c)
	for i := 0; i < 12; i++ {
		step(t, e)
	}
	st, err := e.Store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		task := st.Tasks[id]
		if runs[id] != 3 || task.VerificationFailures != 3 || task.Status != state.Blocked || !task.RetryAt.After(e.now()) {
			t.Fatalf("%s runs=%d task=%+v", id, runs[id], task)
		}
	}
}

// TestBusyWorkerYieldsは継続要求だけでも同順位のタスクが実行されることを確認する。
func TestBusyWorkerYields(t *testing.T) {
	var order string
	e := makeEngine(t, workerFunc(func(_ context.Context, task state.Task) (WorkerResult, error) {
		order += task.ID
		return WorkerResult{Outcome: Continue}, nil
	}), supervisorFunc(func(context.Context, state.Task) (Decision, error) { return Decision{}, nil }), &changingChecks{})
	for i := 0; i < 7; i++ {
		step(t, e)
	}
	if order != "aaabbba" {
		t.Fatal(order)
	}
}
