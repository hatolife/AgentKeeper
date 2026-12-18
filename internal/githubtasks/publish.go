package githubtasks

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/hatolife/AgentKeeper/internal/state"
)

var commitPattern=regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
var branchPattern=regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)

func validBranch(s string)bool{
	return branchPattern.MatchString(s) && !strings.Contains(s,"..") && !strings.Contains(s,"//") && !strings.HasSuffix(s,"/") && !strings.HasSuffix(s,".") && !strings.HasSuffix(s,".lock")
}

func Branch(id string)string{return fmt.Sprintf("agentkeeper/%x",sha256.Sum256([]byte(id)))}

// CleanRevisionは作業ツリーの変更がなく、期待するブランチにいることを確認する。
func CleanRevision(ctx context.Context,dir,id string)(string,error){
	if !filepath.IsAbs(dir){return "",fmt.Errorf("absolute workspace required")}
	branch,err:=gitOutput(ctx,dir,nil,"symbolic-ref","--short","HEAD")
	if err!=nil || branch!=Branch(id){return "",fmt.Errorf("unexpected task branch")}
	// indexフラグで変更を隠した状態を検証済みとして扱わない。
	index,err:=gitOutput(ctx,dir,nil,"ls-files","-v","-z")
	if err!=nil{return "",err}
	for _,entry:=range strings.Split(index,"\x00"){
		if entry!="" && (len(entry)<2 || entry[0]!='H' || entry[1]!=' '){return "",fmt.Errorf("unsupported or hidden index entry")}
	}
	status,err:=gitOutput(ctx,dir,nil,"status","--porcelain=v1","--untracked-files=all","--ignore-submodules=none")
	if err!=nil || status!=""{return "",fmt.Errorf("task worktree must be clean")}
	sha,err:=gitOutput(ctx,dir,nil,"rev-parse","HEAD")
	if err!=nil || !commitPattern.MatchString(sha){return "",fmt.Errorf("invalid task commit")}
	return sha,nil
}

type pull struct{
	Number int `json:"number"`
	Head struct{
		Ref string `json:"ref"`
		SHA string `json:"sha"`
		Repo struct{FullName string `json:"full_name"`} `json:"repo"`
	} `json:"head"`
	Base struct{
		Ref string `json:"ref"`
		Repo struct{FullName string `json:"full_name"`} `json:"repo"`
	} `json:"base"`
}

// Publishは検証済みコミットを専用ブランチに公開し、同一PRを再利用する。
func (s *Source) Publish(ctx context.Context,t state.Task,push func(context.Context,state.Task)error)(int,error){
	if !s.Settings.Publish || t.Status!=state.Completed || t.SourceIssue<=0 || !strings.EqualFold(t.SourceRepository,s.Settings.Repository) || t.ID!=s.id(t.SourceIssue) || !commitPattern.MatchString(t.VerifiedCommit) || push==nil{return 0,fmt.Errorf("task is not authorized for publication")}
	var i issue
	if err:=s.get(ctx,"/repos/"+s.Settings.Repository+"/issues/"+strconv.Itoa(t.SourceIssue),&i);err!=nil{return 0,err}
	fresh,ok:=s.task(i)
	if !ok || fresh.SourceRevision!=t.SourceRevision{return 0,fmt.Errorf("source issue changed or no longer authorized")}
	branch:=Branch(t.ID)
	owner:=strings.SplitN(s.Settings.Repository,"/",2)[0]
	query:=url.Values{"state":{"all"},"head":{owner+":"+branch},"base":{s.Settings.BaseBranch},"per_page":{"100"}}
	path:="/repos/"+s.Settings.Repository+"/pulls"
	var existing []pull
	if err:=s.get(ctx,path+"?"+query.Encode(),&existing);err!=nil{return 0,err}
	for _,p:=range existing{
		if !s.matches(p,branch,t.VerifiedCommit){return 0,fmt.Errorf("existing pull request differs from verified commit")}
		return p.Number,nil
	}
	if err:=push(ctx,t);err!=nil{return 0,err}
	body,err:=json.Marshal(map[string]string{"title":fmt.Sprintf("AgentKeeper: issue #%d",t.SourceIssue),"head":branch,"base":s.Settings.BaseBranch,"body":fmt.Sprintf("Refs #%d\n\nIndependently verified commit: %s\nNo automatic merge.",t.SourceIssue,t.VerifiedCommit)})
	if err!=nil{return 0,err}
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,s.base+path,strings.NewReader(string(body)))
	if err!=nil{return 0,err}
	req.Header.Set("Authorization","Bearer "+s.Token)
	req.Header.Set("Accept","application/vnd.github+json")
	req.Header.Set("Content-Type","application/json")
	req.Header.Set("X-GitHub-Api-Version","2022-11-28")
	resp,err:=s.client.Do(req)
	if err!=nil{return 0,fmt.Errorf("GitHub PR request failed")}
	defer resp.Body.Close()
	if resp.StatusCode!=http.StatusCreated{return 0,fmt.Errorf("GitHub PR HTTP %d",resp.StatusCode)}
	data,err:=io.ReadAll(io.LimitReader(resp.Body,1<<20+1))
	if err!=nil || len(data)>1<<20{return 0,fmt.Errorf("invalid PR response")}
	var p pull
	if err:=json.Unmarshal(data,&p);err!=nil || !s.matches(p,branch,t.VerifiedCommit){return 0,fmt.Errorf("PR response did not match verified commit")}
	return p.Number,nil
}

func(s *Source) matches(p pull,branch,sha string)bool{
	return p.Number>0 && p.Head.Ref==branch && p.Head.SHA==sha && p.Base.Ref==s.Settings.BaseBranch && strings.EqualFold(p.Head.Repo.FullName,s.Settings.Repository) && strings.EqualFold(p.Base.Repo.FullName,s.Settings.Repository)
}

// PushVerifiedは一時bareリポジトリに検証済みコミットを隔離し、固定URLへ非強制pushする。
func(s *Source) PushVerified(ctx context.Context,t state.Task)error{
	if !s.Settings.Publish || t.Status!=state.Completed || !strings.EqualFold(t.SourceRepository,s.Settings.Repository) || t.ID!=s.id(t.SourceIssue) || !commitPattern.MatchString(t.VerifiedCommit){return fmt.Errorf("unauthorized push")}
	sha,err:=CleanRevision(ctx,t.Workspace,t.ID)
	if err!=nil || sha!=t.VerifiedCommit{return fmt.Errorf("worktree changed after verification")}
	root,err:=os.MkdirTemp("","agentkeeper-publish-")
	if err!=nil{return err}
	defer os.RemoveAll(root)
	bare,ref,err:=prepareBundle(ctx,root,t,sha)
	if err!=nil{return err}
	header:="Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+s.Token))
	env:=[]string{"GIT_CONFIG_COUNT=2","GIT_CONFIG_KEY_0=http.extraHeader","GIT_CONFIG_VALUE_0="+header,"GIT_CONFIG_KEY_1=http.followRedirects","GIT_CONFIG_VALUE_1=false"}
	_,err=gitOutput(ctx,bare,env,"push","--no-verify","--","https://github.com/"+s.Settings.Repository+".git",sha+":"+ref)
	return err
}

// prepareBundleは検証済みのコミットだけを一時リポジトリに取り込む。
func prepareBundle(ctx context.Context,root string,t state.Task,sha string)(string,string,error){
	bundle:=filepath.Join(root,"verified.bundle")
	ref:="refs/heads/"+Branch(t.ID)
	if _,err:=gitOutput(ctx,t.Workspace,nil,"bundle","create",bundle,ref);err!=nil{return "","",err}
	bare:=filepath.Join(root,"repo.git")
	format,err:=gitOutput(ctx,t.Workspace,nil,"rev-parse","--show-object-format")
	if err!=nil || (format!="sha1" && format!="sha256"){return "","",fmt.Errorf("unsupported Git object format")}
	if _,err:=gitOutput(ctx,root,nil,"init","--bare","--object-format="+format,bare);err!=nil{return "","",err}
	if _,err:=gitOutput(ctx,bare,nil,"fetch","--no-tags","--",bundle,ref+":"+ref);err!=nil{return "","",err}
	copied,err:=gitOutput(ctx,bare,nil,"rev-parse",ref)
	if err!=nil || copied!=sha{return "","",fmt.Errorf("bundled commit did not match verification")}
	return bare,ref,nil
}

// IncludesRevisionは依存成果物のコミットが現在のHEADに含まれることを検査する。
func IncludesRevision(ctx context.Context,dir,sha string)bool{
	if !commitPattern.MatchString(sha){return false}
	resolved,err:=gitOutput(ctx,dir,nil,"rev-parse","--verify","--end-of-options",sha+"^{commit}")
	if err!=nil || resolved!=sha{return false}
	_,err=gitOutput(ctx,dir,nil,"merge-base","--is-ancestor",sha,"HEAD")
	return err==nil
}

// gitOutputはグローバル設定・環境変数・対話認証を継承せず、エラー出力を公開しない。
func gitOutput(ctx context.Context,dir string,extra []string,args ...string)(string,error){
	all:=append([]string{"-c","core.hooksPath=/dev/null","-c","core.fsmonitor=false"},args...)
	cmd:=exec.CommandContext(ctx,"git",all...)
	cmd.Dir=dir
	cmd.Env=[]string{"GIT_NO_REPLACE_OBJECTS=1","GIT_CONFIG_NOSYSTEM=1","GIT_CONFIG_GLOBAL=/dev/null","GIT_TERMINAL_PROMPT=0","LC_ALL=C"}
	for _,key:=range []string{"PATH","HOME","SSL_CERT_FILE","SSL_CERT_DIR"}{if value,ok:=os.LookupEnv(key);ok{cmd.Env=append(cmd.Env,key+"="+value)}}
	cmd.Env=append(cmd.Env,extra...)
	out,err:=cmd.Output()
	if err!=nil{return "",fmt.Errorf("git operation %s failed",args[0])}
	return strings.TrimSpace(string(out)),nil
}
