package hardware

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Command struct {
	Executable string `json:"executable"`
	Args []string `json:"args"`
	TimeoutSeconds int `json:"timeout_seconds"`
	MaxArtifactBytes int `json:"max_artifact_bytes,omitempty"`
}
type Config struct {
	Devices map[string]map[string]Command `json:"devices"`
}
type Request struct {
	ID string `json:"id"`
	Device string `json:"device"`
	Action string `json:"action"`
	ArtifactSHA256 string `json:"artifact_sha256,omitempty"`
}
type Record struct {
	Request Request `json:"request"`
	State string `json:"state"`
	Output string `json:"output,omitempty"`
	Updated time.Time `json:"updated"`
}
type Executor func(context.Context,Command)(string,error)
type Service struct {
	mu sync.Mutex
	config Config
	dir string
	lock *os.File
	records map[string]Record
	run Executor
}
const MaxArtifactBytes = 8 << 20
const ArtifactArgument = "{artifact}"

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var ErrBusy = errors.New("hardware operation in progress")
var ErrUncertain = errors.New("unresolved hardware operation; administrative reconciliation required")

// Openは管理者設定と永続記録を検証し、二重起動を拒否する。
func Open(dir string,cfg Config,run Executor)(*Service,error) {
	if !filepath.IsAbs(dir) || len(cfg.Devices)==0 { return nil,errors.New("invalid hardware configuration") }
	for device,actions := range cfg.Devices {
		if !namePattern.MatchString(device) || len(actions)==0 { return nil,errors.New("invalid device") }
		for action,cmd := range actions {
			switch action { case "flash","reset","logs","test","probe": default: return nil,errors.New("invalid action") }
			if !filepath.IsAbs(cmd.Executable) || cmd.TimeoutSeconds<1 || cmd.TimeoutSeconds>3600 { return nil,errors.New("invalid command") }
			count:=0
			for _,arg:=range cmd.Args{if arg==ArtifactArgument{count++}}
			if cmd.MaxArtifactBytes<0 || cmd.MaxArtifactBytes>MaxArtifactBytes || (cmd.MaxArtifactBytes>0&&(action!="flash"||count!=1)) || (cmd.MaxArtifactBytes==0&&count!=0){return nil,errors.New("invalid artifact configuration")}
		}
	}
	if err:=os.MkdirAll(dir,0700);err!=nil{return nil,err}
	info,err:=os.Lstat(dir)
	if err!=nil || !info.IsDir() || info.Mode().Perm()&0077!=0 {return nil,errors.New("hardware state directory must be private")}
	lock,err:=os.OpenFile(filepath.Join(dir,"service.lock"),os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW,0600)
	if err!=nil{return nil,err}
	if err:=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{lock.Close();return nil,ErrBusy}
	s:=&Service{config:cfg,dir:dir,lock:lock,records:map[string]Record{},run:run}
	if s.run==nil{s.run=ExecuteCommand}
	entries,err:=os.ReadDir(dir)
	if err!=nil{s.Close();return nil,err}
	for _,entry:=range entries {
		// 前回の異常終了で残った私有一時成果物だけを回収する。
		if strings.HasPrefix(entry.Name(),".artifact-")&&entry.Type().IsRegular(){if err:=os.Remove(filepath.Join(dir,entry.Name()));err!=nil{s.Close();return nil,err};continue}
		if !strings.HasSuffix(entry.Name(),".json"){continue}
		if !entry.Type().IsRegular(){s.Close();return nil,errors.New("invalid journal entry")}
		data,err:=os.ReadFile(filepath.Join(dir,entry.Name()))
		var rec Record
		if err!=nil || json.Unmarshal(data,&rec)!=nil || !namePattern.MatchString(rec.Request.ID) || rec.Request.ID+".json"!=entry.Name(){s.Close();return nil,errors.New("invalid operation journal")}
		switch rec.State {case "running","unknown","succeeded","reconciled":default:s.Close();return nil,errors.New("invalid operation state")}
		if rec.State=="running"{rec.State="unknown"}
		s.records[rec.Request.ID]=rec
	}
	return s,nil
}

func (s *Service) Close() error {return s.lock.Close()}

// ExecuteはIDを先に永続化し、不明な結果を自動再実行しない。
func (s *Service) Execute(ctx context.Context,r Request)(Record,error) {
	return s.ExecuteWithArtifact(ctx,r,nil)
}

// ExecuteWithArtifactは許可された書き込み操作に限り、ハッシュで固定したバイト列を渡す。
func (s *Service) ExecuteWithArtifact(ctx context.Context,r Request,data []byte)(Record,error) {
	if !namePattern.MatchString(r.ID){return Record{},errors.New("invalid operation ID")}
	cmd,ok:=s.config.Devices[r.Device][r.Action]
	if !ok{return Record{},errors.New("device or action not allowed")}
	if cmd.MaxArtifactBytes>0{
		if len(data)==0||len(data)>cmd.MaxArtifactBytes||r.ArtifactSHA256!=fmt.Sprintf("%x",sha256.Sum256(data)){return Record{},errors.New("artifact size or digest mismatch")}
	}else if len(data)!=0||r.ArtifactSHA256!=""{return Record{},errors.New("artifact not allowed")}
	if !s.mu.TryLock(){return Record{},ErrBusy}
	defer s.mu.Unlock()
	if old,ok:=s.records[r.ID];ok{
		if old.Request!=r{return Record{},errors.New("operation ID conflict")}
		if old.State=="running"||old.State=="unknown"{return old,ErrUncertain}
		if old.State=="reconciled"{return old,errors.New("operation reconciled, not verified successful")}
		return old,nil
	}
	for _,old:=range s.records{if old.Request.Device==r.Device&&(old.State=="running"||old.State=="unknown"){return Record{},ErrUncertain}}
	if cmd.MaxArtifactBytes>0{
		path,err:=s.stageArtifact(data)
		if err!=nil{return Record{},err}
		defer os.Remove(path)
		cmd.Args=append([]string(nil),cmd.Args...)
		for i,arg:=range cmd.Args{if arg==ArtifactArgument{cmd.Args[i]=path}}
	}
	rec:=Record{Request:r,State:"running",Updated:time.Now().UTC()}
	if err:=s.save(rec);err!=nil{return Record{},err}
	ctx,cancel:=context.WithTimeout(ctx,time.Duration(cmd.TimeoutSeconds)*time.Second)
	defer cancel()
	out,err:=s.run(ctx,cmd)
	rec.Output=out
	rec.Updated=time.Now().UTC()
	rec.State="succeeded"
	if err!=nil||ctx.Err()!=nil{rec.State="unknown"}
	if saveErr:=s.save(rec);saveErr!=nil{rec.State="unknown";s.records[r.ID]=rec;return rec,saveErr}
	if rec.State=="unknown"{return rec,ErrUncertain}
	return rec,nil
}

// stageArtifactは要求元が指定したファイル名を使わず、私有ファイルへ保存する。
func (s *Service) stageArtifact(data []byte)(string,error){
	f,err:=os.CreateTemp(s.dir,".artifact-")
	if err!=nil{return "",err}
	path:=f.Name()
	if _,err:=f.Write(data);err!=nil{f.Close();os.Remove(path);return "",err}
	if err:=f.Close();err!=nil{os.Remove(path);return "",err}
	return path,nil
}

func (s *Service) Status(id string)(Record,error){
	if !s.mu.TryLock(){return Record{},ErrBusy}
	defer s.mu.Unlock()
	rec,ok:=s.records[id]
	if !ok{return Record{},errors.New("operation not found")}
	return rec,nil
}

// Reconcileは管理者が実機状態を確認した後にのみ実行する。
func (s *Service) Reconcile(id string)(Record,error){
	s.mu.Lock();defer s.mu.Unlock()
	rec,ok:=s.records[id]
	if !ok||rec.State!="unknown"{return Record{},errors.New("unknown operation required")}
	rec.State="reconciled";rec.Updated=time.Now().UTC()
	return rec,s.save(rec)
}

func (s *Service) save(rec Record) error {
	f,err:=os.CreateTemp(s.dir,".operation-")
	if err!=nil{return err}
	defer os.Remove(f.Name());defer f.Close()
	if err:=json.NewEncoder(f).Encode(rec);err!=nil{return err}
	if err:=f.Sync();err!=nil{return err}
	if err:=f.Close();err!=nil{return err}
	if err:=os.Rename(f.Name(),filepath.Join(s.dir,rec.Request.ID+".json"));err!=nil{return err}
	s.records[rec.Request.ID]=rec
	dir,err:=os.Open(s.dir)
	if err!=nil{return err}
	defer dir.Close()
	return dir.Sync()
}

type boundedOutput struct{mu sync.Mutex; data []byte}
func (b *boundedOutput) Write(p []byte)(int,error){
	b.mu.Lock();defer b.mu.Unlock()
	if n:=65536-len(b.data);n>0{b.data=append(b.data,p[:min(n,len(p))]...)}
	return len(p),nil
}

// ExecuteCommandは固定された実行ファイルと引数だけを利用する。
func ExecuteCommand(ctx context.Context,c Command)(string,error){
	cmd:=exec.CommandContext(ctx,c.Executable,c.Args...)
	cmd.Dir="/"
	cmd.Env=[]string{"PATH=/usr/bin:/bin","LANG=C"}
	cmd.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
	cmd.Cancel=func()error{err:=syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL);if errors.Is(err,syscall.ESRCH){return os.ErrProcessDone};return err}
	cmd.WaitDelay=5*time.Second
	var out boundedOutput
	cmd.Stdout=io.Writer(&out);cmd.Stderr=io.Writer(&out)
	if err:=cmd.Run();err!=nil{return string(out.data),fmt.Errorf("hardware command failed: %w",err)}
	return string(out.data),nil
}
