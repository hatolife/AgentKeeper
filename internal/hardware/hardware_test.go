package hardware

import (
	"context"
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
