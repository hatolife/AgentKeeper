package githubtasks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`)

type Settings struct {
	Repository string `json:"repository"`
	Label string `json:"label"`
	TrustedAuthors []string `json:"trusted_authors"`
	TokenFile string `json:"token_file"`
	Publish bool `json:"publish,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
}

func (s Settings) Validate() error {
	if !repositoryPattern.MatchString(s.Repository) || strings.HasSuffix(s.Repository,"/.") || strings.HasSuffix(s.Repository,"/..") || strings.TrimSpace(s.Label) == "" || len(s.TrustedAuthors) == 0 { return fmt.Errorf("GitHub requires repository, label and trusted authors") }
	for _, author := range s.TrustedAuthors { if strings.TrimSpace(author) == "" { return fmt.Errorf("empty trusted author") } }
	if s.Publish && !validBranch(s.BaseBranch){return fmt.Errorf("publication requires an explicit base branch")}
	return nil
}

var errNoChange = fmt.Errorf("no GitHub state change")

type Source struct {
	Settings Settings
	Token string
	client *http.Client
	base string
}

func New(s Settings, token string) (*Source,error) {
	if err := s.Validate(); err != nil { return nil,err }
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token,"\r\n") { return nil,fmt.Errorf("GitHub token required") }
	return &Source{Settings:s,Token:token,base:"https://api.github.com",client:&http.Client{Timeout:20*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}},nil
}

type issue struct {
	Number int `json:"number"`
	Title string `json:"title"`
	Body string `json:"body"`
	State string `json:"state"`
	User struct { Login string `json:"login"` } `json:"user"`
	Labels []struct { Name string `json:"name"` } `json:"labels"`
	PullRequest json.RawMessage `json:"pull_request"`
}

func (s *Source) get(ctx context.Context,path string, target any) error {
	req,err := http.NewRequestWithContext(ctx,http.MethodGet,s.base+path,nil)
	if err != nil { return err }
	req.Header.Set("Authorization","Bearer "+s.Token)
	req.Header.Set("Accept","application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version","2022-11-28")
	resp,err := s.client.Do(req)
	if err != nil { return fmt.Errorf("GitHub request failed") }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { return fmt.Errorf("GitHub HTTP %d",resp.StatusCode) }
	data,err := io.ReadAll(io.LimitReader(resp.Body,8<<20+1))
	if err != nil || len(data)>8<<20 { return fmt.Errorf("GitHub response too large or unreadable") }
	if err := json.Unmarshal(data,target); err != nil { return fmt.Errorf("invalid GitHub response") }
	return nil
}

// Listは明示的に許可されたオープンIssueだけをタスクに変換する。
func (s *Source) List(ctx context.Context) ([]state.Task,error) {
	var tasks []state.Task
	for page:=1; page<=100; page++ {
		query:=url.Values{"state":{"open"},"labels":{s.Settings.Label},"per_page":{"100"},"page":{strconv.Itoa(page)}}
		var issues []issue
		if err:=s.get(ctx,"/repos/"+s.Settings.Repository+"/issues?"+query.Encode(),&issues); err!=nil { return nil,err }
		for _, i:=range issues { if task,ok:=s.task(i); ok { tasks=append(tasks,task) } }
		if len(issues)<100 { return tasks,nil }
	}
	return nil,fmt.Errorf("GitHub issue pagination limit reached")
}

func (s *Source) task(i issue) (state.Task,bool) {
	if i.Number<=0 || i.State!="open" || len(i.PullRequest)!=0 || strings.TrimSpace(i.Title)=="" || len(i.Body)>65536 { return state.Task{},false }
	trusted:=false
	for _, author:=range s.Settings.TrustedAuthors { if strings.EqualFold(author,i.User.Login) { trusted=true } }
	if !trusted { return state.Task{},false }
	labeled:=false
	priority:=0
	var dependencies []string
	for _, label:=range i.Labels {
		if label.Name==s.Settings.Label { labeled=true }
		if strings.HasPrefix(label.Name,"agentkeeper-depends-") {
			n,err:=strconv.Atoi(strings.TrimPrefix(label.Name,"agentkeeper-depends-"))
			if err!=nil || n<=0 || n==i.Number { return state.Task{},false }
			dependencies=append(dependencies,s.id(n))
		}
		if strings.HasPrefix(label.Name,"agentkeeper-priority-") {
			n,err:=strconv.Atoi(strings.TrimPrefix(label.Name,"agentkeeper-priority-"))
			if err!=nil || n<0 || n>100 { return state.Task{},false }
			if n>priority { priority=n }
		}
	}
	acceptance:=acceptanceSection(i.Body)
	if !labeled || acceptance=="" { return state.Task{},false }
	sort.Strings(dependencies)
	task:=state.Task{ID:s.id(i.Number),Title:i.Title,Objective:i.Body,Instruction:i.Body,Acceptance:acceptance,Priority:priority,Dependencies:dependencies,SourceRepository:strings.ToLower(s.Settings.Repository),SourceIssue:i.Number}
	data,_:=json.Marshal(task)
	task.SourceRevision=fmt.Sprintf("%x",sha256.Sum256(data))
	return task,true
}

func (s *Source) id(n int) string { return "github:"+strings.ToLower(s.Settings.Repository)+"#"+strconv.Itoa(n) }

func acceptanceSection(body string) string {
	var lines []string
	found:=false
	for _, line:=range strings.Split(strings.ReplaceAll(body,"\r\n","\n"),"\n") {
		heading:=strings.TrimSpace(line)
		if strings.HasPrefix(heading,"## ") {
			if found { break }
			found=heading=="## 完了条件" || strings.EqualFold(heading,"## Acceptance")
			continue
		}
		if found { lines=append(lines,line) }
	}
	return strings.TrimSpace(strings.Join(lines,"\n"))
}

// Syncは新規タスクを保存し、変更されていない許可済みIssueの実行集合を返す。
func (s *Source) Sync(ctx context.Context,store *state.Store,now time.Time) (map[string]bool,error) {
	tasks,err:=s.List(ctx)
	if err!=nil { return nil,err }
	eligible:=make(map[string]bool,len(tasks))
	err=store.Update(func(st *state.State)error{
		changed:=false
		for _, task:=range tasks {
			old,ok:=st.Tasks[task.ID]
			if !ok { if err:=st.Add(task,now);err!=nil{return err}; eligible[task.ID]=true; changed=true; continue }
			if old.SourceRepository==task.SourceRepository && old.SourceIssue==task.SourceIssue && old.SourceRevision==task.SourceRevision { eligible[task.ID]=true }else if st.SourceChanged(task.ID,now){changed=true}
		}
		if !changed{return errNoChange}
		return nil
	})
	if err!=nil && err!=errNoChange{return nil,err}
	return eligible,nil
}
