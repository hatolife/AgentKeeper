package checks

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestTrustedCommandWorkspaceSymlinks(t *testing.T) {
	root:=t.TempDir()
	workspace:=filepath.Join(root,"workspace")
	alias:=filepath.Join(root,"alias")
	if err:=os.Mkdir(workspace,0700);err!=nil{t.Fatal(err)}
	if err:=os.Symlink(workspace,alias);err!=nil{t.Fatal(err)}
	inside:=filepath.Join(workspace,"verify")
	outside:=filepath.Join(root,"trusted")
	for _,path:=range []string{inside,outside}{
		if err:=os.WriteFile(path,[]byte("#!/bin/sh\nprintf proof\n"),0700);err!=nil{t.Fatal(err)}
	}
	externalAlias:=filepath.Join(root,"inside-link")
	internalAlias:=filepath.Join(workspace,"outside-link")
	if err:=os.Symlink(inside,externalAlias);err!=nil{t.Fatal(err)}
	if err:=os.Symlink(outside,internalAlias);err!=nil{t.Fatal(err)}
	for _,tc:=range []struct{name,dir,path string; allow bool}{
		{"outside",alias,outside,true},
		{"inside-via-workspace-alias",alias,inside,false},
		{"inside-via-executable-alias",alias,externalAlias,false},
		{"outside-via-workspace-controlled-link",alias,internalAlias,false},
		{"inside-via-both-aliases",alias,filepath.Join(alias,"verify"),false},
	}{
		t.Run(tc.name,func(t *testing.T){
			c:=Commands{Workspace:func(state.Task)(string,error){return tc.dir,nil},VerifyCommand:tc.path,ReconcileCommand:tc.path,ProgressCommand:tc.path}
			ok,_,err:=c.Verify(context.Background(),state.Task{})
			if err!=nil||ok!=tc.allow{t.Fatalf("verify: %v %v",ok,err)}
			ok,_,err=c.Reconcile(context.Background(),state.Task{})
			if err!=nil||ok!=tc.allow{t.Fatalf("reconcile: %v %v",ok,err)}
			digest,err:=c.Progress(context.Background(),state.Task{})
			if (err==nil)!=tc.allow||(digest!="")!=tc.allow{t.Fatalf("progress: %q %v",digest,err)}
		})
	}
}

func TestVerifyRevisionPassesCommit(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const commit = "0123456789abcdef0123456789abcdef01234567"
	command := filepath.Join(root, "verify")
	script := "#!/bin/sh\ntest \"$AGENTKEEPER_VERIFY_COMMIT\" = " + commit + "\n"
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTKEEPER_VERIFY_COMMIT", commit)
	checks := Commands{
		Workspace: func(state.Task) (string, error) { return dir, nil },
		VerifyCommand: command,
	}
	if ok, _, err := checks.Verify(context.Background(), state.Task{}); ok || err != nil {
		t.Fatalf("inherited revision: ok=%v, err=%v", ok, err)
	}
	if ok, _, err := checks.VerifyRevision(context.Background(), state.Task{}, commit); !ok || err != nil {
		t.Fatalf("explicit revision: ok=%v, err=%v", ok, err)
	}
}
