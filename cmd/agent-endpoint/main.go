package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/codex"
	"github.com/hatolife/AgentKeeper/internal/engine"
)

type request struct {
	Version int `json:"version"`
	Role agent.Role `json:"role"`
	Workspace string `json:"workspace"`
	SessionID string `json:"session_id"`
	Provider string `json:"provider"`
	Model string `json:"model"`
	Prompt string `json:"prompt"`
	Schema json.RawMessage `json:"schema"`
}
type endpoint struct {
	role agent.Role
	provider string
	model string
	root string
	transport agent.Transport
	operations operationPolicy
}

func main(){
	log.SetFlags(log.Ltime|log.Lshortfile);log.SetOutput(os.Stderr)
	role:=flag.String("role","worker","worker or supervisor")
	driver:=flag.String("driver","codex","codex or command")
	provider:=flag.String("provider","openai","fixed provider")
	model:=flag.String("model","","fixed model")
	root:=flag.String("workspace-root","/work/trees","workspace root")
	home:=flag.String("home","/agent/home","private agent home")
	command:=flag.String("command","/opt/agentkeeper/tools/codex","trusted executable")
	socket:=flag.String("socket","/run/agentkeeper-agents/worker.sock","Unix socket")
	gitCommit:=flag.Bool("allow-git-commit",false,"allow fixed local worktree commit")
	hil:=flag.String("hardware-socket",os.Getenv("AK_WORKER_HARDWARE_SOCKET"),"administrator-approved hardware socket")
	flag.Parse()
	ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
	if err:=run(ctx,*role,*driver,*provider,*model,*root,*home,*command,*socket,operationPolicy{gitCommit:*gitCommit,hardwareSocket:*hil});err!=nil{log.Print(err);os.Exit(1)}
}

// runは役割とバックエンドを起動時の管理者設定に固定する。
func run(ctx context.Context,role,driver,provider,model,root,home,command,socket string,policies ...operationPolicy)error{
	var ops operationPolicy
	if len(policies)>0{ops=policies[0]}
	if (ops.gitCommit||ops.hardwareSocket!="")&&role!="worker"{return errors.New("operations require worker role")}
	if ops.hardwareSocket!=""&&!filepath.IsAbs(ops.hardwareSocket){return errors.New("absolute hardware socket required")}
	if os.Geteuid()==0{return errors.New("agent endpoint must run without root")}
	if role!="worker"&&role!="supervisor"||provider==""||model==""{return errors.New("role, provider and model required")}
	for _,p:=range []string{root,home,command,socket}{if !filepath.IsAbs(p){return errors.New("absolute paths required")}}
	var err error
	root,err=filepath.EvalSymlinks(root);if err!=nil{return err}
	if ops.gitCommit{
		ops.gitRepository=filepath.Join(filepath.Dir(root),"repo")
		if actual,err:=filepath.EvalSymlinks(ops.gitRepository);err!=nil||actual!=ops.gitRepository{return errors.New("fixed Git operation requires sibling project repo")}
	}
	home,err=filepath.EvalSymlinks(home);if err!=nil{return err}
	command,err=filepath.EvalSymlinks(command);if err!=nil{return err}
	if within(root,home)||within(home,root)||within(root,command){return errors.New("agent files must be outside workspace")}
	var transport agent.Transport
	switch driver{
	case "codex":
		if provider!="openai"{return errors.New("codex requires openai provider")}
		client:=codex.Client{Command:command,Home:home,Model:model}
		if err:=client.CheckSandbox(ctx,agent.Role(role));err!=nil{return err}
		transport=client
	case "command":transport=agent.Command{Executable:command,Home:home,Provider:provider,Model:model}
	default:return errors.New("invalid driver")
	}
	return serve(ctx,socket,endpoint{role:agent.Role(role),provider:provider,model:model,root:root,transport:transport,operations:ops})
}

func within(parent,child string)bool{
	rel,err:=filepath.Rel(parent,child)
	return err==nil&&rel!=".."&&!strings.HasPrefix(rel,".."+string(os.PathSeparator))
}

// serveは単一ターンずつ処理し、ソケットの所有者を管理者側で分離する。
func serve(ctx context.Context,path string,e endpoint)error{
	info,err:=os.Lstat(filepath.Dir(path));if err!=nil||!info.IsDir()||info.Mode().Perm()&0022!=0{return errors.New("protected socket directory required")}
	if info,err:=os.Lstat(path);err==nil{
		if info.Mode()&os.ModeSocket==0{return errors.New("socket path occupied")}
		c,err:=net.DialTimeout("unix",path,time.Second);if err==nil{c.Close();return errors.New("socket already active")}
		if !errors.Is(err,syscall.ECONNREFUSED){return errors.New("socket availability uncertain")}
		if err:=os.Remove(path);err!=nil{return err}
	}else if !os.IsNotExist(err){return err}
	l,err:=net.Listen("unix",path);if err!=nil{return err};defer l.Close()
	if err:=os.Chmod(path,0660);err!=nil{return err}
	done:=make(chan struct{});defer close(done)
	go func(){select{case <-ctx.Done():l.Close();case <-done:}}()
	for {c,err:=l.Accept();if err!=nil{if ctx.Err()!=nil{return nil};return err};e.handle(ctx,c)}
}

// handleは要求の役割・モデル・作業場所を照合してから実行する。
func (e endpoint) handle(parent context.Context,c net.Conn){
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(10*time.Second))
	reader:=bufio.NewReaderSize(c,2<<20)
	data,err:=reader.ReadSlice('\n');if err!=nil{return}
	var r request
	d:=json.NewDecoder(bytes.NewReader(data));d.DisallowUnknownFields()
	if d.Decode(&r)!=nil||d.Decode(new(any))!=io.EOF{return}
	reject:=func(){_ = c.SetWriteDeadline(time.Now().Add(time.Second));_ = json.NewEncoder(c).Encode(map[string]string{"type":"not_started"})}
	if r.Version!=1||r.Role!=e.role||r.Provider!=e.provider||r.Model!=e.model||!filepath.IsAbs(r.Workspace)||strings.TrimSpace(r.Prompt)==""||!json.Valid(r.Schema){reject();return}
	workspace,err:=filepath.EvalSymlinks(r.Workspace);if err!=nil||workspace==e.root||!within(e.root,workspace){reject();return}
	if _,err:=os.Stat(filepath.Join(workspace,".git"));err!=nil{reject();return}
	_ = c.SetReadDeadline(time.Time{})
	ctx,cancel:=context.WithTimeout(parent,45*time.Minute);defer cancel()
	go func(){_,_ = reader.ReadByte();cancel()}()
	enc:=json.NewEncoder(c)
	emit:=func(value any)error{_ = c.SetWriteDeadline(time.Now().Add(10*time.Second));err:=enc.Encode(value);if err!=nil{cancel()};return err}
	var session string
	activity:=false
	onSession:=func(id string)error{
		if id==""||(r.SessionID!=""&&r.SessionID!=id)||(session!=""&&session!=id){return errors.New("agent session mismatch")}
		if session==id{return nil}
		session=id
		return emit(map[string]string{"type":"session","session_id":id})
	}
	if e.role==agent.Worker{r.Prompt+=e.operations.prompt()}
	result,err:=e.transport.Run(ctx,agent.Request{Role:r.Role,Workspace:workspace,SessionID:r.SessionID,Prompt:r.Prompt,Schema:r.Schema,OnSession:onSession,OnActivity:func(_ string){activity=true;_ = emit(map[string]string{"type":"activity","activity":"agent"})}})
	if errors.Is(err,engine.ErrNotStarted)&&session==""&&!activity{reject();return}
	if err!=nil||ctx.Err()!=nil||!json.Valid([]byte(result.Message)){return}
	if err:=onSession(result.SessionID);err!=nil{return}
	if e.role==agent.Worker{result.Message=e.operations.apply(ctx,workspace,result.Message)}
	if ctx.Err()!=nil{return}
	_ = emit(map[string]any{"type":"result","message":json.RawMessage(result.Message)})
}
