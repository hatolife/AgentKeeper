package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

// TestRestartReconcileAndContinueは強制終了後に副作用を照合して継続することを検証する。
func TestRestartReconcileAndContinue(t *testing.T){
	dir:=t.TempDir()
	now:=time.Now()
	store,err:=state.Open(dir)
	if err!=nil{t.Fatal(err)}
	var interrupted state.Task
	if err:=store.Update(func(st *state.State)error{
		if err:=st.Add(state.Task{ID:"first",Title:"first",Acceptance:"verified",WorkerSession:"saved-session"},now);err!=nil{return err}
		if err:=st.Add(state.Task{ID:"next",Title:"next",Acceptance:"verified",Dependencies:[]string{"first"}},now);err!=nil{return err}
		var err error
		interrupted,err=st.Claim(now)
		return err
	});err!=nil{t.Fatal(err)}
	if err:=store.Close();err!=nil{t.Fatal(err)}
	store,err=state.Open(dir)
	if err!=nil{t.Fatal(err)}
	defer store.Close()
	if err:=store.Update(func(st *state.State)error{st.Recover(now);return nil});err!=nil{t.Fatal(err)}
	runs,reviews:=0,0
	e:=&Engine{Store:store,MaxAttempts:3,Now:func()time.Time{return now},Checks:checks{verify:true,reconcile:true}}
	e.Worker=workerFunc(func(_ context.Context,task state.Task)(WorkerResult,error){
		runs++
		if task.UncertainOperation!=""{t.Fatal("unreconciled operation executed")}
		if task.ID=="first" && task.WorkerSession!="saved-session"{t.Fatal("session lost on restart")}
		return WorkerResult{Outcome:ReportedComplete,Report:"fake done"},nil
	})
	e.Supervisor=supervisorFunc(func(_ context.Context,task state.Task)(Decision,error){
		reviews++
		if reviews==1{
			if task.UncertainOperation!=interrupted.OperationID || runs!=0{t.Fatal("recovery must precede worker")}
			return Decision{Action:Proceed,Instruction:"continue after reconciliation",Reason:"reconcile first"},nil
		}
		return Decision{Action:Accept,Reason:"verified"},nil
	})
	step(t,e)
	taskStatus(t,e,"first",state.Queued)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"first",state.Completed)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"next",state.Completed)
	if runs!=2 || reviews!=3{t.Fatalf("unexpected executions: %d %d",runs,reviews)}
}

// TestUnavailableAgentDoesNotStarveQueueは実行前の障害で独立タスクを止めないことを検証する。
func TestUnavailableAgentDoesNotStarveQueue(t *testing.T){
	now:=time.Now()
	unavailable:=true
	e:=makeEngine(t,workerFunc(func(_ context.Context,task state.Task)(WorkerResult,error){
		if task.ID=="a" && unavailable{return WorkerResult{},errors.Join(ErrNotStarted,errors.New("endpoint unavailable"))}
		return WorkerResult{Outcome:ReportedComplete,Report:"done"},nil
	}),supervisorFunc(func(context.Context,state.Task)(Decision,error){return Decision{Action:Accept,Reason:"verified"},nil}),checks{verify:true})
	e.Now=func()time.Time{return now}
	step(t,e)
	taskStatus(t,e,"a",state.Retrying)
	st,err:=e.Store.Snapshot()
	if err!=nil || st.Tasks["a"].UncertainOperation!="" || !st.Tasks["a"].RetryAt.After(now){t.Fatal("pre-start failure misclassified")}
	step(t,e)
	step(t,e)
	taskStatus(t,e,"b",state.Completed)
	unavailable=false
	now=now.Add(time.Minute)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"a",state.Completed)
}

// TestRetryBackoffAndFalseCompletionは利用枠復旧と誤完了拒否を検証する。
func TestRetryBackoffAndFalseCompletion(t *testing.T){
	now:=time.Now()
	limited:=true
	e:=makeEngine(t,workerFunc(func(_ context.Context,task state.Task)(WorkerResult,error){
		if task.ID=="a" && limited{return WorkerResult{Outcome:Retry,Report:"fake quota exhausted"},nil}
		return WorkerResult{Outcome:ReportedComplete,Report:"claimed done"},nil
	}),supervisorFunc(func(context.Context,state.Task)(Decision,error){return Decision{Action:Accept,Reason:"agent believes complete"},nil}),checks{verify:false})
	e.Now=func()time.Time{return now}
	step(t,e)
	taskStatus(t,e,"a",state.Retrying)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"b",state.Queued)
	limited=false
	now=now.Add(time.Minute)
	step(t,e)
	step(t,e)
	taskStatus(t,e,"a",state.Blocked)
	st,err:=e.Store.Snapshot()
	if err!=nil || st.Tasks["a"].Instruction=="" || !st.Tasks["a"].RetryAt.After(now){t.Fatal("verification failure not actionable")}
}


// TestCancellationBeforeExternalOperationはclaim直後の停止で外部処理を開始しないことを確認する。
func TestCancellationBeforeExternalOperation(t *testing.T){
	ctx,cancel:=context.WithCancel(context.Background())
	defer cancel()
	calls:=0
	e:=makeEngine(t,workerFunc(func(context.Context,state.Task)(WorkerResult,error){
		calls++
		return WorkerResult{Outcome:ReportedComplete},nil
	}),supervisorFunc(func(context.Context,state.Task)(Decision,error){
		calls++
		return Decision{Action:Accept,Reason:"proof"},nil
	}),checks{verify:true})
	e.OnStart=func(state.Task){cancel()}
	worked,err:=e.Step(ctx)
	if !worked||err!=nil||calls!=0{t.Fatalf("stop before call: %v %v %d",worked,err,calls)}
	st,err:=e.Store.Snapshot()
	if err!=nil||st.Tasks["a"].Status!=state.Retrying||st.Tasks["a"].UncertainOperation!=""{t.Fatalf("unexpected state after stop: %+v %v",st.Tasks["a"],err)}
}

type cancelChecks struct{calls *int}
func(c cancelChecks) Verify(context.Context,state.Task)(bool,string,error){*c.calls++;return true,"verified",nil}
func(c cancelChecks) Reconcile(context.Context,state.Task)(bool,string,error){*c.calls++;return true,"reconciled",nil}

// TestCancellationBeforeVerificationはSupervisor応答と検証開始の間の停止を確認する。
func TestCancellationBeforeVerification(t *testing.T){
	ctx,cancel:=context.WithCancel(context.Background())
	defer cancel()
	e:=makeEngine(t,workerFunc(func(context.Context,state.Task)(WorkerResult,error){
		return WorkerResult{Outcome:ReportedComplete,Report:"done"},nil
	}),supervisorFunc(func(context.Context,state.Task)(Decision,error){
		cancel()
		return Decision{Action:Accept,Reason:"proof"},nil
	}),checks{verify:true})
	calls:=0
	e.Checks=cancelChecks{calls:&calls}
	step(t,e)
	worked,err:=e.Step(ctx)
	if !worked||err!=nil||calls!=0{t.Fatalf("verification after stop: %v %v %d",worked,err,calls)}
	taskStatus(t,e,"a",state.Review)
}

func TestDecisionRecovery(t *testing.T){
	dir:=t.TempDir()
	s,err:=state.Open(dir)
	if err!=nil{t.Fatal(err)}
	now:=time.Now()
	if err=s.Update(func(st *state.State)error{
		if err:=st.Add(state.Task{ID:"x",Title:"x",Acceptance:"ok"},now);err!=nil{return err}
		_,err:=st.Claim(now)
		return err
	});err!=nil{t.Fatal(err)}
	if err=s.Update(func(st *state.State)error{st.Recover(now);st.Recover(now);return nil});err!=nil{t.Fatal(err)}
	if err=s.Close();err!=nil{t.Fatal(err)}
	st,err:=state.ReadSnapshot(dir)
	if err!=nil||len(st.History)!=1{t.Fatal(err,st.History)}
	v:=st.History[0]
	if v.Input==""||v.Operation==""||v.Operation!=st.Tasks["x"].UncertainOperation||v.To!=state.Reconcile||v.Reason==""{t.Fatal(v)}
}
