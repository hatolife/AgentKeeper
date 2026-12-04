package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

type workerFunc func(context.Context, state.Task) (WorkerResult, error)
func (f workerFunc) Run(c context.Context, t state.Task) (WorkerResult, error) { return f(c,t) }
type supervisorFunc func(context.Context, state.Task) (Decision, error)
func (f supervisorFunc) Review(c context.Context, t state.Task) (Decision, error) { return f(c,t) }
type checks struct { verify bool; reconcile bool }
func (c checks) Verify(context.Context, state.Task) (bool,string,error) { return c.verify,"verification evidence",nil }
func (c checks) Reconcile(context.Context, state.Task) (bool,string,error) { return c.reconcile,"reconciliation evidence",nil }

func makeEngine(t *testing.T, w Worker, s Supervisor, c Checks) *Engine {
	t.Helper()
	store, err := state.Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	t.Cleanup(func(){ store.Close() })
	now := time.Now()
	if err := store.Update(func(st *state.State) error {
		if err := st.Add(state.Task{ID:"a", Title:"A", Acceptance:"verified"},now); err != nil { return err }
		return st.Add(state.Task{ID:"b", Title:"B", Acceptance:"verified"},now)
	}); err != nil { t.Fatal(err) }
	return &Engine{Store:store, Worker:w, Supervisor:s, Checks:c, MaxAttempts:3, Now:func() time.Time { return now }}
}

func step(t *testing.T, e *Engine) {
	t.Helper()
	ok, err := e.Step(context.Background())
	if err != nil || !ok { t.Fatalf("step: %v %v",ok,err) }
}

func taskStatus(t *testing.T, e *Engine, id string, want state.Status) {
	t.Helper()
	s, err := e.Store.Snapshot()
	if err != nil || s.Tasks[id].Status != want { t.Fatalf("task %s: %+v %v",id,s.Tasks[id],err) }
}

func TestContinueReviewAndNext(t *testing.T) {
	count := 0
	e := makeEngine(t, workerFunc(func(_ context.Context, task state.Task)(WorkerResult,error){
		count++
		if count == 1 { return WorkerResult{SessionID:"session-a",Outcome:Continue,Progress:true},nil }
		if count == 2 && task.WorkerSession != "session-a" { t.Fatal("session lost") }
		return WorkerResult{Outcome:ReportedComplete,Progress:true},nil
	}), supervisorFunc(func(context.Context,state.Task)(Decision,error){
		return Decision{Action:Accept,Reason:"check acceptance"},nil
	}), checks{verify:true,reconcile:true})
	step(t,e)
	taskStatus(t,e,"a",state.Queued)
	step(t,e)
	taskStatus(t,e,"a",state.Review)
	step(t,e)
	taskStatus(t,e,"a",state.Completed)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"b",state.Completed)
	ok,err := e.Step(context.Background())
	if ok || err != nil { t.Fatalf("unexpected work: %v %v",ok,err) }
}

func TestUncertainOperationDoesNotRepeat(t *testing.T) {
	now := time.Now()
	e := makeEngine(t,workerFunc(func(_ context.Context, task state.Task)(WorkerResult,error){
		if task.ID == "a" { return WorkerResult{},errors.New("transport disconnected") }
		return WorkerResult{Outcome:ReportedComplete,Progress:true},nil
	}),supervisorFunc(func(_ context.Context, task state.Task)(Decision,error){
		if task.ID == "a" { return Decision{Action:Proceed,Instruction:"retry",Reason:"recover"},nil }
		return Decision{Action:Accept,Reason:"check"},nil
	}),checks{verify:true,reconcile:false})
	e.Now = func() time.Time { return now }
	step(t,e)
	taskStatus(t,e,"a",state.Reconcile)
	now = now.Add(time.Minute)
	step(t,e)
	taskStatus(t,e,"a",state.Blocked)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"b",state.Completed)
}

func TestUnverifiedCompletion(t *testing.T) {
	e := makeEngine(t,workerFunc(func(context.Context,state.Task)(WorkerResult,error){
		return WorkerResult{Outcome:ReportedComplete,Progress:true},nil
	}),supervisorFunc(func(context.Context,state.Task)(Decision,error){
		return Decision{Action:Accept,Reason:"check"},nil
	}),checks{verify:false})
	step(t,e)
	step(t,e)
	taskStatus(t,e,"a",state.Queued)
}

func TestHandoffDoesNotMarkUncertainOrStopOtherTasks(t *testing.T) {
	e := makeEngine(t,workerFunc(func(_ context.Context,task state.Task)(WorkerResult,error){
		if task.ID=="a" { return WorkerResult{},ErrHandoffRequired }
		return WorkerResult{Outcome:ReportedComplete},nil
	}),supervisorFunc(func(context.Context,state.Task)(Decision,error){
		return Decision{Action:Accept,Reason:"verified"},nil
	}),checks{verify:true})
	step(t,e)
	taskStatus(t,e,"a",state.WaitHuman)
	st,err := e.Store.Snapshot()
	if err!=nil || st.Tasks["a"].UncertainOperation!="" { t.Fatalf("unexpected uncertainty: %+v %v",st,err) }
	step(t,e)
	step(t,e)
	taskStatus(t,e,"b",state.Completed)
}
