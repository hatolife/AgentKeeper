package control

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

type Controller struct {
	Store *state.Store
	mu sync.Mutex
	cancel context.CancelFunc
	generation uint64
}

// Beginは実行中の処理に対する停止経路を登録する。
func(c *Controller) Begin(parent context.Context)(context.Context,func()){
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx,cancel:=context.WithCancel(parent)
	c.generation++
	generation:=c.generation
	c.cancel=cancel
	return ctx,func(){
		cancel()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.generation==generation{c.cancel=nil}
	}
}

// Interruptは永続停止の保存後に現在の処理を中断する。
func(c *Controller) Interrupt(){
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel!=nil{c.cancel()}
}

// Applyは信頼済みの人間の指示を状態へ反映する。
func(c *Controller) Apply(command string,now time.Time)(string,error){
	var reply string
	var interrupt bool
	err:=c.Store.Update(func(st *state.State)error{
		var err error
		reply,interrupt,err=ApplyState(st,command,now)
		return err
	})
	if err==nil && interrupt{c.Interrupt()}
	return reply,err
}

// ApplyStateは通信カーソルと指示を同じ永続トランザクションで更新できるようにする。
func ApplyState(st *state.State,command string,now time.Time)(string,bool,error){
	if len(command)>4096{return "",false,fmt.Errorf("instruction too long")}
	fields:=strings.Fields(command)
	if len(fields)==0{return "",false,fmt.Errorf("command required")}
	switch fields[0]{
	case "status","tasks","blocked":
		if len(fields)!=1{return "",false,fmt.Errorf("unexpected argument")}
		return Summary(*st,fields[0]),false,nil
	case "detail":
		if len(fields)!=2{return "",false,fmt.Errorf("task ID required")}
		t,ok:=st.Tasks[fields[1]]
		if !ok{return "",false,fmt.Errorf("unknown task")}
		return TaskDetail(t,st.Paused,dependencyProblems(*st)[t.ID]),false,nil
	case "pause","stop","resume":
		if len(fields)!=1{return "",false,fmt.Errorf("unexpected argument")}
		st.Paused=fields[0]!="resume"
		switch fields[0]{
		case "stop":return "Stopped. Running operation will be cancelled; explicit resume required.",true,nil
		case "pause":return "Paused after current operation.",false,nil
		default:return "Resumed.",false,nil
		}
	case "retry","instruct":
		if len(fields)<2{return "",false,fmt.Errorf("task ID required")}
		id:=fields[1]
		note:=strings.Join(fields[2:]," ")
		t,ok:=st.Tasks[id]
		if !ok{return "",false,fmt.Errorf("unknown task")}
		if fields[0]=="retry" || t.Status==state.WaitHuman || t.Status==state.Blocked{
			if err:=st.Requeue(id,note,true,now);err!=nil{return "",false,err}
			return "Task queued for review; any explicit pause remains in effect.",false,nil
		}
		if note=="" || t.Status==state.Running || t.Status==state.Reviewing || t.Status==state.Completed{return "",false,fmt.Errorf("task is active/completed or instruction missing")}
		t.Instruction=note
		t.UpdatedAt=now
		st.Tasks[id]=t
		return "Instruction recorded.",false,nil
	default:return "",false,fmt.Errorf("unknown command")
	}
}

// TaskDetailはモデルの生出力や秘密を含めず、状態と次の操作候補を返す。
func TaskDetail(t state.Task,paused bool,dependency string)string{
	text:=fmt.Sprintf("Task status: %s, paused=%t, failures=%d, no_progress=%d, replans=%d, uncertain_operation=%t",t.Status,paused,t.Failures,t.NoProgress,t.Replans,t.UncertainOperation!="")
	if !t.RetryAt.IsZero(){text+="\nRetry not before: "+t.RetryAt.Format(time.RFC3339)}
	if dependency!=""{text+="\nDependency: "+dependency}
	switch t.Status{
	case state.WaitHuman:
		text+="\nHuman input required. Inspect the local task report; after resolving the issue use retry ID [instruction]."
	case state.Blocked:
		text+="\nTask blocked. Inspect the local task report before retrying."
	case state.Reconcile:
		text+="\nReconcile side effects before retrying."
	}
	if paused{text+="\nExplicit resume required to execute work."}
	return text
}

// Summaryは秘密・モデルの生出力を含まない状態概要を生成する。
func Summary(st state.State,mode string)string{
	counts:=map[state.Status]int{}
	dependencies:=dependencyProblems(st)
	ids:=make([]string,0,len(st.Tasks))
	for id,t:=range st.Tasks{
		counts[t.Status]++
		if mode=="tasks" || (mode=="blocked" && (t.Status==state.Blocked || t.Status==state.WaitHuman || t.Status==state.Reconcile || dependencies[id]!="")) || (mode=="status" && (t.Status==state.Running || t.Status==state.Reviewing)){ids=append(ids,id)}
	}
	sort.Strings(ids)
	text:=fmt.Sprintf("AgentKeeper: paused=%t, total=%d, completed=%d, queued=%d, running=%d, review=%d, retry=%d, blocked=%d, human=%d, reconcile=%d",st.Paused,len(st.Tasks),counts[state.Completed],counts[state.Queued],counts[state.Running],counts[state.Review]+counts[state.Reviewing],counts[state.Retrying],counts[state.Blocked],counts[state.WaitHuman],counts[state.Reconcile])
	if len(dependencies)>0{text+=fmt.Sprintf(", dependency_wait=%d",len(dependencies))}
	for i,id:=range ids{
		if i>=15 || len(text)>1400{ text+="\n…";break }
		label:=strings.Map(func(r rune)rune{if r<32 || r==127{return ' '};return r},id)
		if len([]rune(label))>80{label=string([]rune(label)[:80])+"…"}
		text+=fmt.Sprintf("\n%s: %s",label,st.Tasks[id].Status)
		if reason:=dependencies[id];reason!=""{text+=" ("+reason+")"}
	}
	return text
}


// dependencyProblemsは未完了の依存関係を診断する。循環があっても独立タスクの実行は妨げない。
func dependencyProblems(st state.State) map[string]string {
	result:=make(map[string]string)
	visiting:=make(map[string]bool)
	cache:=make(map[string]string)
	var visit func(string)string
	visit=func(id string)string{
		if visiting[id]{return "dependency cycle"}
		if value,ok:=cache[id];ok{return value}
		task,ok:=st.Tasks[id]
		if !ok{return "missing dependency"}
		if task.Status==state.Completed{return ""}
		visiting[id]=true
		defer delete(visiting,id)
		reason:=""
		for _,dep:=range task.Dependencies{
			if st.Tasks[dep].Status==state.Completed{continue}
			if reason==""{reason="waiting for dependency"}
			switch visit(dep){
			case "dependency cycle":reason="dependency cycle"
			case "missing dependency":if reason!="dependency cycle"{reason="missing dependency"}
			}
		}
		cache[id]=reason
		return reason
	}
	for id,task:=range st.Tasks{
		if task.Status!=state.Completed{if reason:=visit(id);reason!=""{result[id]=reason}}
	}
	return result
}
