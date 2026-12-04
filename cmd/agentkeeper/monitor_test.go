package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHeartbeatAndSecret(t *testing.T){
	calls:=0
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		calls++
		if r.Method!="GET" || r.ContentLength>0{t.Error("unexpected heartbeat payload")}
		w.WriteHeader(204)
	}))
	defer server.Close()
	if err:=heartbeat(context.Background(),server.Client(),server.URL);err!=nil || calls!=1{t.Fatalf("heartbeat: %v",err)}
	if err:=heartbeat(context.Background(),server.Client(),"http://example.invalid");err==nil{t.Fatal("insecure heartbeat accepted")}
	dir:=t.TempDir()
	path:=filepath.Join(dir,"token")
	if err:=os.WriteFile(path,[]byte("secret\n"),0600);err!=nil{t.Fatal(err)}
	if text,err:=privateSecret(path,nil);err!=nil || text!="secret"{t.Fatal("private secret read failed")}
	if _,err:=privateSecret(path,[]string{dir});err==nil{t.Fatal("workspace secret accepted")}
	if err:=os.Chmod(path,0644);err!=nil{t.Fatal(err)}
	if _,err:=privateSecret(path,nil);err==nil{t.Fatal("public secret accepted")}
}


func TestSecretRejectsWorkspaceAliases(t *testing.T){
	root:=t.TempDir()
	work:=filepath.Join(root,"work")
	alias:=filepath.Join(root,"alias")
	if err:=os.Mkdir(work,0700);err!=nil{t.Fatal(err)}
	if err:=os.Symlink(work,alias);err!=nil{t.Fatal(err)}
	external:=filepath.Join(root,"secret")
	internal:=filepath.Join(work,"secret")
	for _,p:=range []string{external,internal}{if err:=os.WriteFile(p,[]byte("test"),0600);err!=nil{t.Fatal(err)}}
	link:=filepath.Join(work,"link")
	if err:=os.Symlink(external,link);err!=nil{t.Fatal(err)}
	if _,err:=privateSecret(internal,[]string{alias});err==nil{t.Fatal("resolved workspace secret accepted")}
	if _,err:=privateSecret(link,[]string{work});err==nil{t.Fatal("workspace-controlled secret path accepted")}
	if text,err:=privateSecret(external,[]string{alias});err!=nil||text!="test"{t.Fatalf("external secret: %q %v",text,err)}
}
