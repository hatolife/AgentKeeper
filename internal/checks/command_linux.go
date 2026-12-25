package checks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

// Commandsは管理者が指定した固定の検証プログラムを実行する。
type Commands struct {
	Workspace func(state.Task) (string,error)
	VerifyCommand string
	ReconcileCommand string
	ProgressCommand string
	Timeout time.Duration
}

func (c Commands) Verify(ctx context.Context,t state.Task)(bool,string,error) {
	return c.VerifyRevision(ctx,t,"")
}

// VerifyRevisionは固定の検証プログラムに検証対象のコミットを渡す。
func (c Commands) VerifyRevision(ctx context.Context,t state.Task,revision string)(bool,string,error) {
	if c.VerifyCommand == "" { return false,state.Unavailable,nil }
	out, err := c.run(ctx,t,c.VerifyCommand,revision)
	if ctx.Err()!=nil{return false,"",ctx.Err()}
	detail:=strings.TrimSpace(string(out))
	if strings.HasPrefix(detail,state.EvidencePrefix) {
		f:=state.ParseFinding(detail)
		if f==nil || err==nil{return false,state.Unavailable,nil}
		data,_:=json.Marshal(f)
		return false,state.EvidencePrefix+string(data),nil
	}
	if err != nil {
		if exit,ok:=err.(*exec.ExitError);ok && exit.ExitCode()==1{return false,"trusted verifier failed",nil}
		return false,state.Unavailable,nil
	}
	return true,"trusted verifier exited successfully",nil
}

func (c Commands) Reconcile(ctx context.Context,t state.Task)(bool,string,error) {
	if c.ReconcileCommand == "" { return false,"trusted reconciliation command not configured",nil }
	_, err := c.run(ctx,t,c.ReconcileCommand,"")
	if err != nil { return false,"trusted reconciliation command failed",nil }
	return true,"trusted reconciliation exited successfully",nil
}

func (c Commands) Progress(ctx context.Context,t state.Task)(string,error) {
	if c.ProgressCommand == "" { return "",nil }
	data, err := c.run(ctx,t,c.ProgressCommand,"")
	if err != nil { return "",err }
	if strings.TrimSpace(string(data)) == "" { return "",fmt.Errorf("empty progress fingerprint") }
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]),nil
}

func (c Commands) run(ctx context.Context,t state.Task,path,revision string)([]byte,error) {
	if c.Workspace == nil || !filepath.IsAbs(path) { return nil,fmt.Errorf("trusted absolute command and workspace required") }
	dir,err := c.Workspace(t)
	if err != nil { return nil,err }
	if !filepath.IsAbs(dir) { return nil,fmt.Errorf("absolute workspace required") }
	// 実体と指定パスの両方で作業領域の管理下にないことを確認する。
	dir = filepath.Clean(dir)
	resolvedDir,err := filepath.EvalSymlinks(dir)
	if err != nil { return nil,err }
	executable,err := filepath.EvalSymlinks(path)
	if err != nil { return nil,err }
	for _,root := range []string{dir,resolvedDir} {
		for _,candidate := range []string{filepath.Clean(path),executable} {
			relative,err := filepath.Rel(root,candidate)
			if err != nil { return nil,err }
			if relative == "." || (relative != ".." && !strings.HasPrefix(relative,".."+string(os.PathSeparator))) { return nil,fmt.Errorf("trusted executable must be outside workspace") }
		}
	}
	dir = resolvedDir
	data,err := json.Marshal(t)
	if err != nil { return nil,err }
	timeout := c.Timeout
	if timeout <= 0 { timeout = 10*time.Minute }
	ctx,cancel := context.WithTimeout(ctx,timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx,executable)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(string(data))
	for _,key := range []string{"PATH","LANG","LC_ALL","TMPDIR","HOME","USER","SSL_CERT_FILE","SSL_CERT_DIR"} {
		if value,ok := os.LookupEnv(key); ok { cmd.Env = append(cmd.Env,key+"="+value) }
	}
	if revision != "" { cmd.Env = append(cmd.Env,"AGENTKEEPER_VERIFY_COMMIT="+revision) }
	if cmd.Env == nil { cmd.Env = []string{} }
	cmd.Stderr = io.Discard
	out := &limitedBuffer{limit:4096}
	cmd.Stdout = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid:true,Pdeathsig:syscall.SIGKILL}
	cmd.Cancel = func()error {
		err := syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL)
		if err == syscall.ESRCH { return os.ErrProcessDone }
		return err
	}
	cmd.WaitDelay = 5*time.Second
	err = cmd.Run()
	if ctx.Err()!=nil{return nil,ctx.Err()}
	if out.truncated { return nil,fmt.Errorf("trusted command output exceeded limit") }
	if exit,ok:=err.(*exec.ExitError);ok && exit.ExitCode()==1{return out.data,err}
	if err!=nil{return nil,err}
	return out.data,nil
}

type limitedBuffer struct { data []byte; limit int; truncated bool }

func (b *limitedBuffer) Write(p []byte)(int,error) {
	n := b.limit-len(b.data)
	if n > len(p) { n = len(p) }
	b.data = append(b.data,p[:n]...)
	if n < len(p) { b.truncated = true }
	return len(p),nil
}
