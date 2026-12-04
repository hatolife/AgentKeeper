package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/engine"
	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestRequiredAgentResultFields(t *testing.T) {
	for _,body:=range []string{
		`{"outcome":"continue","report":"ok","recommendation":"","progress":null}`,
		`{"outcome":"continue","report":"ok","recommendation":""}`,
		`{"outcome":"continue","outcome":"reported_complete","report":"ok","recommendation":"","progress":true}`,
		`{"outcome":"continue","report":"ok","recommendation":"","progress":false,"session_id":"other"}`,
		`{"outcome":"continue","report":"ok","recommendation":"","progress":"true"}`,
	}{
		var result engine.WorkerResult
		if err:=decodeRequired(body,&result,"outcome","report","recommendation","progress");err==nil{t.Fatalf("accepted invalid result: %s",body)}
	}
	var result engine.WorkerResult
	if err:=decodeRequired(`{"outcome":"continue","report":"ok","recommendation":"","progress":false}`,&result,"outcome","report","recommendation","progress");err!=nil{t.Fatal(err)}
	var d engine.Decision
	if err:=decodeRequired(`{"action":"accept","reason":"ok"}`,&d,"action","instruction","reason");err==nil{t.Fatal("missing instruction accepted")}
}

func TestSessionIdentityMismatch(t *testing.T) {
	for _,mode:=range []string{"missing","callback-change","result-change","valid"}{
		t.Run(mode,func(t *testing.T){
			store,err:=state.Open(t.TempDir());if err!=nil{t.Fatal(err)};defer store.Close()
			var task state.Task
			if err:=store.Update(func(st *state.State)error{
				if err:=st.Add(state.Task{ID:"a",Title:"test",Acceptance:"proof"},time.Now());err!=nil{return err}
				var err error;task,err=st.Claim(time.Now());return err
			});err!=nil{t.Fatal(err)}
			a:=Adapter{Store:store,Workspace:func(state.Task)(string,error){return "/tmp",nil},Transport:transportFunc(func(_ context.Context,r Request)(Result,error){
				if mode!="missing"{if err:=r.OnSession("first");err!=nil{return Result{},err}}
				if mode=="callback-change"{if err:=r.OnSession("second");err!=nil{return Result{},err};t.Fatal("changed session callback accepted")}
				id:="first";if mode=="result-change"{id="second"}
				return Result{SessionID:id,Message:`{"outcome":"continue","report":"ok","recommendation":"","progress":true}`},nil
			})}
			_,err=a.Run(context.Background(),task)
			if (err==nil)!=(mode=="valid"){t.Fatalf("unexpected result: %v",err)}
			st,err:=store.Snapshot();if err!=nil{t.Fatal(err)}
			if st.Tasks["a"].WorkerSession=="second"{t.Fatal("overwrote persisted session")}
		})
	}
}

func TestNotStartedMustBeTerminal(t *testing.T){
	for _,suffix:=range []string{"{\"type\":\"activity\"}\n","{\"type\":\"not_started\"}\n","bad\n"}{
		_,err:=readCommandEvents(strings.NewReader("{\"type\":\"not_started\"}\n"+suffix),Request{})
		if err==nil||errors.Is(err,engine.ErrNotStarted){t.Fatal("unsafe retry classification")}
	}
}
