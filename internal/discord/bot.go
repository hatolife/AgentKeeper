package discord

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hatolife/AgentKeeper/internal/control"
	"github.com/hatolife/AgentKeeper/internal/state"
)

type Settings struct{
	GuildID string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
	BotID string `json:"bot_id"`
	AllowedUsers []string `json:"allowed_users"`
	TokenFile string `json:"token_file"`
	PollSeconds int `json:"poll_seconds,omitempty"`
	ReportSeconds int `json:"report_seconds,omitempty"`
	AlertUserID string `json:"alert_user_id,omitempty"`
	IncludeReasons bool `json:"include_reasons,omitempty"`
	SlashApplicationID string `json:"slash_application_id,omitempty"`
}

func snowflake(s string)uint64{n,err:=strconv.ParseUint(s,10,64);if err!=nil || strconv.FormatUint(n,10)!=s{return 0};return n}
func (s Settings) allowed(id string)bool{for _,user:=range s.AllowedUsers{if id==user{return true}};return false}
func (s Settings) Validate()error{
	if snowflake(s.GuildID)==0 || snowflake(s.ChannelID)==0 || snowflake(s.BotID)==0 || len(s.AllowedUsers)==0 || !filepath.IsAbs(s.TokenFile){return fmt.Errorf("Discord requires numeric guild/channel/bot/user IDs and absolute token file")}
	for _,id:=range s.AllowedUsers{if snowflake(id)==0 || id==s.BotID{return fmt.Errorf("invalid Discord user ID")}}
	if s.AlertUserID!="" && !s.allowed(s.AlertUserID){return fmt.Errorf("Discord alert user must be authorized")}
	if s.PollSeconds!=0 && (s.PollSeconds<5 || s.PollSeconds>3600){return fmt.Errorf("Discord poll_seconds must be 5..3600")}
	if s.ReportSeconds!=0 && (s.ReportSeconds<60 || s.ReportSeconds>86400){return fmt.Errorf("Discord report_seconds must be 60..86400")}
	if s.SlashApplicationID!="" && snowflake(s.SlashApplicationID)==0{return fmt.Errorf("invalid Discord application ID")}
	return nil
}
func(s Settings) PollInterval()time.Duration{if s.PollSeconds==0{return 10*time.Second};return time.Duration(s.PollSeconds)*time.Second}
func(s Settings) ReportInterval()time.Duration{if s.ReportSeconds==0{return 30*time.Minute};return time.Duration(s.ReportSeconds)*time.Second}
func(s Settings) scope()string{
	users:=append([]string(nil),s.AllowedUsers...)
	sort.Strings(users)
	return fmt.Sprintf("%x",sha256.Sum256([]byte(strings.Join(append([]string{s.GuildID,s.ChannelID,s.BotID},users...),":"))))
}

type Message struct{
	ID string `json:"id"`
	ChannelID string `json:"channel_id"`
	Content string `json:"content"`
	WebhookID string `json:"webhook_id"`
	EditedTimestamp string `json:"edited_timestamp"`
	Author struct{
		ID string `json:"id"`
		Bot bool `json:"bot"`
	} `json:"author"`
}

// Commandは許可された人間からのBot宛の明示的な指示だけを抽出する。
func(s Settings) Command(m Message)(string,bool){
	if m.ChannelID!=s.ChannelID || m.Author.Bot || m.WebhookID!="" || m.EditedTimestamp!="" || !s.allowed(m.Author.ID) || snowflake(m.ID)==0{return "",false}
	text:=strings.TrimSpace(m.Content)
	for _,prefix:=range []string{"<@"+s.BotID+">","<@!"+s.BotID+">"}{
		if strings.HasPrefix(text,prefix+" "){command:=strings.TrimSpace(strings.TrimPrefix(text,prefix));return command,command!=""}
	}
	return "",false
}

type Bot struct{
	Settings Settings
	token string
	base string
	client *http.Client
	verified bool
	notBefore time.Time
}

func New(s Settings,token string)(*Bot,error){
	if err:=s.Validate();err!=nil{return nil,err}
	if strings.TrimSpace(token)=="" || strings.ContainsAny(token,"\r\n"){return nil,fmt.Errorf("Discord bot token required")}
	return &Bot{Settings:s,token:token,base:"https://discord.com/api/v10",client:&http.Client{Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}},nil
}

func(b *Bot) delay(seconds float64){
	if math.IsNaN(seconds) || seconds<0 || seconds>float64(math.MaxInt64)/float64(time.Second){seconds=86400}
	until:=time.Now().Add(time.Duration(seconds*float64(time.Second)))
	if until.After(b.notBefore){b.notBefore=until}
}

func(b *Bot) request(ctx context.Context,method,path string,payload any,target any)error{
	if time.Now().Before(b.notBefore){return fmt.Errorf("Discord backoff active")}
	var reader io.Reader
	if payload!=nil{data,err:=json.Marshal(payload);if err!=nil{return err};reader=strings.NewReader(string(data))}
	req,err:=http.NewRequestWithContext(ctx,method,b.base+path,reader)
	if err!=nil{return err}
	req.Header.Set("Authorization","Bot "+b.token)
	req.Header.Set("User-Agent","DiscordBot (https://github.com/hatolife/AgentKeeper, 0)")
	if payload!=nil{req.Header.Set("Content-Type","application/json")}
	resp,err:=b.client.Do(req)
	if err!=nil{b.delay(10);return fmt.Errorf("Discord request failed")}
	defer resp.Body.Close()
	data,err:=io.ReadAll(io.LimitReader(resp.Body,2<<20+1))
	if err!=nil || len(data)>2<<20{return fmt.Errorf("invalid Discord response")}
	if resp.StatusCode==429{
		var limit struct{RetryAfter float64 `json:"retry_after"`}
		_ = json.Unmarshal(data,&limit)
		if seconds,e:=strconv.ParseFloat(resp.Header.Get("Retry-After"),64);e==nil && seconds>limit.RetryAfter{limit.RetryAfter=seconds}
		if limit.RetryAfter<=0{limit.RetryAfter=60}
		b.delay(limit.RetryAfter+1)
		return fmt.Errorf("Discord rate limited")
	}
	if resp.Header.Get("X-RateLimit-Remaining")=="0"{
		if seconds,e:=strconv.ParseFloat(resp.Header.Get("X-RateLimit-Reset-After"),64);e==nil{b.delay(seconds+0.1)}
	}
	if resp.StatusCode<200 || resp.StatusCode>=300{
		if resp.StatusCode==401 || resp.StatusCode==403{b.verified=false;b.delay(300)}else{b.delay(10)}
		return fmt.Errorf("Discord HTTP %d",resp.StatusCode)
	}
	if target!=nil && json.Unmarshal(data,target)!=nil{return fmt.Errorf("invalid Discord JSON")}
	return nil
}

func(b *Bot) Verify(ctx context.Context)error{
	if b.verified{return nil}
	var user struct{ID string `json:"id"`; Bot bool `json:"bot"`}
	if err:=b.request(ctx,http.MethodGet,"/users/@me",nil,&user);err!=nil{return err}
	if user.ID!=b.Settings.BotID || !user.Bot{b.delay(300);return fmt.Errorf("Discord bot identity mismatch")}
	var channel struct{ID string `json:"id"`; GuildID string `json:"guild_id"`}
	if err:=b.request(ctx,http.MethodGet,"/channels/"+b.Settings.ChannelID,nil,&channel);err!=nil{return err}
	if channel.ID!=b.Settings.ChannelID || channel.GuildID!=b.Settings.GuildID{b.delay(300);return fmt.Errorf("Discord channel scope mismatch")}
	b.verified=true
	return nil
}

func(b *Bot) messages(ctx context.Context,query url.Values)([]Message,error){
	var messages []Message
	if err:=b.request(ctx,http.MethodGet,"/channels/"+b.Settings.ChannelID+"/messages?"+query.Encode(),nil,&messages);err!=nil{return nil,err}
	for _,m:=range messages{if m.ChannelID!=b.Settings.ChannelID || snowflake(m.ID)==0{return nil,fmt.Errorf("Discord message identity mismatch")}}
	return messages,nil
}

// Sendは設定済みチャンネルにのみ送信し、意図しないメンションを無効化する。
func(b *Bot) Send(ctx context.Context,text string,alert bool)error{
	if err:=b.Verify(ctx);err!=nil{return err}
	users:=[]string{}
	if alert && b.Settings.AlertUserID!=""{users=append(users,b.Settings.AlertUserID);text="<@"+b.Settings.AlertUserID+"> "+text}
	runes:=[]rune(text)
	if len(runes)>1800{text=string(runes[:1800])+"…"}
	payload:=map[string]any{"content":text,"allowed_mentions":map[string]any{"parse":[]string{},"users":users}}
	return b.request(ctx,http.MethodPost,"/channels/"+b.Settings.ChannelID+"/messages",payload,nil)
}

// Pollは初回の過去メッセージを無視し、以後の指示を時系列に一度だけ適用する。
func(b *Bot) Poll(ctx context.Context,c *control.Controller)error{
	if err:=b.Verify(ctx);err!=nil{return err}
	st,err:=c.Store.Snapshot()
	if err!=nil{return err}
	scope:=b.Settings.scope()
	if st.DiscordScope!=scope{
		messages,err:=b.messages(ctx,url.Values{"limit":{"1"}})
		if err!=nil{return err}
		cursor:="0"
		for _,m:=range messages{if snowflake(m.ID)>snowflake(cursor){cursor=m.ID}}
		return c.Store.Update(func(s *state.State)error{s.DiscordScope,s.DiscordCursor=scope,cursor;return nil})
	}
	cursor:=snowflake(st.DiscordCursor)
	query:=url.Values{"limit":{"100"},"after":{st.DiscordCursor}}
	var messages []Message
	for page:=0;page<10;page++{
		batch,err:=b.messages(ctx,query)
		if err!=nil{return err}
		oldest:=uint64(math.MaxUint64)
		for _,m:=range batch{n:=snowflake(m.ID);if n<oldest{oldest=n};if n>cursor{messages=append(messages,m)}}
		if len(batch)<100 || oldest<=cursor{break}
		if page==9{return fmt.Errorf("Discord command backlog exceeds limit")}
		query=url.Values{"limit":{"100"},"before":{strconv.FormatUint(oldest,10)}}
	}
	sort.Slice(messages,func(i,j int)bool{return snowflake(messages[i].ID)<snowflake(messages[j].ID)})
	last:=st.DiscordCursor
	for _,m:=range messages{
		if snowflake(m.ID)<=snowflake(last){continue}
		last=m.ID
		command,ok:=b.Settings.Command(m)
		if !ok{continue}
		var reply string
		var interrupt bool
		err:=c.Store.Update(func(s *state.State)error{
			if s.DiscordScope!=scope || snowflake(m.ID)<=snowflake(s.DiscordCursor){return fmt.Errorf("stale Discord command")}
			var applyErr error
			reply,interrupt,applyErr=control.ApplyState(s,command,time.Now())
			if applyErr!=nil{reply="Command rejected.";interrupt=false}
			s.DiscordCursor=m.ID
			return nil
		})
		if err!=nil{return err}
		if interrupt{c.Interrupt()}
		if err:=b.Send(ctx,reply,false);err!=nil{return err}
	}
	return saveCursor(c.Store,scope,last)
}

var errNoCursorChange=fmt.Errorf("cursor unchanged")
func saveCursor(store *state.Store,scope,id string)error{
	err:=store.Update(func(s *state.State)error{
		if s.DiscordScope!=scope{return fmt.Errorf("Discord scope changed")}
		if snowflake(id)<=snowflake(s.DiscordCursor){return errNoCursorChange}
		s.DiscordCursor=id
		return nil
	})
	if err==errNoCursorChange{return nil}
	return err
}
