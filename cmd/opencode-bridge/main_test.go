package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const workerResult = `{"outcome":"reported_complete","report":"done","recommendation":"","progress":true}`
const supervisorResult = `{"action":"accept","instruction":"","reason":"verified"}`

func eventLine(kind, sid, value, reason string) string {
	b,_ := json.Marshal(map[string]any{"type":kind,"sessionID":sid,"part":map[string]string{"text":value,"reason":reason}})
	return string(b)+"\n"
}

func TestEvents(t *testing.T) {
	start := eventLine("step_start","ses_123","","")
	answer := eventLine("text","ses_123",workerResult,"")
	finish := eventLine("step_finish","ses_123","","stop")
	for _, tc := range []struct { name,stream,role string; valid bool }{
		{"complete",start+answer+finish,"worker",true},
		{"no finish",start+answer,"worker",true},
		{"supervisor",start+eventLine("text","ses_123",supervisorResult,""),"supervisor",true},
		{"intermediate",start+answer+eventLine("tool_use","ses_123","",""),"worker",false},
		{"truncated",start+answer+eventLine("step_finish","ses_123","","length"),"worker",false},
		{"wrong session",start+eventLine("text","ses_456",workerResult,""),"worker",false},
		{"error",start+answer+eventLine("error","ses_123","",""),"worker",false},
		{"malformed",start+"not JSON\n","worker",false},
		{"wrong role",start+answer,"supervisor",false},
	} {
		t.Run(tc.name,func(t *testing.T){
			var out bytes.Buffer
			_,err := readEvents(strings.NewReader(tc.stream),json.NewEncoder(&out),request{Role:tc.role,SessionID:"ses_123"})
			if (err == nil) != tc.valid { t.Fatalf("unexpected error: %v",err) }
			if strings.Count(out.String(),`"type":"session"`) != 1 { t.Fatal("session not emitted once") }
		})
	}
}

func TestRunResume(t *testing.T) {
	binDir := t.TempDir()
	workspace := t.TempDir()
	bin := filepath.Join(binDir,"opencode")
	script := `#!/bin/sh
set -eu
[ "$*" = 'run --standalone --format json --agent agentkeeper-worker --model example/example-model --session ses_123' ]
[ "$OPENCODE_DISABLE_PROJECT_CONFIG" = 1 ]
[ "$OPENCODE_DISABLE_CLAUDE_CODE" = 1 ]
[ -z "${GITHUB_TOKEN:-}" ]
prompt=$(cat)
case "$prompt" in *"test prompt"*"schema"*) ;; *) exit 9;; esac
printf '%s\n' `+"'"+strings.TrimSpace(eventLine("step_start","ses_123","",""))+"' '"+strings.TrimSpace(eventLine("text","ses_123",workerResult,""))+"'\n"
	if err := os.WriteFile(bin,[]byte(script),0700); err != nil { t.Fatal(err) }
	t.Setenv("PATH",binDir+":"+os.Getenv("PATH"))
	t.Setenv("GITHUB_TOKEN","not-for-child")
	r := request{Version:1,Role:"worker",Workspace:workspace,SessionID:"ses_123",Provider:"example",Model:"example-model",Prompt:"test prompt",Schema:json.RawMessage(`{"type":"object"}`)}
	b,_ := json.Marshal(r)
	var out bytes.Buffer
	if err := run(context.Background(),bytes.NewReader(b),&out); err != nil { t.Fatal(err) }
	if !strings.Contains(out.String(),`"session_id":"ses_123"`) || !strings.Contains(out.String(),`"type":"result"`) { t.Fatal(out.String()) }
	if err := os.WriteFile(bin,[]byte(script+"exit 1\n"),0700); err != nil { t.Fatal(err) }
	out.Reset()
	if err := run(context.Background(),bytes.NewReader(b),&out); err == nil || strings.Contains(out.String(),`"type":"result"`) { t.Fatal("accepted failed child") }
}
