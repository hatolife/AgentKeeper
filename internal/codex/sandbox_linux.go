package codex

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// CheckSandboxは推論を開始せず、指定された役割のネイティブ隔離が起動するか確認する。
func (c Client) CheckSandbox(parent context.Context, role Role) error {
	var mode, script string
	switch role {
	case Worker:
		mode = "workspace-write"
		script = `printf '%s' worker > marker; test "$(cat marker)" = worker`
	case Supervisor:
		mode = "read-only"
		script = `test "$(cat existing)" = existing; if (printf denied > marker) 2>/dev/null; then exit 42; fi`
	default:
		return fmt.Errorf("unknown codex role")
	}
	dir, err := os.MkdirTemp("", "agentkeeper-sandbox-")
	if err != nil { return err }
	defer os.RemoveAll(dir)
	if err := os.WriteFile(dir+"/existing", []byte("existing"), 0600); err != nil { return err }
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	command := c.Command
	if command == "" { command = "codex" }
	// 固定コマンドだけを実行し、認証要求やモデル呼出しは行わない。
	cmd := exec.CommandContext(ctx, command, "-c", `sandbox_mode="`+mode+`"`, "-c", `approval_policy="never"`, "sandbox", "linux", "--", "/bin/sh", "-eu", "-c", script)
	cmd.Dir = dir
	cmd.Env = childEnv(c.Home)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid:true, Pdeathsig:syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3*time.Second
	if err := cmd.Run(); err != nil { return fmt.Errorf("codex %s sandbox preflight failed: %w; inspect host namespace and sandbox configuration", role, err) }
	// 子プロセスの終了コードだけでなく、作業領域の状態も照合する。
	if role == Worker {
		data, err := os.ReadFile(dir+"/marker")
		if err != nil || string(data)!="worker" { return fmt.Errorf("codex worker sandbox write probe did not complete") }
	}else{
		if _,err:=os.Lstat(dir+"/marker"); !os.IsNotExist(err) { return fmt.Errorf("codex supervisor sandbox allowed or could not verify a write") }
	}
	return nil
}
