package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/hatolife/AgentKeeper/internal/engine"
)

// Commandは管理者が配置した外部エージェントブリッジを実行する。
type Command struct {
	Executable string
	Home string
	Provider string
	Model string
	Timeout time.Duration
}

type commandRequest struct {
	Version int `json:"version"`
	Role Role `json:"role"`
	Workspace string `json:"workspace"`
	SessionID string `json:"session_id,omitempty"`
	Provider string `json:"provider"`
	Model string `json:"model"`
	Prompt string `json:"prompt"`
	Schema json.RawMessage `json:"schema"`
}

type commandEvent struct {
	Type string `json:"type"`
	SessionID string `json:"session_id,omitempty"`
	Activity string `json:"activity,omitempty"`
	Message json.RawMessage `json:"message,omitempty"`
}

// Runは固定コマンドにJSON要求を渡し、JSONLイベントを受け取る。
func (c Command) Run(ctx context.Context, req Request) (Result,error) {
	if !filepath.IsAbs(c.Executable) || !filepath.IsAbs(c.Home) || !filepath.IsAbs(req.Workspace) || strings.TrimSpace(c.Provider) == "" || strings.TrimSpace(c.Model) == "" { return Result{},fmt.Errorf("command profile requires absolute paths, provider and model") }
	if req.Role != Worker && req.Role != Supervisor { return Result{},fmt.Errorf("invalid agent role") }
	if req.SessionID != "" && !validSessionID(req.SessionID) { return Result{},fmt.Errorf("invalid agent session") }
	if !json.Valid(req.Schema) || strings.TrimSpace(req.Prompt) == "" { return Result{},fmt.Errorf("invalid agent request") }
	executable,err := filepath.EvalSymlinks(c.Executable)
	if err != nil { return Result{},err }
	workspace,err := filepath.EvalSymlinks(req.Workspace)
	if err != nil { return Result{},err }
	if containsPath(workspace,executable) { return Result{},fmt.Errorf("agent executable must be outside workspace") }
	body,err := json.Marshal(commandRequest{Version:1,Role:req.Role,Workspace:workspace,SessionID:req.SessionID,Provider:c.Provider,Model:c.Model,Prompt:req.Prompt,Schema:req.Schema})
	if err != nil { return Result{},err }
	timeout := c.Timeout
	if timeout <= 0 { timeout = 45*time.Minute }
	ctx,cancel := context.WithTimeout(ctx,timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx,executable)
	cmd.Dir = workspace
	cmd.Env = []string{"HOME="+c.Home,"XDG_CONFIG_HOME="+filepath.Join(c.Home,"config"),"XDG_DATA_HOME="+filepath.Join(c.Home,"data"),"XDG_STATE_HOME="+filepath.Join(c.Home,"state"),"XDG_CACHE_HOME="+filepath.Join(c.Home,"cache")}
	for _, key := range []string{"PATH","LANG","LC_ALL","LC_CTYPE","SSL_CERT_FILE","SSL_CERT_DIR","TERM"} { if val,ok := os.LookupEnv(key); ok { cmd.Env = append(cmd.Env,key+"="+val) } }
	cmd.Stdin = strings.NewReader(string(body)+"\n")
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid:true,Pdeathsig:syscall.SIGKILL}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL)
		if errors.Is(err,syscall.ESRCH) { return os.ErrProcessDone }
		return err
	}
	cmd.WaitDelay = 5*time.Second
	pipe,err := cmd.StdoutPipe()
	if err != nil { return Result{},err }
	if err := cmd.Start(); err != nil { return Result{},fmt.Errorf("%w: %v",engine.ErrNotStarted,err) }
	result,parseErr := readCommandEvents(pipe,req)
	if parseErr != nil && !errors.Is(parseErr,engine.ErrNotStarted) { cancel() }
	waitErr := cmd.Wait()
	if errors.Is(parseErr,engine.ErrNotStarted) {
		if ctx.Err()!=nil||waitErr!=nil {return result,fmt.Errorf("unconfirmed not_started termination")}
		return result,parseErr
	}
	if parseErr != nil { return result,parseErr }
	if ctx.Err() != nil { return result,ctx.Err() }
	if waitErr != nil { return result,fmt.Errorf("agent process: %w",waitErr) }
	return result,nil
}

func containsPath(parent, child string) bool {
	rel,err := filepath.Rel(parent,child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel,".."+string(filepath.Separator))
}

func validSessionID(id string) bool {
	return id != "" && len(id) <= 512 && strings.IndexFunc(id,func(r rune)bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}

// readCommandEventsはセッションIDを先に保存し、最終結果を一度だけ受け取る。
func readCommandEvents(r io.Reader, req Request) (Result,error) {
	result := Result{SessionID:req.SessionID}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte,4096),4<<20)
	seenSession,done,seenActivity,notStarted := false,false,false,false
	for scanner.Scan() {
		var ev commandEvent
		if err := json.Unmarshal(scanner.Bytes(),&ev); err != nil || done || notStarted { return result,fmt.Errorf("invalid agent event stream") }
		switch ev.Type {
		case "not_started":
			if seenSession || seenActivity { return result,fmt.Errorf("not_started after agent activity") }
			notStarted = true
		case "session":
			if seenSession || !validSessionID(ev.SessionID) || (result.SessionID != "" && result.SessionID != ev.SessionID) { return result,fmt.Errorf("unexpected agent session") }
			result.SessionID = ev.SessionID
			seenSession = true
			if req.OnSession != nil { if err := req.OnSession(ev.SessionID); err != nil { return result,err } }
		case "activity":
			seenActivity = true
			if req.OnActivity != nil { req.OnActivity(ev.Type) }
		case "result":
			if !seenSession || !json.Valid(ev.Message) || len(ev.Message) == 0 || ev.Message[0] != '{' { return result,fmt.Errorf("invalid agent result") }
			result.Message = string(ev.Message)
			done = true
		default:
			return result,fmt.Errorf("unknown agent event")
		}
	}
	if err := scanner.Err(); err != nil { return result,err }
	if notStarted {return result,fmt.Errorf("%w: external agent unavailable",engine.ErrNotStarted)}
	if !done { return result,fmt.Errorf("agent did not return a final result") }
	return result,nil
}
