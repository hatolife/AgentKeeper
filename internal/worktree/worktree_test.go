package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestEnsure(t *testing.T) {
	if _,err := exec.LookPath("git"); err != nil { t.Skip("git unavailable") }
	ctx := context.Background()
	root := t.TempDir()
	repo := filepath.Join(root,"repo")
	if err := os.Mkdir(repo,0700); err != nil { t.Fatal(err) }
	for _,args := range [][]string{{"init"},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","--allow-empty","-m","initial"}} {
		if _,err := git(ctx,repo,args...); err != nil { t.Fatal(err) }
	}
	m := Manager{Repository:repo,Root:filepath.Join(root,"trees")}
	a,err := m.Ensure(ctx,"../../task-A")
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(a,"change.txt"),[]byte("keep"),0600); err != nil { t.Fatal(err) }
	b,err := m.Ensure(ctx,"task-B")
	if err != nil || a == b { t.Fatalf("separation: %s %s %v",a,b,err) }
	if _,err := os.Stat(filepath.Join(b,"change.txt")); !os.IsNotExist(err) { t.Fatalf("unexpected cross-task change: %v",err) }
	again,err := m.Ensure(ctx,"../../task-A")
	if err != nil || again != a { t.Fatalf("resume: %s %v",again,err) }
	data,err := os.ReadFile(filepath.Join(again,"change.txt"))
	if err != nil || string(data) != "keep" { t.Fatalf("change lost: %s %v",data,err) }
	if _,err := git(ctx,a,"checkout","--detach"); err != nil { t.Fatal(err) }
	if _,err := m.Ensure(ctx,"../../task-A"); err == nil { t.Fatal("accepted wrong branch") }
}


func TestControllerGitDisablesCheckoutHook(t *testing.T){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git unavailable")}
	ctx:=context.Background()
	root:=t.TempDir()
	repo:=filepath.Join(root,"repo")
	if err:=os.Mkdir(repo,0700);err!=nil{t.Fatal(err)}
	for _,args:=range [][]string{{"init"},{"-c","user.name=Test","-c","user.email=test@example.invalid","commit","--allow-empty","-m","initial"}}{
		if _,err:=git(ctx,repo,args...);err!=nil{t.Fatal(err)}
	}
	hook:=filepath.Join(repo,".git","hooks","post-checkout")
	if err:=os.WriteFile(hook,[]byte("#!/bin/sh\nprintf hook > "+filepath.Join(root,"unexpected")+"\n"),0700);err!=nil{t.Fatal(err)}
	m:=Manager{Repository:repo,Root:filepath.Join(root,"trees")}
	if _,err:=m.Ensure(ctx,"task");err!=nil{t.Fatal(err)}
	if _,err:=os.Stat(filepath.Join(root,"unexpected"));!os.IsNotExist(err){t.Fatal("checkout hook executed by controller")}
}
