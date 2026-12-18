package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/control"
	"github.com/hatolife/AgentKeeper/internal/discord"
	"github.com/hatolife/AgentKeeper/internal/state"
)

// startMonitoringはエージェントの実行とは独立して監視と遠隔操作を動かす。
func startMonitoring(ctx context.Context,cfg config.Config,c *control.Controller,w *control.Watch,roots []string)func(){
	ctx,cancel:=context.WithCancel(ctx)
	var wg sync.WaitGroup
	notices:=make(chan control.Notice,32)
	start:=func(run func()){wg.Add(1);go func(){defer wg.Done();run()}()}
	start(func(){
		interval:=time.Duration(cfg.StallSeconds)*time.Second/2
		if interval>10*time.Second{interval=10*time.Second}
		if interval<time.Second{interval=time.Second}
		ticker:=time.NewTicker(interval)
		defer ticker.Stop()
		for{
			select{
			case <-ctx.Done():return
			case now:=<-ticker.C:
				for _,n:=range w.Tick(now,time.Duration(cfg.StallSeconds)*time.Second+time.Second){
					log.Printf("watchdog: %s task=%q elapsed=%s",n.Kind,n.TaskID,n.Elapsed)
					if cfg.Discord!=nil{select{case notices<-n:default:log.Print("watchdog notification queue full")}}
				}
			}
		}
	})
	if cfg.Discord!=nil{start(func(){discordLoop(ctx,*cfg.Discord,c,roots,notices)})}
	if cfg.Discord!=nil && cfg.Discord.SlashApplicationID!="" {
		start(func() {
			token,err:=privateSecret(cfg.Discord.TokenFile,roots)
			if err!=nil{log.Print("Discord gateway token unavailable");return}
			bot,err:=discord.New(*cfg.Discord,token)
			if err!=nil{log.Print("Discord gateway setup failed");return}
			bot.RunGateway(ctx,c)
			if ctx.Err()==nil{log.Print("Discord gateway stopped")}
		})
	}
	if cfg.HeartbeatURLFile!=""{start(func(){heartbeatLoop(ctx,cfg.HeartbeatURLFile,roots)})}
	return func(){cancel();wg.Wait()}
}

type notification struct{text string;alert bool}

func discordLoop(ctx context.Context,s discord.Settings,c *control.Controller,roots []string,notices <-chan control.Notice){
	var bot *discord.Bot
	var token string
	var nextReport time.Time
	var pending []notification
	previous:=map[string]state.Status{}
	allCompleted:=false
	recent:=map[string]time.Time{}
	enqueue:=func(n notification){
		if len(pending)>=64{pending=pending[1:];log.Print("Discord notification queue full; oldest dropped")}
		pending=append(pending,n)
	}
	ticker:=time.NewTicker(s.PollInterval())
	defer ticker.Stop()
	for{
		if ctx.Err()!=nil{return}
		for{
			select{
			case n:=<-notices:enqueue(notification{text:fmt.Sprintf("Watchdog: %s, task=%s, elapsed=%s. No forced restart.",n.Kind,n.TaskID,n.Elapsed.Round(time.Second))})
			default:goto drained
			}
		}
	drained:
		now:=time.Now()
		st,err:=c.Store.Snapshot()
		if err==nil{
			completed:=0
			for id,t:=range st.Tasks{
				if t.Status==state.Completed{completed++}
				old,known:=previous[id]
				if (!known && t.Status==state.WaitHuman) || (known && old!=t.Status && (t.Status==state.WaitHuman || t.Status==state.Completed || t.Status==state.Blocked)){
					key:=id+":"+string(t.Status)
					if now.Sub(recent[key])>=30*time.Minute{
						message:=fmt.Sprintf("Task %s: %s",id,t.Status)
						if t.Status==state.WaitHuman || t.Status==state.Blocked{message+="\n"+control.TaskDetail(t,st.Paused,"")}
						if s.IncludeReasons && t.Status==state.WaitHuman{message+="\n"+t.ReviewReason+"\n"+t.LastReport}
						enqueue(notification{text:message,alert:t.Status==state.WaitHuman})
						recent[key]=now
					}
				}
				previous[id]=t.Status
			}
			if len(st.Tasks)>0 && completed==len(st.Tasks){
				if !allCompleted{enqueue(notification{text:"All currently registered tasks completed.",alert:true})}
				allCompleted=true
			}else{allCompleted=false}
		}
		newToken,secretErr:=privateSecret(s.TokenFile,roots)
		if secretErr!=nil{bot=nil;token=""}
		if secretErr==nil && (bot==nil || token!=newToken){
			bot,secretErr=discord.New(s,newToken)
			if secretErr==nil{token=newToken}
		}
		if bot!=nil && secretErr==nil{
			if err:=bot.Poll(ctx,c);err!=nil{log.Printf("Discord poll deferred: %v",err)}else{
				for len(pending)>0{
					if err:=bot.Send(ctx,pending[0].text,pending[0].alert);err!=nil{break}
					pending=pending[1:]
				}
				if !now.Before(nextReport){
					if current,err:=c.Store.Snapshot();err==nil{
						if err:=bot.Send(ctx,control.Summary(current,"status"),false);err==nil{nextReport=now.Add(s.ReportInterval())}
					}
				}
			}
		}else{log.Print("Discord unavailable; will retry")}
		select{case <-ctx.Done():return;case <-ticker.C:}
	}
}

// privateSecretは作業領域外の管理者専用ファイルから秘密を読む。
func privateSecret(path string,roots []string)(string,error){
	if !filepath.IsAbs(path){return "",fmt.Errorf("secret path must be absolute")}
	requested:=filepath.Clean(path)
	path,err:=filepath.EvalSymlinks(requested)
	if err!=nil{return "",err}
	for _,root:=range roots{
		resolved,err:=filepath.EvalSymlinks(root)
		if err!=nil{return "",err}
		for _,r:=range []string{filepath.Clean(root),resolved}{
			if pathWithin(r,requested)||pathWithin(r,path){return "",fmt.Errorf("secret must be outside workspaces")}
		}
	}
	f,err:=os.Open(path)
	if err!=nil{return "",err}
	defer f.Close()
	info,err:=f.Stat()
	if err!=nil{return "",err}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077!=0{return "",fmt.Errorf("secret file must be private")}
	data,err:=io.ReadAll(io.LimitReader(f,8193))
	if err!=nil || len(data)>8192{return "",fmt.Errorf("invalid secret file")}
	text:=strings.TrimSpace(string(data))
	if text=="" || strings.ContainsAny(text,"\r\n"){return "",fmt.Errorf("invalid secret")}
	return text,nil
}

func heartbeatLoop(ctx context.Context,path string,roots []string){
	client:=&http.Client{Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
	ticker:=time.NewTicker(time.Minute)
	defer ticker.Stop()
	for{
		if ctx.Err()!=nil{return}
		address,err:=privateSecret(path,roots)
		if err==nil{err=heartbeat(ctx,client,address)}
		if err!=nil{log.Print("external heartbeat unavailable; will retry")}
		select{case <-ctx.Done():return;case <-ticker.C:}
	}
}

// heartbeatは明示されたHTTPSの監視先へ情報を付加せず生存確認を送信する。
func heartbeat(ctx context.Context,client *http.Client,address string)error{
	u,err:=url.Parse(address)
	if err!=nil || u.Scheme!="https" || u.Host=="" || u.User!=nil || u.Fragment!=""{return fmt.Errorf("invalid heartbeat URL")}
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,address,nil)
	if err!=nil{return fmt.Errorf("invalid heartbeat request")}
	resp,err:=client.Do(req)
	if err!=nil{return fmt.Errorf("heartbeat request failed")}
	defer resp.Body.Close()
	if resp.StatusCode<200 || resp.StatusCode>=300{return fmt.Errorf("heartbeat rejected")}
	return nil
}
