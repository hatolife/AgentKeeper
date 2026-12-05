package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/githubtasks"
	"github.com/hatolife/AgentKeeper/internal/state"
)

// syncGitHubPausedは停止中の受入用キューを同期し、実行許可IDだけを表示する。
func syncGitHubPaused(ctx context.Context, cfg config.Config, store *state.Store, workspace string) error {
	if cfg.GitHub == nil || cfg.GitHub.Publish || workspace == "" {
		return fmt.Errorf("github-sync requires a workspace and GitHub import with publication disabled")
	}
	snapshot, err := store.Snapshot()
	if err != nil {
		return err
	}
	if !snapshot.Paused {
		return fmt.Errorf("github-sync requires a paused queue")
	}
	repo, err := filepath.Abs(workspace)
	if err != nil {
		return err
	}
	roots := []string{repo}
	if cfg.WorktreeRoot != "" {
		roots = append(roots, cfg.WorktreeRoot)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	source, err := githubSource(ctx, *cfg.GitHub, repo, roots)
	if err != nil {
		return err
	}
	eligible, err := source.Sync(ctx, store, time.Now())
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(eligible))
	for id := range eligible {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return json.NewEncoder(os.Stdout).Encode(struct {
		Eligible []string `json:"eligible"`
	}{Eligible: ids})
}

// githubSourceは作業リポジトリと許可されたGitHubリポジトリの一致を確認する。
func githubSource(ctx context.Context,s githubtasks.Settings,repo string,roots []string)(*githubtasks.Source,error){
	cmd:=exec.CommandContext(ctx,"git","remote","get-url","origin")
	cmd.Dir=repo
	cmd.Env=[]string{"GIT_CONFIG_NOSYSTEM=1","GIT_CONFIG_GLOBAL=/dev/null","GIT_TERMINAL_PROMPT=0","LC_ALL=C"}
	for _,key:=range []string{"PATH","HOME"}{if value,ok:=os.LookupEnv(key);ok{cmd.Env=append(cmd.Env,key+"="+value)}}
	out,err:=cmd.Output()
	if err!=nil{return nil,fmt.Errorf("GitHub import requires origin")}
	remote:=strings.TrimSuffix(strings.TrimSpace(string(out)),".git")
	repository:=strings.ToLower(s.Repository)
	switch strings.ToLower(remote){
	case "https://github.com/"+repository,"git@github.com:"+repository,"ssh://git@github.com/"+repository:
	default:return nil,fmt.Errorf("GitHub repository does not match origin")
	}
	token,err:=privateSecret(s.TokenFile,roots)
	if err!=nil{return nil,err}
	return githubtasks.New(s,token)
}
