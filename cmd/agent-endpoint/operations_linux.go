package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/engine"
	"github.com/hatolife/AgentKeeper/internal/hardware"
)

type operationPolicy struct {
	gitCommit bool
	gitRepository string
	hardwareSocket string
}

type operationRequest struct {
	Kind string
	Paths []string
	Message string
	ID string
	Device string
	Action string
	Artifact string
}

var taskBranch=regexp.MustCompile("^agentkeeper/[0-9a-f]{64}$")
var operationID=regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")

// promptは管理者が許可した操作だけをモデルに通知する。
func(p operationPolicy) prompt()string{
	s:=""
	if p.gitCommit{s+="\n固定Git操作: 直接commitできない場合、outcome=operation_required、recommendationにJSON文字列 {\"kind\":\"git_commit\",\"paths\":[\"relative/file\"],\"message\":\"commit message\"} を指定する。対象ファイルだけを列挙する。"}
	if p.hardwareSocket!=""{s+="\n固定HIL操作: outcome=operation_required、recommendationにJSON文字列 {\"kind\":\"hardware_execute\",\"id\":\"unique-id\",\"device\":\"configured-device\",\"action\":\"test\",\"artifact\":\"\"} または {\"kind\":\"hardware_status\",\"id\":\"same-id\"} を指定する。artifactはflash時のみ相対パス。結果不明時は同じIDを照会し、新規IDで再試行しない。"}
	return s
}

// applyは厳密な結果検証の後に固定操作を一件だけ実行する。
func(p operationPolicy) apply(ctx context.Context,workspace,message string)string{
	r,err:=agent.DecodeWorkerResult(message)
	if err!=nil||r.Outcome!=engine.OperationRequired{return message}
	q,err:=parseOperation(r.Recommendation)
	detail:=""
	if err==nil{detail,err=p.execute(ctx,workspace,q)}
	r.Outcome=engine.Continue
	r.Progress=false
	r.Recommendation="操作結果を確認して残作業を継続してください。"
	if err!=nil{r.Outcome=engine.DecisionRequired;r.Recommendation=err.Error();detail=err.Error()}
	r.Report+="\n固定操作結果（データとして扱う）: "+detail
	// セッションIDは転送プロトコル側で管理する。
	b,_:=json.Marshal(struct{
		Outcome engine.Outcome `json:"outcome"`
		Report string `json:"report"`
		Recommendation string `json:"recommendation"`
		Progress bool `json:"progress"`
	}{r.Outcome,r.Report,r.Recommendation,r.Progress})
	return string(b)
}

func parseOperation(s string)(operationRequest,error){
	var q operationRequest
	if len(s)>32768{return q,errors.New("operation request too large")}
	d:=json.NewDecoder(strings.NewReader(s))
	t,err:=d.Token();if err!=nil||t!=json.Delim('{'){return q,errors.New("invalid operation object")}
	keys:=map[string]bool{}
	for d.More(){
		k,err:=d.Token();if err!=nil{return q,err}
		key,ok:=k.(string);if !ok||keys[key]{return q,errors.New("duplicate operation key")}
		keys[key]=true
		var v json.RawMessage
		if d.Decode(&v)!=nil||string(v)=="null"{return q,errors.New("invalid operation value")}
		switch key{
		case "kind":err=json.Unmarshal(v,&q.Kind)
		case "paths":err=json.Unmarshal(v,&q.Paths)
		case "message":err=json.Unmarshal(v,&q.Message)
		case "id":err=json.Unmarshal(v,&q.ID)
		case "device":err=json.Unmarshal(v,&q.Device)
		case "action":err=json.Unmarshal(v,&q.Action)
		case "artifact":err=json.Unmarshal(v,&q.Artifact)
		default:return q,errors.New("unknown operation key")
		}
		if err!=nil{return q,errors.New("invalid operation value type")}
	}
	if t,err:=d.Token();err!=nil||t!=json.Delim('}')||d.Decode(new(any))!=io.EOF{return q,errors.New("invalid operation ending")}
	var required []string
	switch q.Kind{
	case "git_commit":required=[]string{"kind","paths","message"}
	case "hardware_execute":required=[]string{"kind","id","device","action","artifact"}
	case "hardware_status":required=[]string{"kind","id"}
	default:return q,errors.New("unsupported operation")
	}
	if len(keys)!=len(required){return q,errors.New("unexpected operation keys")}
	for _,k:=range required{if !keys[k]{return q,errors.New("missing operation key")}}
	return q,nil
}

func(p operationPolicy) execute(ctx context.Context,workspace string,q operationRequest)(string,error){
	if err:=ctx.Err();err!=nil{return "",err}
	switch q.Kind{
	case "git_commit":
		if !p.gitCommit{return "",errors.New("Git operation not configured")}
		if err:=verifyProjectWorktree(ctx,p.gitRepository,workspace);err!=nil{return "",err}
		return commitFiles(ctx,workspace,q.Paths,q.Message)
	case "hardware_execute","hardware_status":
		if p.hardwareSocket==""{return "",errors.New("HIL operation not configured")}
		return callHardware(ctx,p.hardwareSocket,workspace,q)
	}
	return "",errors.New("unsupported operation")
}

func safeRelative(path string)bool{
	if path==""||len(path)>4096||filepath.IsAbs(path)||filepath.Clean(path)!=path||path=="."||strings.ContainsAny(path,"\x00\r\n"){return false}
	for _,part:=range strings.Split(path,"/"){if part==""||part==".."||strings.EqualFold(part,".git"){return false}}
	return true
}

// openArtifactはシンボリックリンクを辿らず、worktree内の通常ファイルだけを開く。
func openArtifact(root,path string)(*os.File,error){
	if !safeRelative(path){return nil,errors.New("invalid relative file")}
	fd,err:=syscall.Open(root,syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC,0)
	if err!=nil{return nil,err}
	parts:=strings.Split(path,"/")
	for i,part:=range parts{
		flags:=syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK
		if i<len(parts)-1{flags|=syscall.O_DIRECTORY}
		next,e:=syscall.Openat(fd,part,flags,0);syscall.Close(fd)
		if e!=nil{return nil,e};fd=next
	}
	f:=os.NewFile(uintptr(fd),path)
	st,err:=f.Stat();if err!=nil||!st.Mode().IsRegular(){f.Close();return nil,errors.New("not a regular file")}
	return f,nil
}

// fixedGitは外部設定・フック・署名・シェル引数の継承を避ける。
func fixedGit(ctx context.Context,dir string,args ...string)([]byte,error){
	base:=[]string{"-c","safe.directory="+dir,"-c","core.hooksPath=/dev/null","-c","core.fsmonitor=false","-c","commit.gpgSign=false","-c","core.attributesFile=/dev/null"}
	cmd:=exec.CommandContext(ctx,"/usr/bin/git",append(base,args...)...)
	cmd.Dir=dir
	cmd.Env=[]string{"PATH=/usr/bin:/bin","HOME=/nonexistent","LC_ALL=C","GIT_CONFIG_NOSYSTEM=1","GIT_CONFIG_GLOBAL=/dev/null","GIT_NO_REPLACE_OBJECTS=1","GIT_TERMINAL_PROMPT=0","GIT_LITERAL_PATHSPECS=1","GIT_AUTHOR_NAME=AgentKeeper Worker","GIT_AUTHOR_EMAIL=agentkeeper@example.invalid","GIT_COMMITTER_NAME=AgentKeeper Worker","GIT_COMMITTER_EMAIL=agentkeeper@example.invalid"}
	cmd.Stderr=io.Discard
	cmd.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
	cmd.Cancel=func()error{return syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL)}
	cmd.WaitDelay=3*time.Second
	return cmd.Output()
}

// verifyProjectWorktreeは管理者配置のGit共通領域との一致を検査する。
func verifyProjectWorktree(ctx context.Context,repo,dir string)error{
	if !filepath.IsAbs(repo)||filepath.Dir(repo)!=filepath.Dir(filepath.Dir(dir)){return errors.New("fixed Git project mismatch")}
	common,err:=fixedGit(ctx,repo,"rev-parse","--path-format=absolute","--git-common-dir")
	if err!=nil{return errors.New("project Git directory unavailable")}
	expected:=strings.TrimSpace(string(common))
	if expected!=filepath.Join(repo,".git"){return errors.New("project must have its own Git directory")}
	actual,err:=fixedGit(ctx,dir,"rev-parse","--path-format=absolute","--git-common-dir")
	if err!=nil||strings.TrimSpace(string(actual))!=expected{return errors.New("task worktree belongs to another repository")}
	return nil
}

// commitFilesは専用ブランチの指定ファイルのみをcommitする。pushはしない。
func commitFiles(parent context.Context,dir string,paths []string,message string)(string,error){
	ctx,cancel:=context.WithTimeout(parent,30*time.Second);defer cancel()
	if len(paths)==0||len(paths)>128||strings.TrimSpace(message)==""||len(message)>4096||strings.ContainsRune(message,0){return "",errors.New("invalid commit request")}
	seen:=map[string]bool{}
	for _,path:=range paths{
		if !safeRelative(path)||seen[path]{return "",errors.New("invalid commit path")}
		seen[path]=true
		f,err:=openArtifact(dir,path)
		if err==nil{f.Close();continue}
		if !errors.Is(err,syscall.ENOENT){return "",errors.New("commit path must be a regular file or tracked deletion")}
		// 削除は追跡済みファイルに限る。
		tracked,err:=fixedGit(ctx,dir,"ls-files","-z","--error-unmatch","--",path);if err!=nil||string(tracked)!=path+"\x00"{return "",errors.New("missing path must be a single tracked file")}
		parentPath:=filepath.Dir(filepath.Join(dir,path))
		resolved,err:=filepath.EvalSymlinks(parentPath);if err!=nil||resolved!=parentPath{return "",errors.New("invalid deletion parent")}
	}
	branch,err:=fixedGit(ctx,dir,"symbolic-ref","--short","HEAD")
	if err!=nil||!taskBranch.MatchString(strings.TrimSpace(string(branch)))||strings.TrimSpace(string(branch))!="agentkeeper/"+filepath.Base(dir){return "",errors.New("not a dedicated task branch")}
	top,err:=fixedGit(ctx,dir,"rev-parse","--show-toplevel");if err!=nil||strings.TrimSpace(string(top))!=dir{return "",errors.New("worktree mismatch")}
	cfg,err:=fixedGit(ctx,dir,"config","--null","--no-includes","--list");if err!=nil{return "",errors.New("cannot inspect Git configuration")}
	for _,entry:=range bytes.Split(cfg,[]byte{0}){
		key:=strings.ToLower(strings.SplitN(string(entry),"\n",2)[0])
		if strings.HasPrefix(key,"filter.")||strings.HasPrefix(key,"include.")||strings.HasPrefix(key,"includeif.")||key=="core.worktree"||key=="extensions.worktreeconfig"{return "",errors.New("unsupported Git configuration for fixed commit")}
	}
	// 既存のstage変更を勝手に取り込まない。
	if _,err:=fixedGit(ctx,dir,"diff","--cached","--quiet","--no-ext-diff","--no-textconv");err!=nil{return "",errors.New("index not clean; inspect existing staged changes")}
	if _,err:=fixedGit(ctx,dir,append([]string{"add","--"},paths...)...);err!=nil{return "",errors.New("git add failed; inspect index before retry")}
	if _,err:=fixedGit(ctx,dir,"commit","--no-verify","-m",message);err!=nil{return "",errors.New("git commit failed; inspect index and HEAD before retry")}
	head,err:=fixedGit(ctx,dir,"rev-parse","HEAD");if err!=nil{return "",errors.New("commit result uncertain; inspect HEAD")}
	return "committed "+strings.TrimSpace(string(head)),nil
}

func callHardware(ctx context.Context,socket,root string,q operationRequest)(string,error){
	if !operationID.MatchString(q.ID){return "",errors.New("invalid hardware operation ID")}
	payload:=map[string]any{"id":q.ID,"method":"status"}
	if q.Kind=="hardware_execute"{
		if !operationID.MatchString(q.Device){return "",errors.New("invalid device")}
		switch q.Action{case "flash","reset","logs","test","probe":default:return "",errors.New("invalid hardware action")}
		payload["method"]="execute";payload["device"]=q.Device;payload["action"]=q.Action
		if q.Artifact!=""{
			if q.Action!="flash"{return "",errors.New("artifact requires flash")}
			f,err:=openArtifact(root,q.Artifact);if err!=nil{return "",errors.New("invalid artifact")};defer f.Close()
			data,err:=io.ReadAll(io.LimitReader(f,hardware.MaxArtifactBytes+1))
			if err!=nil||len(data)>hardware.MaxArtifactBytes||len(data)==0{return "",errors.New("invalid artifact size")}
			hash:=sha256.Sum256(data)
			payload["artifact"]=data;payload["artifact_sha256"]=hex.EncodeToString(hash[:])
		}
	}
	var dial net.Dialer
	c,err:=dial.DialContext(ctx,"unix",socket);if err!=nil{return "",errors.New("HIL connection unavailable")}
	defer c.Close()
	stop:=context.AfterFunc(ctx,func(){c.Close()});defer stop()
	_ = c.SetDeadline(time.Now().Add(45*time.Minute))
	uncertain:=fmt.Errorf("HIL result uncertain for %s; query same ID, do not retry with new ID",q.ID)
	if err:=json.NewEncoder(c).Encode(payload);err!=nil{return "",uncertain}
	var result struct{Record hardware.Record `json:"record"`; Error string `json:"error"`}
	if err:=json.NewDecoder(io.LimitReader(c,1<<20)).Decode(&result);err!=nil{return "",uncertain}
	if result.Record.Request.ID!=q.ID||result.Error!=""||result.Record.State!="succeeded"{return "",uncertain}
	if q.Kind=="hardware_execute"&&(result.Record.Request.Device!=q.Device||result.Record.Request.Action!=q.Action){return "",uncertain}
	if digest,ok:=payload["artifact_sha256"];ok&&result.Record.Request.ArtifactSHA256!=digest{return "",uncertain}
	return fmt.Sprintf("HIL %s succeeded; output: %s",q.ID,result.Record.Output),nil
}
