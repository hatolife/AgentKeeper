package engine

import (
	"context"
	"errors"
	"github.com/hatolife/AgentKeeper/internal/state"
	"testing"
	"time"
)

type probeChecks struct {
	checks
	fp  string
	err error
}

func (p *probeChecks) Progress(context.Context, state.Task) (string, error) { return p.fp, p.err }
func TestConditionalWake(t *testing.T) {
	p := &probeChecks{err: errors.New("missing")}
	calls := 0
	e := makeEngine(t, workerFunc(func(context.Context, state.Task) (WorkerResult, error) {
		calls++
		return WorkerResult{Outcome: Continue}, nil
	}), supervisorFunc(func(context.Context, state.Task) (Decision, error) { t.Fatal("unexpected AI"); return Decision{}, nil }), p)
	e.Eligible = func(t state.Task) bool { return t.ID == "a" }
	now := e.now()
	e.Now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		step(t, e)
	}
	now = now.Add(time.Hour)
	step(t, e)
	st, _ := e.Store.Snapshot()
	a := st.Tasks["a"]
	if a.NoProgress != 0 || a.MeasurementFailures != 3 || a.Status != state.Blocked || calls != 3 {
		t.Fatal(a)
	}
	p.fp, p.err = "new", nil
	now = now.Add(time.Hour)
	step(t, e)
	taskStatus(t, e, "a", state.Review)
}
func TestPlanBudget(t *testing.T) {
	e := Engine{}
	a := state.Task{WorkerSession: "old", Status: state.Queued}
	for i := 0; i < 3; i++ {
		e.nextPlan(&a)
		if a.Status != state.Queued || a.Replans != i+1 {
			t.Fatal(a)
		}
	}
	e.nextPlan(&a)
	if a.Status != state.Blocked || a.WorkerSession != "" {
		t.Fatal(a)
	}
}
