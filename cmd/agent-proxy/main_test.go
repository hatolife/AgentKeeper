package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxy(t *testing.T){
	root:=t.TempDir()
	request:=`{"role":"worker"}`
	var out bytes.Buffer
	if err:=runAt(context.Background(),strings.NewReader(request),&out,root);err!=nil||!strings.Contains(out.String(),`"type":"not_started"`){t.Fatalf("missing endpoint: %s %v",out.String(),err)}
	if err:=os.Mkdir(filepath.Join(root,"worker"),0700);err!=nil{t.Fatal(err)}
	l,err:=net.Listen("unix",filepath.Join(root,"worker","control.sock"));if err!=nil{t.Fatal(err)};defer l.Close()
	done:=make(chan error,1)
	go func(){c,err:=l.Accept();if err!=nil{done<-err;return};defer c.Close();buf:=make([]byte,len(request)+1);_,err=io.ReadFull(c,buf);if err!=nil{done<-err;return};_,err=c.Write([]byte("{\"type\":\"result\"}\n"));done<-err}()
	out.Reset()
	if err:=runAt(context.Background(),strings.NewReader(request),&out,root);err!=nil{t.Fatal(err)}
	if err:=<-done;err!=nil{t.Fatal(err)}
	if out.String()!="{\"type\":\"result\"}\n"{t.Fatal(out.String())}
}
