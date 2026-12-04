package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/checks"
	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/engine"
	"github.com/hatolife/AgentKeeper/internal/state"
)

type options struct {
	configPath string
	mode string
	taskFile string
	taskID string
	instruction string
	role string
	workspace string
	codexHome string
	verifyCommand string
	reconcileCommand string
	progressCommand string
	once bool
}

type taskSpec struct {
	ID string `json:"id"`
	Title string `json:"title"`
	Objective string `json:"objective"`
	Acceptance string `json:"acceptance"`
	Priority int `json:"priority"`
	Dependencies []string `json:"dependencies"`
}

func init() {
	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime | log.Lshortfile)
}

func main() {
	var o options
	flag.StringVar(&o.configPath,"config","configs/example.json","設定ファイル")
	flag.StringVar(&o.mode,"mode","validate","validate, enqueue, status, run, pause, resume, retry, handoff")
	flag.StringVar(&o.taskFile,"task-file","","新規タスクJSON")
	flag.StringVar(&o.taskID,"task-id","","保留中のタスクID")
	flag.StringVar(&o.instruction,"instruction","","保留解除または引き継ぎの指示")
	flag.StringVar(&o.role,"role","","handoff対象のworkerまたはsupervisor")
	flag.StringVar(&o.workspace,"workspace","","作業対象Gitリポジトリ")
	flag.StringVar(&o.codexHome,"codex-home","","専用Codex認証・セッションディレクトリ")
	flag.StringVar(&o.verifyCommand,"verify-command","","管理者が指定した絶対パスの検証コマンド")
	flag.StringVar(&o.reconcileCommand,"reconcile-command","","管理者が指定した絶対パスの照合コマンド")
	flag.StringVar(&o.progressCommand,"progress-command","","管理者が指定した絶対パスの進捗コマンド")
	flag.BoolVar(&o.once,"once",false,"一操作のみ実行")
	flag.Parse()
	ctx,cancel := signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM)
	defer cancel()
	if err := run(ctx,o); err != nil { log.Print(err); os.Exit(1) }
}

// runは設定検証と明示された操作を実行する。
func run(ctx context.Context,o options) error {
	cfg,err := config.Load(o.configPath)
	if err != nil { return err }
	if o.mode == "validate" {
		log.Printf("configuration validated: state_dir=%q poll=%ds stall=%ds",cfg.StateDir,cfg.PollSeconds,cfg.StallSeconds)
		return nil
	}
	store,err := state.Open(cfg.StateDir)
	if err != nil { return err }
	defer store.Close()
	switch o.mode {
	case "enqueue":
		spec,err := readTask(o.taskFile)
		if err != nil { return err }
		return store.Update(func(s *state.State)error { return s.Add(state.Task{ID:spec.ID,Title:spec.Title,Objective:spec.Objective,Instruction:spec.Objective,Acceptance:spec.Acceptance,Priority:spec.Priority,Dependencies:spec.Dependencies},time.Now()) })
	case "status":
		st,err := store.Snapshot()
		if err != nil { return err }
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("","\t")
		return e.Encode(st)
	case "pause","resume":
		return store.Update(func(s *state.State)error { s.Paused = o.mode == "pause"; return nil })
	case "retry":
		return store.Update(func(s *state.State)error { return s.Requeue(o.taskID,o.instruction,true,time.Now()) })
	case "handoff":
		return store.Update(func(s *state.State)error { return s.Handoff(o.taskID,o.role,o.instruction,time.Now()) })
	case "run":
		return serve(ctx,cfg,store,o)
	default:
		return fmt.Errorf("unknown mode: %s",o.mode)
	}
}

func readTask(path string)(taskSpec,error) {
	var spec taskSpec
	f,err := os.Open(path)
	if err != nil { return spec,err }
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f,1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&spec); err != nil { return spec,err }
	var extra any
	if err := d.Decode(&extra); err != io.EOF { return spec,fmt.Errorf("unexpected trailing task data") }
	if spec.Objective == "" { return spec,fmt.Errorf("objective required") }
	return spec,nil
}

func serve(ctx context.Context,cfg config.Config,store *state.Store,o options)error {
	if o.workspace == "" || !filepath.IsAbs(o.verifyCommand) { return fmt.Errorf("run requires workspace and an absolute trusted verify-command") }
	dir,err := filepath.Abs(o.workspace)
	if err != nil { return err }
	dir,err = filepath.EvalSymlinks(dir)
	if err != nil { return err }
	if _,err := os.Stat(filepath.Join(dir,".git")); err != nil { return fmt.Errorf("workspace must be a Git repository: %w",err) }
	workspace := func(state.Task)(string,error){ return dir,nil }
	worker,workerHome,err := makeAdapter(cfg,cfg.WorkerAgent,o.codexHome,dir,store,workspace)
	if err != nil { return err }
	supervisor,supervisorHome,err := makeAdapter(cfg,cfg.SupervisorAgent,o.codexHome,dir,store,workspace)
	if err != nil { return err }
	if (isCommand(cfg.WorkerAgent) || isCommand(cfg.SupervisorAgent)) && (pathWithin(workerHome,supervisorHome) || pathWithin(supervisorHome,workerHome)) { return fmt.Errorf("external agent homes must be separated") }
	if err := store.Update(func(s *state.State)error {
		s.Recover(time.Now())
		return nil
	}); err != nil { return err }
	verification := checks.Commands{Workspace:workspace,VerifyCommand:o.verifyCommand,ReconcileCommand:o.reconcileCommand,ProgressCommand:o.progressCommand}
	e := engine.Engine{Store:store,Worker:worker,Supervisor:supervisor,Checks:verification,MaxAttempts:cfg.MaxAttempts}
	for {
		worked,err := e.Step(ctx)
		if errors.Is(err,context.Canceled) && ctx.Err() != nil { return nil }
		if err != nil { return err }
		if o.once || ctx.Err() != nil { return nil }
		if worked { continue }
		timer := time.NewTimer(time.Duration(cfg.PollSeconds)*time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}
