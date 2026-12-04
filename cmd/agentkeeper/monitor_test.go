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
