package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/hardware"
)

type message struct {
	Method string `json:"method"`
	ID string `json:"id"`
	Device string `json:"device,omitempty"`
	Action string `json:"action,omitempty"`
}
type reply struct {
	Record hardware.Record `json:"record"`
	Error string `json:"error,omitempty"`
}

func main(){
	log.SetOutput(os.Stderr);log.SetFlags(log.Ltime|log.Lshortfile)
	mode:=flag.String("mode","call","serve, call, or reconcile")
	socket:=flag.String("socket","/run/agentkeeper-hardware/control.sock","Unix socket")
	config:=flag.String("config","/etc/agentkeeper/hardware.json","administrator configuration")
	state:=flag.String("state","/var/lib/agentkeeper-hardware","private state directory")
	id:=flag.String("id","","operation ID for reconciliation")
	confirm:=flag.Bool("confirm-reviewed",false,"confirm physical state was reviewed")
	flag.Parse()
	ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
	if err:=run(ctx,*mode,*socket,*config,*state,*id,*confirm);err!=nil{log.Print(err);os.Exit(1)}
}

// runはクライアント操作と管理者操作を分離する。
func run(ctx context.Context,mode,socket,config,state,id string,confirm bool)error{
	if mode=="call"{
		var req message
		if err:=readMessage(os.Stdin,&req);err!=nil{return err}
		var dial net.Dialer
		conn,err:=dial.DialContext(ctx,"unix",socket);if err!=nil{return err};defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3700*time.Second))
		if err:=json.NewEncoder(conn).Encode(req);err!=nil{return err}
		var response reply
		if err:=json.NewDecoder(io.LimitReader(conn,1<<20)).Decode(&response);err!=nil{return err}
		if err:=json.NewEncoder(os.Stdout).Encode(response);err!=nil{return err}
		if response.Error!=""{return errors.New(response.Error)}
		return nil
	}
	if mode!="serve"&&mode!="reconcile"{return errors.New("invalid mode")}
	if os.Geteuid()==0{return errors.New("hardware agent must run without root")}
	f,err:=os.Open(config);if err!=nil{return err};defer f.Close()
	info,err:=f.Stat();if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0022!=0{return errors.New("configuration must not be group/world writable")}
	var cfg hardware.Config
	d:=json.NewDecoder(io.LimitReader(f,1<<20));d.DisallowUnknownFields()
	if err:=d.Decode(&cfg);err!=nil{return err};if d.Decode(new(any))!=io.EOF{return errors.New("trailing configuration")}
	s,err:=hardware.Open(state,cfg,nil);if err!=nil{return err};defer s.Close()
	if mode=="reconcile"{
		if !confirm{return errors.New("explicit physical review confirmation required")}
		rec,err:=s.Reconcile(id);if err!=nil{return err};return json.NewEncoder(os.Stdout).Encode(rec)
	}
	return serve(ctx,socket,s)
}

func readMessage(r io.Reader,out *message)error{
	line,err:=bufio.NewReaderSize(r,65536).ReadSlice('\n');if err!=nil{return errors.New("invalid request line")}
	d:=json.NewDecoder(bytes.NewReader(line));d.DisallowUnknownFields()
	if err:=d.Decode(out);err!=nil{return errors.New("invalid request")};if d.Decode(new(any))!=io.EOF{return errors.New("trailing request data")};return nil
}

// serveは管理者が作成した書き込み制限付きディレクトリ内のソケットだけを公開する。
func serve(ctx context.Context,path string,s *hardware.Service)error{
	if !filepath.IsAbs(path){return errors.New("absolute socket path required")}
	info,err:=os.Lstat(filepath.Dir(path));if err!=nil||!info.IsDir()||info.Mode().Perm()&0022!=0{return errors.New("private socket directory required")}
	if info,err:=os.Lstat(path);err==nil{
		if info.Mode()&os.ModeSocket==0{return errors.New("socket path already exists")}
		conn,err:=net.DialTimeout("unix",path,time.Second);if err==nil{conn.Close();return errors.New("socket already active")}
		if !errors.Is(err,syscall.ECONNREFUSED){return errors.New("socket availability uncertain")}
		if err:=os.Remove(path);err!=nil{return err}
	}else if !os.IsNotExist(err){return err}
	l,err:=net.Listen("unix",path);if err!=nil{return err};defer l.Close()
	if err:=os.Chmod(path,0660);err!=nil{return err}
	done:=make(chan struct{});defer close(done)
	go func(){select{case <-ctx.Done():l.Close();case <-done:}}()
	var wg sync.WaitGroup;defer wg.Wait()
	slots:=make(chan struct{},8)
	for{
		c,err:=l.Accept();if err!=nil{if ctx.Err()!=nil{return nil};return err}
		select{case slots<-struct{}{}:default:c.Close();continue}
		wg.Add(1);go func(){defer wg.Done();defer func(){<-slots}();handle(ctx,c,s)}()
	}
}

func handle(ctx context.Context,c net.Conn,s *hardware.Service){
	defer c.Close();_ = c.SetReadDeadline(time.Now().Add(5*time.Second))
	var req message
	var rec hardware.Record
	err:=readMessage(c,&req)
	if err==nil{
		switch req.Method{case "execute":rec,err=s.Execute(ctx,hardware.Request{ID:req.ID,Device:req.Device,Action:req.Action});case "status":rec,err=s.Status(req.ID);default:err=errors.New("method not allowed")}
	}
	response:=reply{Record:rec};if err!=nil{response.Error=err.Error()}
	_ = c.SetWriteDeadline(time.Now().Add(5*time.Second));_ = json.NewEncoder(c).Encode(response)
}
