package engine

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

// TestFakeQueueEnduranceはセッション再開・独立レビュー・依存順序・永続復旧を多数回反復する。
func TestFakeQueueEndurance(t *testing.T) {
	const count=64
	dir:=t.TempDir()
	now:=time.Now()
	store,err:=state.Open(dir)
	if err!=nil{t.Fatal(err)}
	defer func(){store.Close()}()
	if err:=store.Update(func(st *state.State)error{
		for i:=0;i<count;i++{
			task:=state.Task{ID:fmt.Sprintf("task-%03d",i),Title:"fake task",Acceptance:"verified"}
			if i>0{task.Dependencies=[]string{fmt.Sprintf("task-%03d",i-1)}}
			if err:=st.Add(task,now);err!=nil{return err}
		}
		return nil
	});err!=nil{t.Fatal(err)}
	runs,reviews:=0,0
	e:=&Engine{Store:store,MaxAttempts:3,Now:func()time.Time{return now},Checks:checks{verify:true,reconcile:true}}
	e.Worker=workerFunc(func(_ context.Context,task state.Task)(WorkerResult,error){
		runs++
		if task.ID!=fmt.Sprintf("task-%03d",reviews){t.Fatalf("unexpected dependency order: %s",task.ID)}
		id:="worker-"+task.ID
		if task.WorkerSession==""{return WorkerResult{SessionID:id,Outcome:Continue,Report:"fake progress"},nil}
		if task.WorkerSession!=id{t.Fatal("wrong resumed session")}
		return WorkerResult{SessionID:id,Outcome:ReportedComplete,Report:"fake done"},nil
	})
	e.Supervisor=supervisorFunc(func(_ context.Context,task state.Task)(Decision,error){
		if task.ID!=fmt.Sprintf("task-%03d",reviews)||task.WorkerSession!="worker-"+task.ID{t.Fatal("wrong review context")}
		reviews++
		return Decision{SessionID:"supervisor-"+task.ID,Action:Accept,Reason:"independent check"},nil
	})
	runtime.GC()
	var before,after runtime.MemStats
	runtime.ReadMemStats(&before)
	start:=time.Now()
	for i:=0;i<count;i++{
		step(t,e)
		step(t,e)
		step(t,e)
		taskStatus(t,e,fmt.Sprintf("task-%03d",i),state.Completed)
		if (i+1)%16==0 {
			if err:=store.Close();err!=nil{t.Fatal(err)}
			store,err=state.Open(dir)
			if err!=nil{t.Fatal(err)}
			e.Store=store
		}
	}
	ok,err:=e.Step(context.Background())
	if err!=nil||ok||runs!=2*count||reviews!=count{t.Fatalf("unexpected terminal state: %v %v %d %d",ok,err,runs,reviews)}
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("fake tasks=%d worker=%d review=%d elapsed=%v heap_before=%d heap_after=%d goroutines=%d",count,runs,reviews,time.Since(start),before.HeapAlloc,after.HeapAlloc,runtime.NumGoroutine())
}
