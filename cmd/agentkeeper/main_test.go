package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestFakeWorkflow(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "repo")
	home := filepath.Join(root, "codex-home")
	for _, dir := range []string{filepath.Join(workspace, ".git"), home} {
		if err := os.MkdirAll(dir, 0700); err != nil { t.Fatal(err) }
	}
	fake := filepath.Join(root, "codex-fake")
	verifier := filepath.Join(root, "verify")
	write := func(path string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, data, mode); err != nil { t.Fatal(err) }
	}
	write(fake, []byte(`#!/bin/sh
set -eu
cat >/dev/null
case " $* " in
  *' --sandbox workspace-write '*)
    printf '%s\n' '{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a53"}'
    printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"reported_complete\",\"report\":\"fake implementation\",\"recommendation\":\"verify\",\"progress\":true}"}}'
    ;;
  *' --sandbox read-only '*)
    printf '%s\n' '{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a54"}'
    printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"action\":\"accept\",\"instruction\":\"\",\"reason\":\"verified\"}"}}'
    ;;
  *) exit 4;;
esac
printf '%s\n' '{"type":"turn.completed"}'
`), 0700)
	write(verifier, []byte("#!/bin/sh\nset -eu\ncat >/dev/null\ntest -d .git\n"), 0700)
	stateDir := filepath.Join(root, "state")
	cfg, err := json.Marshal(map[string]any{"state_dir":stateDir, "codex_command":fake})
	if err != nil { t.Fatal(err) }
	o := options{configPath:filepath.Join(root,"config.json"),taskFile:filepath.Join(root,"task.json"),workspace:workspace,codexHome:home,verifyCommand:verifier,once:true}
	write(o.configPath,cfg,0600)
	write(o.taskFile,[]byte(`{"id":"smoke","title":"Smoke","objective":"fake implementation","acceptance":"trusted verifier passes"}`),0600)
	invoke := func(mode string) {
		t.Helper()
		o.mode = mode
		if err := run(context.Background(),o); err != nil { t.Fatal(err) }
	}
	read := func() state.State {
		t.Helper()
		s,err := state.Open(stateDir)
		if err != nil { t.Fatal(err) }
		defer s.Close()
		st,err := s.Snapshot()
		if err != nil { t.Fatal(err) }
		return st
	}
	invoke("enqueue")
	invoke("run")
	if got := read().Tasks["smoke"]; got.Status != state.Review || got.WorkerSession == "" { t.Fatalf("worker: %+v",got) }
	invoke("run")
	if got := read().Tasks["smoke"]; got.Status != state.Completed || got.SupervisorSession == "" || got.SupervisorSession == got.WorkerSession { t.Fatalf("review: %+v",got) }
	invoke("pause")
	if !read().Paused { t.Fatal("pause not persisted") }
	invoke("resume")
	if read().Paused { t.Fatal("resume not persisted") }
}
