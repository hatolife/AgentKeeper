package control

import (
	"context"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestStopAndResume(t *testing.T){
	dir:=t.TempDir()
	store,err:=state.Open(dir)
	if err!=nil{t.Fatal(err)}
	c:=&Controller{Store:store}
	ctx,finish:=c.Begin(context.Background())
	defer finish()
	if _,err:=c.Apply("pause",time.Now());err!=nil || ctx.Err()!=nil{t.Fatalf("pause interrupted operation: %v",err)}
	if _,err:=c.Apply("stop",time.Now());err!=nil || ctx.Err()==nil{t.Fatalf("stop did not cancel: %v",err)}
	if err:=store.Close();err!=nil{t.Fatal(err)}
	store,err=state.Open(dir)
	if err!=nil{t.Fatal(err)}
	defer store.Close()
	c.Store=store
	st,err:=store.Snapshot()
	if err!=nil || !st.Paused{t.Fatal("stop not persisted")}
	if _,err:=c.Apply("resume",time.Now());err!=nil{t.Fatal(err)}
	st,err=store.Snapshot()
	if err!=nil || st.Paused{t.Fatal("resume failed")}
}

func TestWatch(t *testing.T){
	w:=&Watch{}
	now:=time.Now()
	task:=state.Task{ID:"one",OperationID:"first"}
	w.Start(task,now)
	if n:=w.Tick(now.Add(4*time.Minute),5*time.Minute);len(n)!=0{t.Fatal("early warning")}
	if n:=w.Tick(now.Add(5*time.Minute),5*time.Minute);len(n)!=1 || n[0].Kind!="no_activity"{t.Fatalf("warning: %+v",n)}
	if n:=w.Tick(now.Add(6*time.Minute),5*time.Minute);len(n)!=0{t.Fatal("duplicate warning")}
	w.Activity("wrong",now.Add(7*time.Minute))
	if n:=w.Tick(now.Add(7*time.Minute),5*time.Minute);len(n)!=0{t.Fatal("wrong task activity accepted")}
	w.Activity("one",now.Add(8*time.Minute))
	if n:=w.Tick(now.Add(8*time.Minute),5*time.Minute);len(n)!=1 || n[0].Kind!="activity_resumed"{t.Fatalf("recovery: %+v",n)}
	w.Finish(task,now.Add(9*time.Minute))
	w.Pulse(now.Add(59*time.Minute))
	if n:=w.Tick(now.Add(time.Hour),5*time.Minute);len(n)!=0{t.Fatal("idle reported as stalled")}
	if n:=w.Tick(now.Add(65*time.Minute),5*time.Minute);len(n)!=1 || n[0].Kind!="controller_no_activity"{t.Fatalf("controller stall: %+v",n)}
	w.Pulse(now.Add(66*time.Minute))
	if n:=w.Tick(now.Add(66*time.Minute),5*time.Minute);len(n)!=1 || n[0].Kind!="controller_resumed"{t.Fatalf("controller recovery: %+v",n)}
}
