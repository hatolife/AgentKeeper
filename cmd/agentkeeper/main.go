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
	"strings"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/control"
	"github.com/hatolife/AgentKeeper/internal/checks"
	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/engine"
	"github.com/hatolife/AgentKeeper/internal/githubtasks"
	"github.com/hatolife/AgentKeeper/internal/state"
	"github.com/hatolife/AgentKeeper/internal/worktree"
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
	verifyCommit bool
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
	flag.StringVar(&o.mode,"mode","validate","validate, enqueue, status, metrics, run, github-sync, pause, resume, retry, handoff, wbs-candidates")
	flag.StringVar(&o.taskFile,"task-file","","新規タスクまたはmetricsの正解表JSON")
	flag.StringVar(&o.taskID,"task-id","","保留中のタスクID")
	flag.StringVar(&o.instruction,"instruction","","保留解除または引き継ぎの指示")
	flag.StringVar(&o.role,"role","","handoff対象のworkerまたはsupervisor")
	flag.StringVar(&o.workspace,"workspace","","作業対象Gitリポジトリ")
	flag.StringVar(&o.codexHome,"codex-home","","専用Codex認証・セッションディレクトリ")
	flag.StringVar(&o.verifyCommand,"verify-command","","管理者が指定した絶対パスの検証コマンド")
	flag.BoolVar(&o.verifyCommit,"verify-commit",false,"ローカルタスクも専用ブランチのコミットを検証対象にする")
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
	if o.mode == "wbs-candidates" { return inspectWBS(ctx,o.workspace,os.Stdout) }
	cfg,err := config.Load(o.configPath)
	if err != nil { return err }
	if o.mode == "validate" {
		log.Printf("configuration validated: state_dir=%q poll=%ds stall=%ds",cfg.StateDir,cfg.PollSeconds,cfg.StallSeconds)
		return nil
	}
	if o.mode == "status" || o.mode == "metrics" {
		st, err := state.ReadSnapshot(cfg.StateDir)
		if err != nil {
			return err
		}
		if o.mode == "metrics" { return reportMetrics(st,o.taskFile) }
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "\t")
		return e.Encode(st)
	}
	store,err := state.Open(cfg.StateDir)
	if err != nil { return err }
	defer store.Close()
	switch o.mode {
	case "enqueue":
		spec,err := readTask(o.taskFile)
		if err != nil { return err }
		return store.Update(func(s *state.State)error { return s.Add(state.Task{ID:spec.ID,Title:spec.Title,Objective:spec.Objective,Instruction:spec.Objective,Acceptance:spec.Acceptance,Priority:spec.Priority,Dependencies:spec.Dependencies},time.Now()) })
	case "pause","resume":
		return store.Update(func(s *state.State)error { s.Paused = o.mode == "pause"; return nil })
	case "retry":
		return store.Update(func(s *state.State)error { return s.Requeue(o.taskID,o.instruction,true,time.Now()) })
	case "handoff":
		return store.Update(func(s *state.State)error { return s.Handoff(o.taskID,o.role,o.instruction,time.Now()) })
	case "run":
		return serve(ctx,cfg,store,o)
	case "github-sync":
		return syncGitHubPaused(ctx, cfg, store, o.workspace)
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
	if o.verifyCommit && cfg.WorktreeRoot == "" { return fmt.Errorf("verify-commit requires a worktree root") }
	if cfg.KeyCore != nil && !o.verifyCommit { return fmt.Errorf("KeyCore intake requires verify-commit") }
	dir,err := filepath.Abs(o.workspace)
	if err != nil { return err }
	dir,err = filepath.EvalSymlinks(dir)
	if err != nil { return err }
	if _,err := os.Stat(filepath.Join(dir,".git")); err != nil { return fmt.Errorf("workspace must be a Git repository: %w",err) }
	workCtx:=ctx
	workspace := func(state.Task)(string,error){ return dir,nil }
	roots := []string{dir}
	if cfg.WorktreeRoot != "" {
		if err := os.MkdirAll(cfg.WorktreeRoot,0700); err != nil { return err }
		root,err := filepath.EvalSymlinks(cfg.WorktreeRoot)
		if err != nil { return err }
		if pathWithin(dir,root) || pathWithin(root,dir) { return fmt.Errorf("repository and worktree root must be disjoint") }
		roots = append(roots,root)
		manager := worktree.Manager{Repository:dir,Root:root,Base:cfg.BaseRef}
		workspace = func(t state.Task)(string,error){
			taskManager := manager
			if cfg.KeyCore!=nil && strings.HasPrefix(t.ID,"keycore-") && t.Workspace=="" {
				var err error
				taskManager,err=keyCoreWorktreeBase(workCtx,store,t,taskManager)
				if err!=nil{return "",err}
			}
			return taskManager.Ensure(workCtx,t.ID)
		}
	}
	stateDir,err := filepath.Abs(cfg.StateDir)
	if err != nil { return err }
	stateDir,err = filepath.EvalSymlinks(stateDir)
	if err != nil { return err }
	for _,root := range roots {
		if pathWithin(root,stateDir) || pathWithin(stateDir,root) { return fmt.Errorf("state directory must be separate from workspaces") }
		for _,command := range []string{o.verifyCommand,o.reconcileCommand,o.progressCommand} {
			if command == "" { continue }
			if !filepath.IsAbs(command) { return fmt.Errorf("trusted command must be absolute") }
			path,err := filepath.EvalSymlinks(command)
			if err != nil { return err }
			if pathWithin(root,path) { return fmt.Errorf("trusted command must be outside workspaces") }
		}
	}
	if cfg.KeyCore != nil {
		if err := validateKeyCorePaths(*cfg.KeyCore, roots); err != nil { return err }
	}
	var source *githubtasks.Source
	worker,workerHome,err := makeAdapter(cfg,cfg.WorkerAgent,o.codexHome,dir,store,workspace,roots[1:]...)
	if err != nil { return err }
	supervisor,supervisorHome,err := makeAdapter(cfg,cfg.SupervisorAgent,o.codexHome,dir,store,workspace,roots[1:]...)
	if err != nil { return err }
	if (isCommand(cfg.WorkerAgent) || isCommand(cfg.SupervisorAgent)) && (pathWithin(workerHome,supervisorHome) || pathWithin(supervisorHome,workerHome)) { return fmt.Errorf("external agent homes must be separated") }
	if err := store.Update(func(s *state.State)error {
		s.Recover(time.Now())
		return nil
	}); err != nil { return err }
	worker.RequireWorkspaceHandoff = cfg.WorktreeRoot != ""
	supervisor.RequireWorkspaceHandoff = cfg.WorktreeRoot != ""
	worker.IndependentFullSuite = cfg.KeyCore != nil
	supervisor.IndependentFullSuite = cfg.KeyCore != nil
	verification := checks.Commands{Workspace:workspace,VerifyCommand:o.verifyCommand,ReconcileCommand:o.reconcileCommand,ProgressCommand:o.progressCommand}
	e := engine.Engine{Store:store,Worker:worker,Supervisor:supervisor,Checks:publicationChecks{Commands:verification,store:store,verifyLocalCommit:o.verifyCommit},MaxAttempts:cfg.MaxAttempts}
	controller:=&control.Controller{Store:store}
	watch:=&control.Watch{}
	e.OnStart=func(t state.Task){watch.Start(t,time.Now())}
	e.OnFinish=func(t state.Task){watch.Finish(t,time.Now())}
	worker.OnActivity=func(id string,_ agent.Role,_ string){watch.Activity(id,time.Now())}
	supervisor.OnActivity=worker.OnActivity
	e.Worker,e.Supervisor=worker,supervisor
	stopMonitoring:=startMonitoring(ctx,cfg,controller,watch,roots)
	defer stopMonitoring()
	var eligible map[string]bool
	var keyCoreEligible map[string]bool
	var nextPoll,nextPublish time.Time
	e.Eligible=func(t state.Task)bool{
		if cfg.KeyCore!=nil && strings.HasPrefix(t.ID,"keycore-"){return keyCoreEligible[t.ID]}
		return t.SourceIssue==0 || eligible[t.ID]
	}
	for {
		worked,err:=func()(bool,error){
			cycleCtx,finish:=controller.Begin(ctx)
			watch.Pulse(time.Now())
			defer func(){finish();watch.Pulse(time.Now())}()
			workCtx=cycleCtx
		if cfg.GitHub!=nil && !time.Now().Before(nextPoll){
			pollCtx,cancel:=context.WithTimeout(cycleCtx,30*time.Second)
			source,err=githubSource(pollCtx,*cfg.GitHub,dir,roots)
			if err==nil{eligible,err=source.Sync(pollCtx,store,time.Now())}
			cancel()
			if err!=nil{source=nil;eligible=nil;log.Print("GitHub sync unavailable; will retry")}
			nextPoll=time.Now().Add(time.Duration(cfg.PollSeconds)*time.Second)
		}
		if cfg.KeyCore!=nil && !time.Now().Before(nextPoll){
			pollCtx,cancel:=context.WithTimeout(cycleCtx,30*time.Second)
			keyCoreEligible,err=syncKeyCore(pollCtx,cfg,store,dir)
			if err!=nil{keyCoreEligible=nil;log.Print("KeyCore intake unavailable; will retry")}
			cancel()
			nextPoll=time.Now().Add(time.Duration(cfg.PollSeconds)*time.Second)
		}
		if source!=nil && !time.Now().Before(nextPublish){
			if err:=publishPending(cycleCtx,store,source,eligible);err!=nil{return false,err}
			nextPublish=time.Now().Add(time.Minute)
		}
		return e.Step(cycleCtx)
		}()
		if errors.Is(err,context.Canceled) { if ctx.Err()!=nil{return nil};err=nil }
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
