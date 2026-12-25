package main

import (
	"context"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/hatolife/AgentKeeper/internal/checks"
	"github.com/hatolife/AgentKeeper/internal/githubtasks"
	"github.com/hatolife/AgentKeeper/internal/state"
)

type publicationChecks struct{
	checks.Commands
	store *state.Store
	verifyLocalCommit bool
}

// ReviewRevisionはSupervisorに提示する版をレビュー前に固定する。
func(c publicationChecks) ReviewRevision(ctx context.Context,t state.Task)(string,error){
	if t.SourceIssue==0 && !c.verifyLocalCommit{return "",nil}
	dir,err:=c.Workspace(t)
	if err!=nil{return "",err}
	return githubtasks.CleanRevision(ctx,dir,t.ID)
}

// Verifyはコミット検証の合格結果と変更不能なコミットIDを対応付ける。
func(c publicationChecks) Verify(ctx context.Context,t state.Task)(bool,string,error){
	if t.SourceIssue==0 && !c.verifyLocalCommit{return c.Commands.Verify(ctx,t)}
	dir,err:=c.Workspace(t)
	if err!=nil{return false,"workspace unavailable",nil}
	st,err:=c.store.Snapshot()
	if err!=nil{return false,"",err}
	for _,id:=range t.Dependencies{
		dep:=st.Tasks[id]
		if (dep.SourceIssue>0 || c.verifyLocalCommit) && (dep.Status!=state.Completed || !githubtasks.IncludesRevision(ctx,dir,dep.VerifiedCommit)){return false,"dependency commit is not included: "+id,nil}
	}
	before,err:=githubtasks.CleanRevision(ctx,dir,t.ID)
	if err!=nil{return false,"commit task changes before verification",nil}
	if t.ReviewCommit!="" && t.ReviewCommit!=before{return false,"reviewed commit changed",nil}
	ok,detail,err:=c.Commands.VerifyRevision(ctx,t,before)
	if err!=nil || !ok{return ok,detail,err}
	after,err:=githubtasks.CleanRevision(ctx,dir,t.ID)
	if err!=nil || before!=after{return false,"worktree changed during verification",nil}
	if t.WaitFor=="change"{return true,detail,nil}
	err=c.store.Update(func(st *state.State)error{
		current,ok:=st.Tasks[t.ID]
		if !ok || current.OperationID!=t.OperationID || current.Status!=state.Reviewing{return state.ErrStaleOperation}
		current.VerifiedCommit=after
		st.Tasks[t.ID]=current
		return nil
	})
	return err==nil,detail,err
}

// publishPendingは完了済みのタスクのみを公開し、障害時には他の開発作業を継続する。
func publishPending(ctx context.Context,store *state.Store,source *githubtasks.Source,eligible map[string]bool)error{
	st,err:=store.Snapshot()
	if err!=nil{return err}
	if st.Paused || source==nil || !source.Settings.Publish{return nil}
	ids:=make([]string,0,len(st.Tasks))
	for id,t:=range st.Tasks{if t.Status==state.Completed && t.PublishedPR==0 && eligible[id] && t.SourceIssue>0{ids=append(ids,id)}}
	sort.Strings(ids)
	for _,id:=range ids{
		if ctx.Err()!=nil{return nil}
		t:=st.Tasks[id]
		attempt,cancel:=context.WithTimeout(ctx,90*time.Second)
		n,err:=source.Publish(attempt,t,source.PushVerified)
		cancel()
		if err!=nil{log.Printf("GitHub publication deferred for issue %d: %v",t.SourceIssue,err);continue}
		if err:=store.Update(func(s *state.State)error{
			current,ok:=s.Tasks[id]
			if !ok || current.Status!=state.Completed || current.VerifiedCommit!=t.VerifiedCommit{return fmt.Errorf("publication state changed")}
			current.PublishedPR=n
			current.UpdatedAt=time.Now()
			s.Tasks[id]=current
			return nil
		});err!=nil{return err}
	}
	return nil
}
