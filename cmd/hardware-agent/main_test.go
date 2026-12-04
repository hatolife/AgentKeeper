package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"bytes"
	"strings"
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
	cfg:=hardware.Config{Devices:map[string]map[string]hardware.Command{"board":{"test":{Executable:"/bin/true",TimeoutSeconds:1},"flash":{Executable:"/bin/true",Args:[]string{hardware.ArtifactArgument},TimeoutSeconds:1,MaxArtifactBytes:32}}}}
	s,err:=hardware.Open(filepath.Join(dir,"state"),cfg,func(_ context.Context,c hardware.Command)(string,error){
		if len(c.Args)>0{data,err:=os.ReadFile(c.Args[0]);if err!=nil||string(data)!="firmware"{return "",fmt.Errorf("bad staged firmware")}}
		return "ok",nil
	});if err!=nil{t.Fatal(err)};defer s.Close()
	ctx,cancel:=context.WithCancel(context.Background());done:=make(chan error,1)
	path:=filepath.Join(dir,"control.sock")
	go func(){done<-serve(ctx,path,s)}()
	defer func(){cancel();if err:=<-done;err!=nil{t.Error(err)}}()
	// ソケットファイルの出現ではなく、接続可能になった時点を起動完了とする。
	deadline:=time.Now().Add(3*time.Second)
	for {
		c,err:=net.DialTimeout("unix",path,100*time.Millisecond)
		if err==nil{c.Close();break}
		if time.Now().After(deadline){t.Fatalf("socket unavailable: %v",err)}
		time.Sleep(time.Millisecond)
	}
	digest:=fmt.Sprintf("%x",sha256.Sum256([]byte("firmware")))
	for _,tc:=range []struct{raw string; valid bool}{
		{`{"method":"execute","id":"abc","device":"board","action":"test"}`,true},
		{`{"method":"status","id":"abc"}`,true},
		{`{"method":"reconcile","id":"abc"}`,false},
		{`{"method":"execute","id":"def","device":"board","action":"test","args":["bad"]}`,false},
		{`{"method":"execute","id":"fw","device":"board","action":"flash","artifact_sha256":"`+digest+`","artifact":"ZmlybXdhcmU="}`,true},
		{`{"method":"execute","id":"fw","device":"board","action":"flash","artifact_sha256":"`+digest+`","artifact":"ZmlybXdhcmU="}`,true},
		{`{"method":"execute","id":"bad","device":"board","action":"flash","artifact_sha256":"`+digest+`","artifact":"YmFk"}`,false},
		{`{"method":"status","id":"fw","artifact":"ZmlybXdhcmU="}`,false},
	}{
		c,err:=net.Dial("unix",path);if err!=nil{t.Fatal(err)}
		_ = c.SetDeadline(time.Now().Add(time.Second));_,err=c.Write([]byte(tc.raw+"\n"));if err!=nil{c.Close();t.Fatal(err)}
		var response reply;err=json.NewDecoder(c).Decode(&response);c.Close();if err!=nil{t.Fatal(err)}
		if (response.Error=="")!=tc.valid{t.Fatalf("unexpected response: %+v",response)}
	}
}

func TestArtifactRequest(t *testing.T){
	path:=filepath.Join(t.TempDir(),"test.uf2")
	if err:=os.WriteFile(path,[]byte("example"),0600);err!=nil{t.Fatal(err)}
	r:=message{Method:"execute",ID:"test",Device:"board",Action:"flash"}
	if err:=attachArtifact(&r,path);err!=nil{t.Fatal(err)}
	if string(r.Artifact)!="example"||len(r.ArtifactSHA256)!=64{t.Fatalf("bad artifact: %+v",r)}
	data,err:=json.Marshal(r);if err!=nil{t.Fatal(err)}
	var received message
	if err:=readMessage(bytes.NewReader(append(data,'\n')),&received);err!=nil{t.Fatal(err)}
	if !bytes.Equal(received.Artifact,r.Artifact)||received.ArtifactSHA256!=r.ArtifactSHA256{t.Fatal("round trip failed")}
	if err:=attachArtifact(&message{Method:"status"},path);err==nil{t.Fatal("status artifact accepted")}
	if err:=readMessage(strings.NewReader(strings.Repeat("x",12<<20+1)+"\n"),&received);err==nil{t.Fatal("oversized frame accepted")}
	if err:=readMessage(strings.NewReader("{\"method\":\"execute\",\"artifact_path\":\"/etc/passwd\"}\n"),&received);err==nil{t.Fatal("host path accepted")}
}
