package control

import (
	"strings"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestDependencyDiagnostics(t *testing.T){
	s:=state.New()
	now:=time.Now()
	for _,task:=range []state.Task{
		{ID:"a",Title:"a",Acceptance:"proof",Dependencies:[]string{"b"}},
		{ID:"b",Title:"b",Acceptance:"proof",Dependencies:[]string{"a"}},
		{ID:"c",Title:"c",Acceptance:"proof",Dependencies:[]string{"missing"}},
		{ID:"d",Title:"d",Acceptance:"proof",Dependencies:[]string{"a"}},
		{ID:"e",Title:"e",Acceptance:"proof"},
		{ID:"f",Title:"f",Acceptance:"proof",Dependencies:[]string{"e"}},
	}{if err:=s.Add(task,now);err!=nil{t.Fatal(err)}}
	for id,want:=range map[string]string{"a":"dependency cycle","b":"dependency cycle","c":"missing dependency","d":"dependency cycle","e":"","f":"waiting for dependency"}{
		if got:=dependencyProblems(s)[id];got!=want{t.Fatalf("%s: %q",id,got)}
	}
	if summary:=Summary(s,"blocked");!strings.Contains(summary,"dependency_wait=5")||!strings.Contains(summary,"c: queued (missing dependency)"){t.Fatal(summary)}
	task,err:=s.Claim(now);if err!=nil||task.ID!="e"{t.Fatalf("independent task blocked: %+v %v",task,err)}
	if err:=s.Resolve(task.ID,task.OperationID,now,func(t *state.Task)error{t.Status=state.Completed;return nil});err!=nil{t.Fatal(err)}
	task,err=s.Claim(now);if err!=nil||task.ID!="f"{t.Fatalf("dependency did not release: %+v %v",task,err)}
}
