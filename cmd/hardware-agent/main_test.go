package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/hardware"
)

func TestSocket(t *testing.T){
	dir:=t.TempDir();if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
	cfg:=hardware.Config{Devices:map[string]map[string]hardware.Command{"board":{"test":{Executable:"/bin/true",TimeoutSeconds:1}}}}
	s,err:=hardware.Open(filepath.Join(dir,"state"),cfg,func(context.Context,hardware.Command)(string,error){return "ok",nil});if err!=nil{t.Fatal(err)};defer s.Close()
	ctx,cancel:=context.WithCancel(context.Background());done:=make(chan error,1)
	path:=filepath.Join(dir,"control.sock")
	go func(){done<-serve(ctx,path,s)}()
	defer func(){cancel();if err:=<-done;err!=nil{t.Error(err)}}()
	deadline:=time.Now().Add(time.Second)
	for { if _,err:=os.Stat(path);err==nil{break};if time.Now().After(deadline){t.Fatal("socket unavailable")};time.Sleep(time.Millisecond) }
	for _,tc:=range []struct{raw string; valid bool}{
		{`{"method":"execute","id":"abc","device":"board","action":"test"}`,true},
		{`{"method":"status","id":"abc"}`,true},
		{`{"method":"reconcile","id":"abc"}`,false},
		{`{"method":"execute","id":"def","device":"board","action":"test","args":["bad"]}`,false},
	}{
		c,err:=net.Dial("unix",path);if err!=nil{t.Fatal(err)}
		_ = c.SetDeadline(time.Now().Add(time.Second));_,err=c.Write([]byte(tc.raw+"\n"));if err!=nil{c.Close();t.Fatal(err)}
		var response reply;err=json.NewDecoder(c).Decode(&response);c.Close();if err!=nil{t.Fatal(err)}
		if (response.Error=="")!=tc.valid{t.Fatalf("unexpected response: %+v",response)}
	}
}
