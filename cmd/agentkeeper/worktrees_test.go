package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestWorktreeWorkflow(t *testing.T) {
	root:=t.TempDir()
	repo,home:=filepath.Join(root,"repo"),filepath.Join(root,"home")
	for _,dir:=range []string{repo,home}{if err:=os.Mkdir(dir,0700);err!=nil{t.Fatal(err)}}
	for _,args:=range [][]string{{"init"},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","--allow-empty","-m","initial"}} {
		cmd:=exec.Command("git",args...);cmd.Dir=repo
		if data,err:=cmd.CombinedOutput();err!=nil{t.Fatalf("git: %v %s",err,data)}
	}
	write:=func(name,data string,mode os.FileMode)string{t.Helper();p:=filepath.Join(root,name);if err:=os.WriteFile(p,[]byte(data),mode);err!=nil{t.Fatal(err)};return p}
	fake:=write("codex",`#!/bin/sh
set -eu
cat >/dev/null
test -f .git
case " $* " in
 *' --sandbox workspace-write '*)
  printf '%s\n' 'content' > change.txt
  printf '%s\n' '{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a53"}' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"reported_complete\",\"report\":\"done\",\"recommendation\":\"verify\",\"progress\":true}"}}';;
 *' --sandbox read-only '*)
  test -f change.txt
  printf '%s\n' '{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a54"}' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"action\":\"accept\",\"instruction\":\"\",\"reason\":\"verified\"}"}}';;
 *) exit 3;;
esac
printf '%s\n' '{"type":"turn.completed"}'
`,0700)
	cfg:=config.Default();cfg.StateDir=filepath.Join(root,"state");cfg.CodexCommand=fake;cfg.WorktreeRoot=filepath.Join(root,"trees")
	data,err:=json.Marshal(cfg);if err!=nil{t.Fatal(err)}
	o:=options{configPath:write("config.json",string(data),0600),taskFile:write("task.json",`{"id":"tree","title":"Tree","objective":"test","acceptance":"trusted verifier"}`,0600),workspace:repo,codexHome:home,verifyCommand:write("verify","#!/bin/sh\ncat >/dev/null\ntest -f change.txt\n",0700),once:true}
	for _,mode:=range []string{"enqueue","run","run"}{o.mode=mode;if err:=run(context.Background(),o);err!=nil{t.Fatal(err)}}
	s,err:=state.Open(cfg.StateDir);if err!=nil{t.Fatal(err)};defer s.Close()
	st,err:=s.Snapshot();if err!=nil{t.Fatal(err)}
	got:=st.Tasks["tree"]
	if got.Status!=state.Completed || !pathWithin(cfg.WorktreeRoot,got.Workspace){t.Fatalf("worktree: %+v",got)}
	if _,err:=os.Stat(filepath.Join(repo,"change.txt"));!os.IsNotExist(err){t.Fatalf("source repository modified: %v",err)}
}
