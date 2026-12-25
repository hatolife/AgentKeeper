package main

import (
	"github.com/hatolife/AgentKeeper/internal/state"
	"testing"
	"time"
)

func TestCompareVerdicts(t *testing.T) {
	yes, no := true, false
	cost := 1.25
	refs := map[string]reference{"a": {&yes, &cost}, "b": {&no, &cost}}
	st := state.New()
	st.Tasks["a"] = state.Task{Status: state.Blocked, VerificationFailures: 3, Attempts: 6, Elapsed: 2 * time.Second}
	st.Tasks["b"] = state.Task{Status: state.Completed, Attempts: 2, Elapsed: time.Second}
	m, err := measure(st, refs)
	if err != nil || m.FalseAccepts != 1 || m.FalseRejects != 1 || *m.CostPerResult != 2.5 || *m.AttemptsPerResult != 8 || *m.SecondsPerResult != 3 {
		t.Fatal(m, err)
	}
	st.Tasks["a"], st.Tasks["b"] = st.Tasks["b"], st.Tasks["a"]
	refs["a"] = reference{Expected: &yes}
	m, err = measure(st, refs)
	if err != nil || m.FalseAccepts+m.FalseRejects != 0 || m.CostPerResult != nil {
		t.Fatal(m, err)
	}
	st.Tasks["a"] = state.Task{Status: state.WaitHuman}
	m, err = measure(st, refs)
	if err != nil || m.Pending != 1 || m.FalseRejects != 0 || m.AttemptsPerResult != nil {
		t.Fatal(m, err)
	}
}
