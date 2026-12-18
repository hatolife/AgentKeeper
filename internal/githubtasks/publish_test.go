package githubtasks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestPublish(t *testing.T){
	sha:=strings.Repeat("a",40)
	s,err:=New(Settings{Repository:"example/repo",Label:"ready",TrustedAuthors:[]string{"owner"},Publish:true,BaseBranch:"main"},"test")
	if err!=nil{t.Fatal(err)}
	raw:=`{"number":1,"title":"Task","state":"open","body":"## Acceptance\npass","user":{"login":"owner"},"labels":[{"name":"ready"}]}`
	var i issue
	if err:=json.Unmarshal([]byte(raw),&i);err!=nil{t.Fatal(err)}
	task,ok:=s.task(i)
	if !ok{t.Fatal("issue rejected")}
	task.Status=state.Completed
	task.VerifiedCommit=sha
	branch:=Branch(task.ID)
	pr:=fmt.Sprintf(`{"number":42,"head":{"ref":"%s","sha":"%s","repo":{"full_name":"example/repo"}},"base":{"ref":"main","repo":{"full_name":"example/repo"}}}`,branch,sha)
	created,changed:=false,false
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch{
		case r.Method=="GET" && r.URL.Path=="/repos/example/repo/issues/1":
			if changed{fmt.Fprint(w,strings.Replace(raw,"pass","changed",1));return}
			fmt.Fprint(w,raw)
		case r.Method=="GET" && r.URL.Path=="/repos/example/repo/pulls":
			if created{fmt.Fprint(w,"["+pr+"]");return}
			fmt.Fprint(w,"[]")
		case r.Method=="POST" && r.URL.Path=="/repos/example/repo/pulls":
			var body map[string]string
			if err:=json.NewDecoder(r.Body).Decode(&body);err!=nil || body["head"]!=branch || body["base"]!="main" || !strings.Contains(body["body"],sha){t.Error("invalid PR request");w.WriteHeader(400);return}
			if created{t.Error("duplicate PR");w.WriteHeader(409);return}
			created=true
			w.WriteHeader(201)
			fmt.Fprint(w,pr)
		default:t.Error("unexpected request");w.WriteHeader(400)
		}
	}))
	defer server.Close()
	s.base,s.client=server.URL,server.Client()
	count:=0
	push:=func(_ context.Context,t state.Task)error{count++;if t.VerifiedCommit!=sha{return fmt.Errorf("wrong commit")};return nil}
	for j:=0;j<2;j++{n,err:=s.Publish(context.Background(),task,push);if err!=nil || n!=42{t.Fatalf("publish: %d %v",n,err)}}
	if count!=1{t.Fatalf("push count: %d",count)}
	changed=true
	if _,err:=s.Publish(context.Background(),task,push);err==nil{t.Fatal("changed issue published")}
	task.Status=state.Queued
	if _,err:=s.Publish(context.Background(),task,push);err==nil{t.Fatal("unverified task published")}
}

func TestCleanRevision(t *testing.T){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git unavailable")}
	ctx:=context.Background()
	dir:=t.TempDir()
	id:="github:example/repo#1"
	for _,args:=range [][]string{{"init","-b",Branch(id)},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","--allow-empty","-m","initial"}}{
		if _,err:=gitOutput(ctx,dir,nil,args...);err!=nil{t.Fatal(err)}
	}
	sha,err:=CleanRevision(ctx,dir,id)
	if err!=nil || !commitPattern.MatchString(sha){t.Fatalf("clean: %s %v",sha,err)}
	if err:=os.WriteFile(filepath.Join(dir,"change"),[]byte("dirty"),0600);err!=nil{t.Fatal(err)}
	if _,err:=CleanRevision(ctx,dir,id);err==nil{t.Fatal("dirty worktree accepted")}
	if _,err:=CleanRevision(ctx,dir,"another");err==nil{t.Fatal("incorrect branch accepted")}
}

func TestBundle(t *testing.T){
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			testBundle(t, format)
		})
	}
}

func testBundle(t *testing.T, format string){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git unavailable")}
	ctx:=context.Background()
	dir:=t.TempDir()
	id:="github:example/repo#1"
	for _,args:=range [][]string{{"init","--object-format="+format,"-b",Branch(id)},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","--allow-empty","-m","initial"}}{
		if _,err:=gitOutput(ctx,dir,nil,args...);err!=nil{t.Fatal(err)}
	}
	sha,err:=CleanRevision(ctx,dir,id)
	if err!=nil{t.Fatal(err)}
	if !IncludesRevision(ctx,dir,sha) || IncludesRevision(ctx,dir,strings.Repeat("0",len(sha))) || (format=="sha256" && IncludesRevision(ctx,dir,sha[:40])){t.Fatal("dependency ancestry mismatch")}
	bare,ref,err:=prepareBundle(ctx,t.TempDir(),state.Task{ID:id,Workspace:dir},sha)
	if err!=nil{t.Fatal(err)}
	remote:=filepath.Join(t.TempDir(),"remote.git")
	if _,err:=gitOutput(ctx,bare,nil,"init","--bare","--object-format="+format,remote);err!=nil{t.Fatal(err)}
	if _,err:=gitOutput(ctx,bare,nil,"push","--",remote,sha+":"+ref);err!=nil{t.Fatal(err)}
	got,err:=gitOutput(ctx,remote,nil,"rev-parse",ref)
	if err!=nil || got!=sha{t.Fatalf("local push: %s %v",got,err)}
	if _,_,err:=prepareBundle(ctx,t.TempDir(),state.Task{ID:id,Workspace:dir},strings.Repeat("0",len(sha)));err==nil{t.Fatal("incorrect revision accepted")}
}


func TestCleanRevisionDisablesFSMonitor(t *testing.T){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git unavailable")}
	ctx:=context.Background()
	dir:=t.TempDir()
	id:="test"
	for _,args:=range [][]string{{"init","-b",Branch(id)},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","--allow-empty","-m","initial"}}{
		if _,err:=gitOutput(ctx,dir,nil,args...);err!=nil{t.Fatal(err)}
	}
	marker:=filepath.Join(dir,".git","fsmonitor-ran")
	hook:=filepath.Join(dir,".git","monitor.sh")
	if err:=os.WriteFile(hook,[]byte("#!/bin/sh\nprintf monitor > "+marker+"\n"),0700);err!=nil{t.Fatal(err)}
	if _,err:=gitOutput(ctx,dir,nil,"config","core.fsmonitor",hook);err!=nil{t.Fatal(err)}
	if _,err:=CleanRevision(ctx,dir,id);err!=nil{t.Fatal(err)}
	if _,err:=os.Stat(marker);!os.IsNotExist(err){t.Fatal("fsmonitor executed by controller")}
}


func TestCleanRevisionRejectsHiddenIndexChanges(t *testing.T){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git unavailable")}
	ctx:=context.Background()
	dir:=t.TempDir()
	id:="hidden"
	if _,err:=gitOutput(ctx,dir,nil,"init","-b",Branch(id));err!=nil{t.Fatal(err)}
	path:=filepath.Join(dir,"tracked")
	if err:=os.WriteFile(path,[]byte("committed"),0600);err!=nil{t.Fatal(err)}
	for _,args:=range [][]string{{"add","tracked"},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","-m","initial"}}{
		if _,err:=gitOutput(ctx,dir,nil,args...);err!=nil{t.Fatal(err)}
	}
	if _,err:=CleanRevision(ctx,dir,id);err!=nil{t.Fatal(err)}
	for _,flag:=range []string{"assume-unchanged","skip-worktree"}{
		if _,err:=gitOutput(ctx,dir,nil,"update-index","--"+flag,"tracked");err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(path,[]byte("modified"),0600);err!=nil{t.Fatal(err)}
		if _,err:=CleanRevision(ctx,dir,id);err==nil{t.Fatalf("hidden change accepted: %s",flag)}
		if _,err:=gitOutput(ctx,dir,nil,"update-index","--no-"+flag,"tracked");err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(path,[]byte("committed"),0600);err!=nil{t.Fatal(err)}
	}
	if _,err:=CleanRevision(ctx,dir,id);err!=nil{t.Fatal(err)}
}
