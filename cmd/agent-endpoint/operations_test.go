package main

import (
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
	"github.com/hatolife/AgentKeeper/internal/worktree"
)

func TestFixedCommit(t *testing.T){
	ctx:=context.Background()
	root:=t.TempDir()
	repo:=filepath.Join(root,"repo")
	if err:=os.Mkdir(repo,0700);err!=nil{t.Fatal(err)}
	for _,args:=range [][]string{{"init","-q"},{"commit","--allow-empty","-qm","initial"}}{if _,err:=fixedGit(ctx,repo,args...);err!=nil{t.Fatal(args,err)}}
	dir,err:=(worktree.Manager{Repository:repo,Root:filepath.Join(root,"trees")}).Ensure(ctx,"fixture");if err!=nil{t.Fatal(err)}
	if err:=os.WriteFile(filepath.Join(dir,"stage"),[]byte("test"),0600);err!=nil{t.Fatal(err)}
	if err:=os.WriteFile(filepath.Join(dir,"unselected"),[]byte("not staged"),0600);err!=nil{t.Fatal(err)}
	q:=operationRequest{Kind:"git_commit",Paths:[]string{"stage"},Message:"fixture"}
	if _,err:=(operationPolicy{}).execute(ctx,dir,q);err==nil{t.Fatal("disabled operation accepted")}
	if _,err:=commitFiles(ctx,dir,[]string{"../escape"},"bad");err==nil{t.Fatal("traversal accepted")}
	p:=operationPolicy{gitCommit:true,gitRepository:repo}
	if err:=verifyProjectWorktree(ctx,filepath.Join(root,"other"),dir);err==nil{t.Fatal("unrelated repository accepted")}
	if _,err:=p.execute(ctx,dir,q);err!=nil{t.Fatal(err)}
	out,err:=fixedGit(ctx,dir,"show","--format=","--name-only","HEAD");if err!=nil||strings.TrimSpace(string(out))!="stage"{t.Fatal(string(out),err)}
	if _,err:=fixedGit(ctx,dir,"add","--","unselected");err!=nil{t.Fatal(err)}
	if _,err:=commitFiles(ctx,dir,[]string{"unselected"},"bad");err==nil{t.Fatal("staged changes accepted")}
	if _,err:=fixedGit(ctx,dir,"reset","--quiet","HEAD","--","unselected");err!=nil{t.Fatal(err)}
	if _,err:=fixedGit(ctx,dir,"config","filter.fixture.clean","touch "+filepath.Join(dir,"unexpected"));err!=nil{t.Fatal(err)}
	if _,err:=commitFiles(ctx,dir,[]string{"unselected"},"bad");err==nil{t.Fatal("filter accepted")}
	if _,err:=os.Stat(filepath.Join(dir,"unexpected"));!os.IsNotExist(err){t.Fatal("unexpected filter execution")}
}

func TestOperationValidation(t *testing.T){
	for _,s:=range []string{
		`{"kind":"git_commit","paths":["x"],"message":"x","extra":true}`,
		`{"kind":"git_commit","paths":["x"],"message":"x","message":"y"}`,
		`{"kind":"hardware_status","id":null}`,
		`{"kind":"hardware_status","id":"id"}{}`,
		`{"kind":"shell","command":"true"}`,
	}{if _,err:=parseOperation(s);err==nil{t.Fatal(s)}}
	dir:=t.TempDir()
	if err:=os.Symlink("/etc/passwd",filepath.Join(dir,"link"));err!=nil{t.Fatal(err)}
	if f,err:=openArtifact(dir,"link");err==nil{f.Close();t.Fatal("symlink accepted")}
}

func TestFixedHardware(t *testing.T){
	dir:=t.TempDir();sock:=filepath.Join(dir,"hil.sock")
	l,err:=net.Listen("unix",sock);if err!=nil{t.Fatal(err)};defer l.Close()
	got:=make(chan map[string]any,1)
	go func(){
		c,err:=l.Accept();if err!=nil{return};defer c.Close()
		var req map[string]any
		if json.NewDecoder(c).Decode(&req)!=nil{return}
		got<-req
		json.NewEncoder(c).Encode(map[string]any{"record":map[string]any{"request":map[string]any{"id":"id","device":"fixture","action":"flash","artifact_sha256":req["artifact_sha256"]},"state":"succeeded","output":"fixture"}})
	}()
	if err:=os.WriteFile(filepath.Join(dir,"fw"),[]byte("firmware"),0600);err!=nil{t.Fatal(err)}
	ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
	p:=operationPolicy{hardwareSocket:sock}
	r:=p.apply(ctx,dir,`{"outcome":"operation_required","report":"flash","recommendation":"{\"kind\":\"hardware_execute\",\"id\":\"id\",\"device\":\"fixture\",\"action\":\"flash\",\"artifact\":\"fw\"}","progress":false}`)
	result,err:=agent.DecodeWorkerResult(r);if err!=nil||result.Outcome!=engine.Continue||!strings.Contains(result.Report,"HIL id succeeded"){t.Fatal(r,err)}
	req:=<-got
	if req["method"]!="execute"||req["artifact"]!="ZmlybXdhcmU="||req["artifact_sha256"]==""{t.Fatal(req)}
}

