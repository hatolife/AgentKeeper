package githubtasks

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestSync(t *testing.T){
	body:="first"
	open:=true
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if r.Header.Get("Authorization")!="Bearer test" || r.URL.Path!="/repos/example/repo/issues" || r.URL.Query().Get("labels")!="ready"{t.Error("unexpected request");w.WriteHeader(403);return}
		if !open{fmt.Fprint(w,"[]");return}
		fmt.Fprintf(w,`[{"number":1,"title":"Task","state":"open","body":"%s\n## Acceptance\nTests pass","user":{"login":"owner"},"labels":[{"name":"ready"},{"name":"agentkeeper-priority-10"}]},{"number":2,"title":"Untrusted","state":"open","body":"## Acceptance\npass","user":{"login":"stranger"},"labels":[{"name":"ready"}]},{"number":3,"title":"PR","state":"open","body":"## Acceptance\npass","user":{"login":"owner"},"labels":[{"name":"ready"}],"pull_request":{}}]`,body)
	}))
	defer server.Close()
	s,err:=New(Settings{Repository:"example/repo",Label:"ready",TrustedAuthors:[]string{"owner"}},"test")
	if err!=nil{t.Fatal(err)}
	s.base,s.client=server.URL,server.Client()
	store,err:=state.Open(t.TempDir())
	if err!=nil{t.Fatal(err)}
	defer store.Close()
	id:="github:example/repo#1"
	eligible,err:=s.Sync(context.Background(),store,time.Now())
	if err!=nil || len(eligible)!=1 || !eligible[id]{t.Fatalf("first sync: %v %v",eligible,err)}
	eligible,err=s.Sync(context.Background(),store,time.Now())
	if err!=nil || !eligible[id]{t.Fatalf("repeat sync: %v %v",eligible,err)}
	body="changed"
	eligible,err=s.Sync(context.Background(),store,time.Now())
	if err!=nil || eligible[id]{t.Fatalf("changed issue allowed: %v %v",eligible,err)}
	st,err:=store.Snapshot()
	if err!=nil || len(st.Tasks)!=1 || st.Tasks[id].Priority!=10{t.Fatalf("state: %+v %v",st,err)}
	open=false
	eligible,err=s.Sync(context.Background(),store,time.Now())
	if err!=nil || len(eligible)!=0{t.Fatalf("closed issue allowed: %v %v",eligible,err)}
}
