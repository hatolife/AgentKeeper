package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/engine"
	"github.com/hatolife/AgentKeeper/internal/state"
)

type transportFunc func(context.Context,Request)(Result,error)
func (f transportFunc) Run(c context.Context,r Request)(Result,error) { return f(c,r) }

func TestHandoffContext(t *testing.T) {
	s,err := state.Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	defer s.Close()
	now := time.Now()
	if err := s.Update(func(st *state.State)error {
		return st.Add(state.Task{ID:"x",Title:"test",Objective:"original-goal",Acceptance:"trusted-check",LastReport:"last-report",WorkerProfile:"old-profile",WorkerSession:"old-session",SupervisorProfile:"review-profile",SupervisorSession:"review-session"},now)
	}); err != nil { t.Fatal(err) }
	var task state.Task
	claim := func(){
		t.Helper()
		if err := s.Update(func(st *state.State)error { var err error; task,err = st.Claim(now); return err }); err != nil { t.Fatal(err) }
	}
	claim()
	calls := 0
	a := Adapter{ProfileID:"new-profile",Store:s,Workspace:func(state.Task)(string,error){ return "/tmp",nil },Transport:transportFunc(func(_ context.Context,r Request)(Result,error){
		calls++
		if r.SessionID != "" { t.Fatal("reused old session") }
		for _,v := range []string{"original-goal","trusted-check","last-report","handoff-note"} { if !strings.Contains(r.Prompt,v) { t.Fatalf("lost context %s",v) } }
		for _,v := range []string{"old-session","review-session","old-profile","review-profile"} { if strings.Contains(r.Prompt,v) { t.Fatalf("leaked session metadata %s",v) } }
		if err := r.OnSession("new-session"); err != nil { return Result{},err }
		return Result{SessionID:"new-session",Message:`{"outcome":"continue","report":"new report","recommendation":"","progress":true}`},nil
	})}
	if _,err := a.Run(context.Background(),task); !errors.Is(err,engine.ErrHandoffRequired) || calls != 0 { t.Fatalf("unexpected profile result: %v",err) }
	if err := s.Update(func(st *state.State)error {
		if err := st.Resolve(task.ID,task.OperationID,now,func(t *state.Task)error{ t.Status=state.Queued; return nil }); err != nil { return err }
		return st.Handoff("x","worker","handoff-note",now)
	}); err != nil { t.Fatal(err) }
	claim()
	if _,err := a.Run(context.Background(),task); err != nil { t.Fatal(err) }
	st,err := s.Snapshot()
	if err != nil { t.Fatal(err) }
	got := st.Tasks["x"]
	if calls != 1 || got.WorkerSession != "new-session" || got.WorkerProfile != "new-profile" || len(got.SessionHistory)!=1 || got.SessionHistory[0].SessionID!="old-session" || got.SupervisorSession!="review-session" { t.Fatalf("handoff: %+v",got) }
}

func TestCommandTransport(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root,"workspace")
	home := filepath.Join(root,"home")
	for _,d := range []string{workspace,home} { if err:=os.Mkdir(d,0700);err!=nil{t.Fatal(err)} }
	script := filepath.Join(root,"bridge")
	t.Setenv("OPENAI_API_KEY","secret")
	t.Setenv("DISCORD_BOT_TOKEN","secret")
	data := `#!/bin/sh
set -eu
test -z "${OPENAI_API_KEY:-}"
test -z "${DISCORD_BOT_TOKEN:-}"
test -n "$XDG_DATA_HOME"
read -r req
case "$req" in *'"session_id":"ses_external"'*) ;; *) exit 3;; esac
case "$req" in *'"model":"example-model"'*) ;; *) exit 4;; esac
printf '%s\n' '{"type":"session","session_id":"ses_external"}' '{"type":"activity","activity":"running"}' '{"type":"result","message":{"outcome":"continue"}}'
`
	if err := os.WriteFile(script,[]byte(data),0700);err!=nil{t.Fatal(err)}
	c := Command{Executable:script,Home:home,Provider:"example",Model:"example-model"}
	session,activity := false,false
	r,err := c.Run(context.Background(),Request{Role:Worker,Workspace:workspace,SessionID:"ses_external",Prompt:"test",Schema:[]byte("{}"),OnSession:func(id string)error{session=id=="ses_external";return nil},OnActivity:func(string){activity=true}})
	if err != nil || !session || !activity || r.SessionID!="ses_external" || r.Message!=`{"outcome":"continue"}` { t.Fatalf("command: %+v %v",r,err) }
	for _,bad := range []string{
		`{"type":"session","session_id":"wrong"}`,
		`{"type":"result","message":{}}`,
		"{\"type\":\"session\",\"session_id\":\"ses_external\"}\n{\"type\":\"result\",\"message\":{}}\n{\"type\":\"activity\"}",
	}{
		if _,err := readCommandEvents(strings.NewReader(bad),Request{SessionID:"ses_external"});err==nil{t.Fatalf("accepted %s",bad)}
	}
}

func TestSupervisorDelegationPrompt(t *testing.T){
	store,err:=state.Open(t.TempDir())
	if err!=nil{t.Fatal(err)}
	defer store.Close()
	now:=time.Now()
	var task state.Task
	if err:=store.Update(func(st *state.State)error{
		if err:=st.Add(state.Task{ID:"delegate",Title:"test",Acceptance:"test"},now);err!=nil{return err}
		v:=st.Tasks["delegate"]
		v.Status=state.Review
		st.Tasks[v.ID]=v
		task,err=st.Claim(now)
		return err
	});err!=nil{t.Fatal(err)}
	a:=Adapter{Store:store,Workspace:func(state.Task)(string,error){return "/tmp",nil},Transport:transportFunc(func(_ context.Context,r Request)(Result,error){
		if r.Role!=Supervisor{t.Fatal("wrong role")}
		for _,v:=range []string{"読み取り専用","実装・ファイル変更はWorkerの担当","proceedと具体的なWorker向けinstruction","必要な再試験はWorkerに委任"}{if !strings.Contains(r.Prompt,v){t.Fatalf("missing delegation rule: %s",v)}}
		if err:=r.OnSession("review-session");err!=nil{return Result{},err}
		return Result{SessionID:"review-session",Message:`{"action":"proceed","instruction":"delegate","reason":"worker can proceed"}`},nil
	})}
	if d,err:=a.Review(context.Background(),task);err!=nil || d.Action!=engine.Proceed{t.Fatalf("review: %+v %v",d,err)}
}
