package control

import (
	"sync"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

type Notice struct{
	Kind string
	TaskID string
	Elapsed time.Duration
}

type Watch struct{
	mu sync.Mutex
	task string
	operation string
	last time.Time
	warned bool
	recovered *Notice
	lastLoop time.Time
	loopWarned bool
	loopRecovered bool
}

func(w *Watch) Start(t state.Task,now time.Time){
	w.mu.Lock()
	defer w.mu.Unlock()
	w.task,w.operation,w.last,w.warned=t.ID,t.OperationID,now,false
}

func(w *Watch) Activity(id string,now time.Time){
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.task=="" || w.task!=id{return}
	w.recover(now)
	w.last=now
}

func(w *Watch) Finish(t state.Task,now time.Time){
	w.mu.Lock()
	defer w.mu.Unlock()
	if t.OperationID!=w.operation{return}
	w.recover(now)
	w.task,w.operation="",""
	w.last=time.Time{}
	w.lastLoop=now
}

func(w *Watch) recover(now time.Time){
	if w.warned{
		w.recovered=&Notice{Kind:"activity_resumed",TaskID:w.task,Elapsed:now.Sub(w.last)}
		w.warned=false
	}
}

// Pulseはエージェント外のコントローラーループの生存を記録する。
func(w *Watch) Pulse(now time.Time){
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.loopWarned{w.loopRecovered=true;w.loopWarned=false}
	w.lastLoop=now
}

// Tickは無活動を一度だけ警告し、正常な長時間処理を強制終了しない。
func(w *Watch) Tick(now time.Time,limit time.Duration)[]Notice{
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Notice
	if w.loopRecovered{out=append(out,Notice{Kind:"controller_resumed"});w.loopRecovered=false}
	if w.task=="" && !w.lastLoop.IsZero() && !w.loopWarned && now.Sub(w.lastLoop)>=limit{w.loopWarned=true;out=append(out,Notice{Kind:"controller_no_activity",Elapsed:now.Sub(w.lastLoop)})}
	if w.recovered!=nil{out=append(out,*w.recovered);w.recovered=nil}
	if w.task!="" && !w.warned && now.Sub(w.last)>=limit{
		w.warned=true
		out=append(out,Notice{Kind:"no_activity",TaskID:w.task,Elapsed:now.Sub(w.last)})
	}
	return out
}
