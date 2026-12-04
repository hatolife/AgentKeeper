package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type request struct {
	Version int `json:"version"`
	Role string `json:"role"`
	Workspace string `json:"workspace"`
	SessionID string `json:"session_id"`
	Provider string `json:"provider"`
	Model string `json:"model"`
	Prompt string `json:"prompt"`
	Schema json.RawMessage `json:"schema"`
}

type event struct {
	Type string `json:"type"`
	SessionID string `json:"sessionID"`
	Part struct { Text string `json:"text"`; Reason string `json:"reason"` } `json:"part"`
}

var providerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:-]{0,255}$`)
var sessionPattern = regexp.MustCompile(`^ses_[A-Za-z0-9_-]{1,200}$`)

func main() {
	log.SetFlags(log.Ltime | log.Lshortfile)
	log.SetOutput(os.Stderr)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Stdin, os.Stdout); err != nil { log.Print(err); os.Exit(1) }
}

// runはAgentKeeperの要求をOpenCodeの非対話実行に変換する。
func run(ctx context.Context, input io.Reader, output io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(input, 2<<20+1))
	if err != nil || len(data) > 2<<20 { return errors.New("invalid request size") }
	var r request
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil { return errors.New("invalid request") }
	if d.Decode(new(any)) != io.EOF { return errors.New("trailing request data") }
	if r.Version != 1 || (r.Role != "worker" && r.Role != "supervisor") || !filepath.IsAbs(r.Workspace) || !providerPattern.MatchString(r.Provider) || !modelPattern.MatchString(r.Model) || strings.TrimSpace(r.Prompt) == "" || (r.SessionID != "" && !sessionPattern.MatchString(r.SessionID)) { return errors.New("invalid request fields") }
	var schema map[string]any
	if json.Unmarshal(r.Schema, &schema) != nil || schema == nil { return errors.New("invalid result schema") }
	workspace, err := filepath.EvalSymlinks(r.Workspace)
	if err != nil { return errors.New("workspace unavailable") }
	bin, err := exec.LookPath("opencode")
	if err != nil { return errors.New("opencode executable unavailable") }
	bin, err = filepath.Abs(bin)
	if err != nil { return err }
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil { return err }
	rel, err := filepath.Rel(workspace, bin)
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) { return errors.New("opencode executable must be outside workspace") }
	args := []string{"run", "--standalone", "--format", "json", "--agent", "agentkeeper-"+r.Role, "--model", r.Provider+"/"+r.Model}
	if r.SessionID != "" { args = append(args, "--session", r.SessionID) }
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = workspace
	cmd.Stdin = strings.NewReader(r.Prompt+"\n\nReturn exactly one final JSON object matching this schema. Do not wrap it in explanatory text.\n"+string(r.Schema))
	cmd.Env = cleanEnv()
	cmd.WaitDelay = 5*time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil { return err }
	if err := cmd.Start(); err != nil { return errors.New("opencode start failed") }
	enc := json.NewEncoder(output)
	result, parseErr := readEvents(stdout, enc, r)
	if parseErr != nil { _ = cmd.Process.Kill(); _ = stdout.Close() }
	waitErr := cmd.Wait()
	if parseErr != nil { return parseErr }
	if waitErr != nil { return errors.New("opencode execution failed") }
	return enc.Encode(map[string]any{"type":"result", "message":result})
}

// cleanEnvはプロジェクト設定と自動更新を無効化し、秘密変数を引き継がない。
func cleanEnv() []string {
	var env []string
	for _, key := range []string{"PATH","HOME","XDG_CONFIG_HOME","XDG_DATA_HOME","XDG_STATE_HOME","XDG_CACHE_HOME","LANG","LC_ALL","SSL_CERT_FILE","SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(key); ok { env = append(env,key+"="+value) }
	}
	return append(env,"OPENCODE_DISABLE_PROJECT_CONFIG=1","OPENCODE_DISABLE_CLAUDE_CODE=1","OPENCODE_DISABLE_AUTOUPDATE=1")
}

// readEventsはセッションの所属を確認し、最終応答だけを採用する。
func readEvents(input io.Reader, enc *json.Encoder, r request) (json.RawMessage, error) {
	s := bufio.NewScanner(input)
	s.Buffer(make([]byte,4096), 4<<20)
	var sid string
	var last string
	for s.Scan() {
		var e event
		if json.Unmarshal(s.Bytes(), &e) != nil || e.Type == "" { return nil,errors.New("invalid opencode event") }
		if e.SessionID != "" {
			if !sessionPattern.MatchString(e.SessionID) || (r.SessionID != "" && r.SessionID != e.SessionID) || (sid != "" && sid != e.SessionID) { return nil,errors.New("opencode session mismatch") }
			if sid == "" {
				sid = e.SessionID
				if err := enc.Encode(map[string]string{"type":"session","session_id":sid}); err != nil { return nil,err }
			}
		}
		switch e.Type {
		case "error": return nil,errors.New("opencode error event")
		case "step_start", "tool_use": last = ""
		case "text": last = e.Part.Text
		case "step_finish":
			if e.Part.Reason != "" && e.Part.Reason != "stop" { last = "" }
		}
		if err := enc.Encode(map[string]string{"type":"activity","activity":"opencode"}); err != nil { return nil,err }
	}
	if err := s.Err(); err != nil { return nil,err }
	if sid == "" { return nil,errors.New("missing opencode session") }
	return validateResult(last,r.Role)
}

// validateResultは役割に対応する必須フィールドと列挙値を確認する。
func validateResult(value, role string) (json.RawMessage,error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value,"```json\n") && strings.HasSuffix(value,"\n```") { value = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value,"```json\n"),"\n```")) }
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(value),&obj) != nil || obj == nil { return nil,errors.New("missing final structured result") }
	fields := []string{"outcome","report","recommendation"}
	choices := []string{"continue","decision_required","reported_complete","blocked","human_required","retry"}
	if role == "supervisor" { fields = []string{"action","instruction","reason"}; choices = []string{"accept","proceed","defer","ask_human"} }
	count := len(fields)
	if role == "worker" { count++ }
	if len(obj) != count { return nil,errors.New("unexpected result fields") }
	for i, key := range fields {
		var v string
		if raw, ok := obj[key]; !ok || len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw,&v) != nil { return nil,errors.New("invalid result field") }
		if i == 0 {
			valid := false
			for _, choice := range choices { if v == choice { valid = true; break } }
			if !valid { return nil,errors.New("invalid result decision") }
		}
	}
	if role == "worker" && string(obj["progress"]) != "true" && string(obj["progress"]) != "false" { return nil,errors.New("invalid progress field") }
	return json.RawMessage(value),nil
}
