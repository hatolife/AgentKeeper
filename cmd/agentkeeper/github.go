package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/hatolife/AgentKeeper/internal/githubtasks"
)

// githubSourceは作業リポジトリと許可されたGitHubリポジトリの一致を確認する。
func githubSource(ctx context.Context,s githubtasks.Settings,repo string,roots []string)(*githubtasks.Source,error){
	cmd:=exec.CommandContext(ctx,"git","remote","get-url","origin")
	cmd.Dir=repo
	out,err:=cmd.Output()
	if err!=nil{return nil,fmt.Errorf("GitHub import requires origin")}
	remote:=strings.TrimSuffix(strings.TrimSpace(string(out)),".git")
	repository:=strings.ToLower(s.Repository)
	switch strings.ToLower(remote){
	case "https://github.com/"+repository,"git@github.com:"+repository,"ssh://git@github.com/"+repository:
	default:return nil,fmt.Errorf("GitHub repository does not match origin")
	}
	path,err:=filepath.EvalSymlinks(s.TokenFile)
	if err!=nil{return nil,err}
	for _,root:=range roots{if pathWithin(root,path){return nil,fmt.Errorf("GitHub token file must be outside workspaces")}}
	f,err:=os.Open(path)
	if err!=nil{return nil,err}
	defer f.Close()
	info,err:=f.Stat()
	if err!=nil{return nil,err}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077!=0{return nil,fmt.Errorf("GitHub token file must be private")}
	data,err:=io.ReadAll(io.LimitReader(f,8193))
	if err!=nil || len(data)>8192{return nil,fmt.Errorf("invalid GitHub token file")}
	return githubtasks.New(s,strings.TrimSpace(string(data)))
}
