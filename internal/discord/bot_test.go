package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/control"
	"github.com/hatolife/AgentKeeper/internal/state"
)

func settings()Settings{return Settings{GuildID:"1",ChannelID:"2",BotID:"3",AllowedUsers:[]string{"4"},TokenFile:"/secrets/token"}}
func message(id,author,content string)Message{
	m:=Message{ID:id,ChannelID:"2",Content:content}
	m.Author.ID=author
	return m
}

func TestPollAuthorizationReplayAndStop(t *testing.T){
	s:=settings()
	old:=message("10","4","<@3> stop")
	untrusted:=message("11","9","<@3> stop")
	pause:=message("12","4","<@3> pause")
	stop:=message("13","4","<@3> stop")
	botResume:=message("14","4","<@3> resume")
	botResume.Author.Bot=true
	editedResume:=message("15","4","<@3> resume")
	editedResume.EditedTimestamp="edited"
	resume:=message("16","4","<@3> resume")
	phase,replies:=0,0
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.Header.Get("Authorization")!="Bot test"{t.Error("missing bot authorization");w.WriteHeader(403);return}
		switch{
		case r.URL.Path=="/users/@me":fmt.Fprint(w,`{"id":"3","bot":true}`)
		case r.URL.Path=="/channels/2":fmt.Fprint(w,`{"id":"2","guild_id":"1"}`)
		case r.URL.Path=="/channels/2/messages" && r.Method=="GET":
			batch:=[]Message{old}
			if phase==1{batch=[]Message{editedResume,botResume,stop,pause,untrusted}}
			if phase==2{batch=[]Message{resume,stop}}
			_ = json.NewEncoder(w).Encode(batch)
		case r.URL.Path=="/channels/2/messages" && r.Method=="POST":
			replies++
			var body struct{Allowed struct{Parse []string `json:"parse"`} `json:"allowed_mentions"`}
			if err:=json.NewDecoder(r.Body).Decode(&body);err!=nil || body.Allowed.Parse==nil || len(body.Allowed.Parse)!=0{t.Error("mentions not disabled")}
			fmt.Fprint(w,"{}")
		default:t.Error("unexpected route");w.WriteHeader(404)
		}
	}))
	defer server.Close()
	makeBot:=func()*Bot{
		b,err:=New(s,"test")
		if err!=nil{t.Fatal(err)}
		b.base,b.client=server.URL,server.Client()
		return b
	}
	store,err:=state.Open(t.TempDir())
	if err!=nil{t.Fatal(err)}
	defer store.Close()
	c:=&control.Controller{Store:store}
	ctx,finish:=c.Begin(context.Background())
	defer finish()
	b:=makeBot()
	if err:=b.Poll(context.Background(),c);err!=nil{t.Fatal(err)}
	st,err:=store.Snapshot()
	if err!=nil || st.Paused || st.DiscordCursor!="10" || ctx.Err()!=nil{t.Fatal("historical command was applied")}
	phase=1
	if err:=b.Poll(context.Background(),c);err!=nil{t.Fatal(err)}
	st,err=store.Snapshot()
	if err!=nil || !st.Paused || st.DiscordCursor!="15" || ctx.Err()==nil || replies!=2{t.Fatalf("bad control state: %+v replies=%d",st,replies)}
	b=makeBot()
	if err:=b.Poll(context.Background(),c);err!=nil{t.Fatal(err)}
	if replies!=2{t.Fatal("replayed command")}
	phase=2
	if err:=b.Poll(context.Background(),c);err!=nil{t.Fatal(err)}
	st,err=store.Snapshot()
	if err!=nil || st.Paused || st.DiscordCursor!="16" || replies!=3{t.Fatal("resume failed")}
}

func TestRateLimit(t *testing.T){
	requests:=0
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		requests++
		w.WriteHeader(429)
		fmt.Fprint(w,`{"retry_after":3.5}`)
	}))
	defer server.Close()
	b,err:=New(settings(),"test")
	if err!=nil{t.Fatal(err)}
	b.base,b.client=server.URL,server.Client()
	now:=time.Now()
	if err:=b.Verify(context.Background());err==nil{t.Fatal("rate limit accepted")}
	if b.notBefore.Before(now.Add(3500*time.Millisecond)){t.Fatal("retry_after ignored")}
	if err:=b.Verify(context.Background());err==nil || requests!=1{t.Fatal("request repeated during backoff")}
}

func TestCommandScope(t *testing.T){
	s:=settings()
	for _,m:=range []Message{message("12","9","<@3> stop"),message("12","4","stop"),message("12","4","<@8> stop"),message("99999999999999999999999999999999999999","4","<@3> stop")}{
		if _,ok:=s.Command(m);ok{t.Fatal("unauthorized command accepted")}
	}
	m:=message("12","4","<@3> stop")
	m.ChannelID="9"
	if _,ok:=s.Command(m);ok{t.Fatal("wrong channel accepted")}
}

func TestPollNetworkFailure(t *testing.T){
	s:=settings()
	phase:=0
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch{
		case r.URL.Path=="/users/@me":fmt.Fprint(w,`{"id":"3","bot":true}`)
		case r.URL.Path=="/channels/2":fmt.Fprint(w,`{"id":"2","guild_id":"1"}`)
		case r.Method=="POST":fmt.Fprint(w,"{}")
		case phase==0:_ = json.NewEncoder(w).Encode([]Message{message("10","4","old")})
		case phase==1:w.WriteHeader(503)
		default:_ = json.NewEncoder(w).Encode([]Message{message("13","4","<@3> instruct task continue"),message("12","4","<@3> invalid"),message("11","4","<@3> pause")})
		}
	}))
	defer server.Close()
	b,err:=New(s,"test")
	if err!=nil{t.Fatal(err)}
	b.base,b.client=server.URL,server.Client()
	store,err:=state.Open(t.TempDir())
	if err!=nil{t.Fatal(err)}
	defer store.Close()
	if err:=store.Update(func(st *state.State)error{return st.Add(state.Task{ID:"task",Title:"task",Acceptance:"test"},time.Now())});err!=nil{t.Fatal(err)}
	c:=&control.Controller{Store:store}
	if err:=b.Poll(context.Background(),c);err!=nil{t.Fatal(err)}
	phase=1
	if err:=b.Poll(context.Background(),c);err==nil{t.Fatal("network failure accepted")}
	st,err:=store.Snapshot()
	if err!=nil || st.DiscordCursor!="10" || st.Paused{t.Fatal("network failure changed state")}
	phase=2
	b.notBefore=time.Time{}
	if err:=b.Poll(context.Background(),c);err!=nil{t.Fatal(err)}
	st,err=store.Snapshot()
	if err!=nil || !st.Paused || st.DiscordCursor!="13" || st.Tasks["task"].Instruction!="continue"{t.Fatalf("command recovery failed: %+v",st)}
}
