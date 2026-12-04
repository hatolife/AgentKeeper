package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestMixedAgents(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root,"repo")
	workerHome := filepath.Join(root,"worker-home")
	supervisorHome := filepath.Join(root,"supervisor-home")
	for _,dir := range []string{filepath.Join(workspace,".git"),workerHome,supervisorHome} {
		if err:=os.MkdirAll(dir,0700);err!=nil{t.Fatal(err)}
	}
	write := func(name,data string,mode os.FileMode) string {
		t.Helper()
		path:=filepath.Join(root,name)
		if err:=os.WriteFile(path,[]byte(data),mode);err!=nil{t.Fatal(err)}
		return path
	}
	worker:=write("worker",`#!/bin/sh
set -eu
read -r req
case "$req" in *'"role":"worker"'*) ;; *) exit 2;; esac
case "$req" in *'"session_id":"ses_1"'*)
	printf '%s\n' '{"type":"session","session_id":"ses_1"}' '{"type":"result","message":{"outcome":"reported_complete","report":"second turn","recommendation":"verify","progress":true}}'
	;;
*)
	printf '%s\n' '{"type":"session","session_id":"ses_1"}' '{"type":"result","message":{"outcome":"continue","report":"first turn","recommendation":"continue","progress":true}}'
	;;
esac
`,0700)
	supervisor:=write("supervisor",`#!/bin/sh
set -eu
cat >/dev/null
case " $* " in *' --sandbox read-only '*) ;; *) exit 2;; esac
printf '%s\n' '{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a54"}' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"action\":\"accept\",\"instruction\":\"\",\"reason\":\"verified\"}"}}' '{"type":"turn.completed"}'
`,0700)
	verifier:=write("verify","#!/bin/sh\ncat >/dev/null\ntest -d .git\n",0700)
	cfg:=config.Default()
	cfg.StateDir=filepath.Join(root,"state")
	cfg.WorkerAgent=&config.AgentProfile{Driver:"command",Command:worker,Home:workerHome,Provider:"example",Model:"example-model",IsolationConfigured:true}
	cfg.SupervisorAgent=&config.AgentProfile{Driver:"codex",Command:supervisor,Home:supervisorHome}
	data,err:=json.Marshal(cfg)
	if err!=nil{t.Fatal(err)}
	o:=options{configPath:write("config.json",string(data),0600),taskFile:write("task.json",`{"id":"mixed","title":"Mixed agents","objective":"test","acceptance":"trusted verifier"}`,0600),workspace:workspace,verifyCommand:verifier,once:true}
	invoke:=func(mode string){t.Helper();o.mode=mode;if err:=run(context.Background(),o);err!=nil{t.Fatal(err)}}
	invoke("enqueue")
	for i:=0;i<3;i++{invoke("run")}
	s,err:=state.Open(cfg.StateDir)
	if err!=nil{t.Fatal(err)}
	defer s.Close()
	st,err:=s.Snapshot()
	if err!=nil{t.Fatal(err)}
	got:=st.Tasks["mixed"]
	if got.Status!=state.Completed || got.WorkerSession!="ses_1" || got.SupervisorSession=="" || got.WorkerProfile=="" || got.SupervisorProfile=="" || got.WorkerProfile==got.SupervisorProfile {t.Fatalf("mixed workflow: %+v",got)}
}
