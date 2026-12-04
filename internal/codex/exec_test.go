package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testID = "0199a213-81c0-7800-8aa1-bbab2a035a53"

func TestReadEvents(t *testing.T) {
	input := `{"type":"thread.started","thread_id":"`+testID+`"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"{}"}}
{"type":"turn.completed"}
`
	called := false
	result, err := readEvents(strings.NewReader(input),Request{OnSession:func(id string) error { called = id == testID; return nil }})
	if err != nil || !called || result.Message != "{}" || result.SessionID != testID { t.Fatalf("bad event result: %+v %v",result,err) }
	for _, bad := range []string{"not json","{\"type\":\"turn.completed\"}",input+"{\"type\":\"turn.failed\"}\n"} {
		if _, err := readEvents(strings.NewReader(bad),Request{}); err == nil { t.Fatalf("accepted invalid stream: %s",bad) }
	}
}

func TestFakeCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DISCORD_BOT_TOKEN","must-not-leak")
	t.Setenv("OPENAI_API_KEY","must-not-leak")
	script := filepath.Join(dir,"codex-fake")
	content := `#!/bin/sh
set -eu
test -z "${DISCORD_BOT_TOKEN:-}"
test -z "${OPENAI_API_KEY:-}"
test -n "$CODEX_HOME"
test "$1" = exec
case " $* " in *" --sandbox workspace-write "*) ;; *) exit 3;; esac
case " $* " in *" resume `+testID+` "*) ;; *) exit 4;; esac
cat >/dev/null
printf '%s\n' '{"type":"thread.started","thread_id":"`+testID+`"}' '{"type":"item.completed","item":{"type":"agent_message","text":"{}"}}' '{"type":"turn.completed"}'
`
	if err := os.WriteFile(script,[]byte(content),0700); err != nil { t.Fatal(err) }
	c := Client{Command:script,Home:dir}
	r, err := c.Run(context.Background(),Request{Role:Worker,Workspace:dir,SessionID:testID,Prompt:"test",Schema:[]byte("{}")})
	if err != nil || r.Message != "{}" { t.Fatalf("fake cli: %+v %v",r,err) }
}

func TestCancellation(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir,"codex-fake")
	content := `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"`+testID+`"}'
sleep 30
`
	if err := os.WriteFile(script,[]byte(content),0700); err != nil { t.Fatal(err) }
	ctx,cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	called := false
	c := Client{Command:script,Home:dir,Timeout:3*time.Second}
	_,err := c.Run(ctx,Request{Role:Worker,Workspace:dir,Prompt:"test",Schema:[]byte("{}"),OnSession:func(string)error { called = true; cancel(); return nil }})
	if !called || err == nil || time.Since(start) > 5*time.Second { t.Fatalf("cancellation: called=%v err=%v duration=%v",called,err,time.Since(start)) }
}
