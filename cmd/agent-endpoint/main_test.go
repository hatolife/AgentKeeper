package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/engine"
)

type fake struct{calls chan agent.Request}
func(f fake)Run(ctx context.Context,r agent.Request)(agent.Result,error){
	f.calls<-r
	if err:=r.OnSession("session-id");err!=nil{return agent.Result{},err}
	r.OnActivity("test")
	return agent.Result{SessionID:"session-id",Message:`{"outcome":"continue"}`},nil
}

func TestEndpoint(t *testing.T){
	root:=t.TempDir();workspace:=filepath.Join(root,"task")
	if err:=os.MkdirAll(filepath.Join(workspace,".git"),0700);err!=nil{t.Fatal(err)}
	f:=fake{calls:make(chan agent.Request,3)}
	e:=endpoint{role:agent.Worker,provider:"example",model:"m",root:root,transport:f}
	for _,tc:=range []struct{role agent.Role;provider,dir string;valid bool}{{agent.Worker,"example",workspace,true},{agent.Supervisor,"example",workspace,false},{agent.Worker,"other",workspace,false},{agent.Worker,"example",t.TempDir(),false}}{
		a,b:=net.Pipe();done:=make(chan struct{})
		go func(){defer close(done);e.handle(context.Background(),a)}()
		_ = b.SetDeadline(time.Now().Add(time.Second))
		if err:=json.NewEncoder(b).Encode(request{Version:1,Role:tc.role,Workspace:tc.dir,Provider:tc.provider,Model:"m",SessionID:"session-id",Prompt:"work",Schema:json.RawMessage(`{}`)});err!=nil{t.Fatal(err)}
		s:=bufio.NewScanner(b);var result string
		for s.Scan(){result+=s.Text()+"\n"};b.Close();<-done
		if strings.Contains(result,`"type":"result"`)!=tc.valid{t.Fatalf("result: %s",result)}
	}
	if len(f.calls)!=1{t.Fatal("unexpected execution")}
	if r:=<-f.calls;r.SessionID!="session-id"||r.Workspace!=workspace{t.Fatal("context lost")}
}

// resumeOnlyは既存セッションの開始イベントが省略される場合を再現する。
type resumeOnly struct{unavailable bool}
func(f resumeOnly)Run(_ context.Context,r agent.Request)(agent.Result,error){
	if f.unavailable{return agent.Result{},engine.ErrNotStarted}
	return agent.Result{SessionID:r.SessionID,Message:`{"outcome":"continue"}`},nil
}

func TestResumeWithoutStartEvent(t *testing.T){
	root:=t.TempDir();workspace:=filepath.Join(root,"task")
	if err:=os.MkdirAll(filepath.Join(workspace,".git"),0700);err!=nil{t.Fatal(err)}
	for _,unavailable:=range []bool{false,true}{
		e:=endpoint{role:agent.Worker,provider:"example",model:"m",root:root,transport:resumeOnly{unavailable:unavailable}}
		a,b:=net.Pipe();done:=make(chan struct{})
		go func(){defer close(done);e.handle(context.Background(),a)}()
		_ = b.SetDeadline(time.Now().Add(time.Second))
		if err:=json.NewEncoder(b).Encode(request{Version:1,Role:agent.Worker,Workspace:workspace,Provider:"example",Model:"m",SessionID:"session-id",Prompt:"work",Schema:json.RawMessage(`{}`)});err!=nil{t.Fatal(err)}
		s:=bufio.NewScanner(b);var result string
		for s.Scan(){result+=s.Text()+"\n"};b.Close();<-done
		if unavailable{if !strings.Contains(result,`"type":"not_started"`){t.Fatal(result)}}else if !strings.Contains(result,`"session_id":"session-id"`)||!strings.Contains(result,`"type":"result"`){t.Fatal(result)}
	}
}
