package codex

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
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/engine"
)

// 既存のCodexアダプター利用者との互換性を維持する。
type Role = agent.Role
const (
	Worker = agent.Worker
	Supervisor = agent.Supervisor
)
type Request = agent.Request
type Result = agent.Result
type Transport = agent.Transport

type Client struct {
	Command string
	Home string
	Model string
	Timeout time.Duration
}

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Runは保存済みChatGPT認証を使用し、Codexの一回のターンを実行する。
func (c Client) Run(ctx context.Context, req Request) (Result, error) {
	var result Result
	if !filepath.IsAbs(req.Workspace) || !filepath.IsAbs(c.Home) { return result, fmt.Errorf("absolute workspace and codex home required") }
	if req.SessionID != "" && !uuid.MatchString(req.SessionID) { return result, fmt.Errorf("invalid session id") }
	if strings.TrimSpace(req.Prompt) == "" || !json.Valid(req.Schema) { return result, fmt.Errorf("prompt and JSON schema required") }
	sandbox := "read-only"
	switch req.Role {
	case Worker:
		sandbox = "workspace-write"
	case Supervisor:
	default:
		return result, fmt.Errorf("unknown codex role")
	}
	dir, err := os.MkdirTemp("", "agentkeeper-codex-")
	if err != nil { return result, err }
	defer os.RemoveAll(dir)
	schema := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(schema, req.Schema, 0600); err != nil { return result, err }
	timeout := c.Timeout
	if timeout <= 0 { timeout = 45*time.Minute }
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := c.Command
	if command == "" { command = "codex" }
	args := []string{"exec", "--json", "--color", "never", "--sandbox", sandbox, "-C", req.Workspace, "--ignore-user-config", "-c", `forced_login_method="chatgpt"`, "-c", `model_provider="openai"`, "-c", `approval_policy="never"`, "--output-schema", schema}
	if c.Model != "" { args = append(args, "--model", c.Model) }
	if req.SessionID != "" { args = append(args, "resume", req.SessionID) }
	args = append(args, "-")
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = req.Workspace
	cmd.Env = childEnv(c.Home)
	cmd.Stdin = strings.NewReader(req.Prompt)
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid:true, Pdeathsig:syscall.SIGKILL}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) { return os.ErrProcessDone }
		return err
	}
	cmd.WaitDelay = 5*time.Second
	pipe, err := cmd.StdoutPipe()
	if err != nil { return result, err }
	if err := cmd.Start(); err != nil { return result,fmt.Errorf("%w: %v",engine.ErrNotStarted,err) }
	result, parseErr := readEvents(pipe, req)
	if parseErr != nil { cancel() }
	waitErr := cmd.Wait()
	if ctx.Err() != nil && parseErr == nil { return result, ctx.Err() }
	if parseErr != nil { return result, parseErr }
	if waitErr != nil { return result, fmt.Errorf("codex process: %w", waitErr) }
	return result, nil
}

// childEnvはControllerのトークンやAPIキーを引き継がない。
func childEnv(home string) []string {
	out := []string{"CODEX_HOME="+home}
	for _, key := range []string{"PATH","HOME","USER","LOGNAME","LANG","LC_ALL","LC_CTYPE","TMPDIR","SSL_CERT_FILE","SSL_CERT_DIR","TERM"} {
		if val, ok := os.LookupEnv(key); ok { out = append(out, key+"="+val) }
	}
	return out
}

type event struct {
	Type string `json:"type"`
	ThreadID string `json:"thread_id"`
	Item struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
}

// readEventsは正常終了とエージェントの最終メッセージを確認する。
func readEvents(r io.Reader, req Request) (Result, error) {
	result := Result{SessionID:req.SessionID}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	completed := false
	failed := false
	for scanner.Scan() {
		var ev event
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil { return result, fmt.Errorf("invalid codex event: %w", err) }
		if ev.Type == "" { return result, fmt.Errorf("missing codex event type") }
		if completed { return result,fmt.Errorf("unexpected event after completed turn") }
		if req.OnActivity != nil { req.OnActivity(ev.Type) }
		switch ev.Type {
		case "thread.started":
			if !uuid.MatchString(ev.ThreadID) || (result.SessionID != "" && result.SessionID != ev.ThreadID) { return result, fmt.Errorf("unexpected codex session") }
			result.SessionID = ev.ThreadID
			if req.OnSession != nil { if err := req.OnSession(ev.ThreadID); err != nil { return result, err } }
		case "item.completed":
			if ev.Item.Type == "agent_message" { result.Message = ev.Item.Text }
		case "turn.completed":
			completed = true
		case "turn.failed":
			failed = true
		}
	}
	if err := scanner.Err(); err != nil { return result, fmt.Errorf("read codex events: %w", err) }
	if !completed || failed || result.SessionID == "" || strings.TrimSpace(result.Message) == "" { return result, fmt.Errorf("codex turn did not complete with a final message") }
	return result, nil
}
