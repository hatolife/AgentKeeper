package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/hatolife/AgentKeeper/internal/githubtasks"
)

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
