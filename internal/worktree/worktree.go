package worktree

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Manager struct {
	Repository string
	Root string
	Base string
}

// Ensureはタスク専用の作業ツリーを確保し、既存の変更を保持する。
func (m Manager) Ensure(ctx context.Context, taskID string) (string, error) {
	if strings.TrimSpace(taskID) == "" || !filepath.IsAbs(m.Repository) || !filepath.IsAbs(m.Root) { return "",fmt.Errorf("task ID and absolute repository/root required") }
	if err := os.MkdirAll(m.Root,0700); err != nil { return "",err }
	root,err := filepath.EvalSymlinks(m.Root)
	if err != nil { return "",err }
	repo,err := filepath.EvalSymlinks(m.Repository)
	if err != nil { return "",err }
	if within(repo,root) || within(root,repo) { return "",fmt.Errorf("repository and worktree root must be disjoint") }
	common,err := git(ctx,repo,"rev-parse","--path-format=absolute","--git-common-dir")
	if err != nil { return "",err }
	hash := fmt.Sprintf("%x",sha256.Sum256([]byte(taskID)))
	branch := "agentkeeper/"+hash
	path := filepath.Join(root,hash)
	if info,err := os.Lstat(path); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 { return "",fmt.Errorf("unsafe worktree path") }
		return validate(ctx,path,branch,common)
	}else if !os.IsNotExist(err){ return "",err }
	base := m.Base
	if base == "" { base = "HEAD" }
	commit,err := git(ctx,repo,"rev-parse","--verify","--end-of-options",base+"^{commit}")
	if err != nil { return "",err }
	if _,err := git(ctx,repo,"show-ref","--verify","refs/heads/"+branch); err == nil {
		if _,err := git(ctx,repo,"worktree","add","--",path,branch); err != nil { return "",err }
	}else{
		if _,err := git(ctx,repo,"worktree","add","-b",branch,"--",path,commit); err != nil { return "",err }
	}
	return validate(ctx,path,branch,common)
}

func validate(ctx context.Context,path,branch,common string)(string,error){
	actual,err := git(ctx,path,"rev-parse","--path-format=absolute","--git-common-dir")
	if err != nil { return "",err }
	top,err := git(ctx,path,"rev-parse","--show-toplevel")
	if err != nil { return "",err }
	ref,err := git(ctx,path,"symbolic-ref","HEAD")
	if err != nil { return "",err }
	if actual != common || top != path || ref != "refs/heads/"+branch { return "",fmt.Errorf("worktree identity mismatch") }
	return path,nil
}

func within(parent,child string) bool {
	rel,err := filepath.Rel(parent,child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel,".."+string(filepath.Separator))
}

func git(ctx context.Context,dir string,args ...string)(string,error){
	cmd := exec.CommandContext(ctx,"git",args...)
	cmd.Dir = dir
	for _,entry := range os.Environ(){ if !strings.HasPrefix(entry,"GIT_"){ cmd.Env = append(cmd.Env,entry) } }
	cmd.Env = append(cmd.Env,"GIT_TERMINAL_PROMPT=0")
	out,err := cmd.Output()
	if err != nil { return "",fmt.Errorf("git %s: %w",args[0],err) }
	return strings.TrimSpace(string(out)),nil
}
