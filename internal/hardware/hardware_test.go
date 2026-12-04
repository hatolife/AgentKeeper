package hardware

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testConfig() Config {
	c:=Command{Executable:"/bin/true",TimeoutSeconds:1}
	return Config{Devices:map[string]map[string]Command{"board":{"flash":c,"reset":c,"logs":c,"test":c},"other":{"test":c}}}
}

func TestReplayAndRecovery(t *testing.T){
	dir:=t.TempDir();_ = os.Chmod(dir,0700)
	cfg:=testConfig();calls:=0
	run:=func(context.Context,Command)(string,error){calls++;return "ok",nil}
	s,err:=Open(dir,cfg,run);if err!=nil{t.Fatal(err)}
	if _,err:=Open(dir,cfg,run);!errors.Is(err,ErrBusy){t.Fatalf("second instance: %v",err)}
	for _,action:=range []string{"flash","reset","logs","test"}{
		r:=Request{ID:action,Device:"board",Action:action}
		for i:=0;i<2;i++{rec,err:=s.Execute(context.Background(),r);if err!=nil||rec.State!="succeeded"{t.Fatalf("result: %+v %v",rec,err)}}
	}
	if calls!=4{t.Fatal(calls)}
	if _,err:=s.Execute(context.Background(),Request{ID:"flash",Device:"board",Action:"test"});err==nil{t.Fatal("ID reuse accepted")}
	if _,err:=s.Execute(context.Background(),Request{ID:"x",Device:"unknown",Action:"test"});err==nil{t.Fatal("unknown device accepted")}
	s.Close()
	rec:=Record{Request:Request{ID:"interrupted",Device:"board",Action:"flash"},State:"running"}
	data,_:=json.Marshal(rec);if err:=os.WriteFile(filepath.Join(dir,"interrupted.json"),data,0600);err!=nil{t.Fatal(err)}
	s,err=Open(dir,cfg,run);if err!=nil{t.Fatal(err)};defer s.Close()
	if _,err:=s.Execute(context.Background(),Request{ID:"next",Device:"board",Action:"reset"});!errors.Is(err,ErrUncertain){t.Fatal(err)}
	if _,err:=s.Execute(context.Background(),Request{ID:"other",Device:"other",Action:"test"});err!=nil{t.Fatal(err)}
	if _,err:=s.Reconcile("interrupted");err!=nil{t.Fatal(err)}
	if rec,err:=s.Execute(context.Background(),Request{ID:"interrupted",Device:"board",Action:"flash"});err==nil||rec.State!="reconciled"{t.Fatal("reconciliation mistaken for success")}
	if _,err:=s.Execute(context.Background(),Request{ID:"next",Device:"board",Action:"reset"});err!=nil{t.Fatal(err)}
	if calls!=6{t.Fatal(calls)}
}

func TestBusyAndFailure(t *testing.T){
	dir:=t.TempDir();_ = os.Chmod(dir,0700)
	started:=make(chan struct{});done:=make(chan error,1)
	s,err:=Open(dir,testConfig(),func(ctx context.Context,_ Command)(string,error){close(started);<-ctx.Done();return "",ctx.Err()});if err!=nil{t.Fatal(err)};defer s.Close()
	ctx,cancel:=context.WithCancel(context.Background());defer cancel()
	go func(){_,err:=s.Execute(ctx,Request{ID:"a",Device:"board",Action:"flash"});done<-err}()
	<-started
	if _,err:=s.Execute(context.Background(),Request{ID:"b",Device:"other",Action:"test"});!errors.Is(err,ErrBusy){t.Fatal(err)}
	cancel()
	select{case err:=<-done:if !errors.Is(err,ErrUncertain){t.Fatal(err)};case <-time.After(time.Second):t.Fatal("not cancelled")}
	if _,err:=s.Execute(context.Background(),Request{ID:"a",Device:"board",Action:"flash"});!errors.Is(err,ErrUncertain){t.Fatal(err)}
}

func TestArtifactTransfer(t *testing.T){
	dir:=t.TempDir();if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
	cfg:=testConfig()
	cfg.Devices["board"]["flash"]=Command{Executable:"/bin/true",Args:[]string{"--fixed",ArtifactArgument},TimeoutSeconds:1,MaxArtifactBytes:16}
	data:=[]byte("firmware")
	digest:=fmt.Sprintf("%x",sha256.Sum256(data))
	r:=Request{ID:"artifact-1",Device:"board",Action:"flash",ArtifactSHA256:digest}
	calls:=0
	var staged string
	run:=func(_ context.Context,c Command)(string,error){
		calls++
		if len(c.Args)!=2||c.Args[0]!="--fixed"||filepath.Dir(c.Args[1])!=dir{t.Fatalf("unexpected command: %+v",c)}
		staged=c.Args[1]
		info,err:=os.Stat(staged);if err!=nil||info.Mode().Perm()!=0600{t.Fatalf("unsafe stage: %v",err)}
		b,err:=os.ReadFile(staged);if err!=nil||string(b)!=string(data){t.Fatalf("invalid stage: %s %v",b,err)}
		return "ok",nil
	}
	s,err:=Open(dir,cfg,run);if err!=nil{t.Fatal(err)}
	if _,err:=s.Execute(context.Background(),r);err==nil{t.Fatal("missing artifact accepted")}
	if _,err:=s.ExecuteWithArtifact(context.Background(),r,[]byte("wrong"));err==nil{t.Fatal("wrong hash accepted")}
	if _,err:=s.ExecuteWithArtifact(context.Background(),Request{ID:"oversize",Device:"board",Action:"flash",ArtifactSHA256:digest},[]byte(strings.Repeat("x",17)));err==nil{t.Fatal("oversize accepted")}
	if _,err:=s.ExecuteWithArtifact(context.Background(),Request{ID:"not-flash",Device:"board",Action:"test",ArtifactSHA256:digest},data);err==nil{t.Fatal("unauthorized artifact accepted")}
	for i:=0;i<2;i++{rec,err:=s.ExecuteWithArtifact(context.Background(),r,data);if err!=nil||rec.State!="succeeded"||rec.Request.ArtifactSHA256!=digest{t.Fatalf("result: %+v %v",rec,err)}}
	if calls!=1{t.Fatal(calls)}
	if _,err:=os.Stat(staged);!os.IsNotExist(err){t.Fatal("staged data was not removed")}
	other:=[]byte("replacement");r.ArtifactSHA256=fmt.Sprintf("%x",sha256.Sum256(other))
	if _,err:=s.ExecuteWithArtifact(context.Background(),r,other);err==nil{t.Fatal("operation ID reused with different firmware")}
	if err:=s.Close();err!=nil{t.Fatal(err)}
	stale:=filepath.Join(dir,".artifact-stale")
	if err:=os.WriteFile(stale,data,0600);err!=nil{t.Fatal(err)}
	s,err=Open(dir,cfg,run);if err!=nil{t.Fatal(err)};defer s.Close()
	if _,err:=os.Stat(stale);!os.IsNotExist(err){t.Fatal("abandoned stage not removed")}
	rec,err:=s.Status("artifact-1");if err!=nil||rec.Request.ArtifactSHA256!=digest||rec.State!="succeeded"{t.Fatalf("journal lost: %+v %v",rec,err)}
}

func TestArtifactConfig(t *testing.T){
	for _,cmd:=range []Command{
		{Executable:"/bin/true",Args:[]string{ArtifactArgument},TimeoutSeconds:1},
		{Executable:"/bin/true",TimeoutSeconds:1,MaxArtifactBytes:1},
		{Executable:"/bin/true",Args:[]string{ArtifactArgument,ArtifactArgument},TimeoutSeconds:1,MaxArtifactBytes:1},
		{Executable:"/bin/true",Args:[]string{ArtifactArgument},TimeoutSeconds:1,MaxArtifactBytes:MaxArtifactBytes+1},
	}{
		cfg:=testConfig();cfg.Devices["board"]["flash"]=cmd
		if s,err:=Open(t.TempDir(),cfg,nil);err==nil{s.Close();t.Fatal("accepted invalid artifact config")}
	}
}
