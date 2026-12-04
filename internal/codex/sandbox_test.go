package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckSandbox(t *testing.T) {
	for _,tc:=range []struct{name,script string; role Role; fail bool}{
		{"worker", "printf worker > marker", Worker, false},
		{"supervisor", "test -f existing", Supervisor, false},
		{"worker-no-marker", "true", Worker, true},
		{"supervisor-write", "printf bad > marker", Supervisor, true},
		{"launch-failed", "exit 1", Worker, true},
	}{
		t.Run(tc.name,func(t *testing.T){
			dir:=t.TempDir()
			command:=filepath.Join(dir,"codex")
			if err:=os.WriteFile(command,[]byte("#!/bin/sh\nset -eu\ncase \" $* \" in *' sandbox linux '*) ;; *) exit 9;; esac\n"+tc.script+"\n"),0700);err!=nil{t.Fatal(err)}
			c:=Client{Command:command,Home:dir}
			err:=c.CheckSandbox(context.Background(),tc.role)
			if (err!=nil)!=tc.fail{t.Fatalf("unexpected result: %v",err)}
		})
	}
}
