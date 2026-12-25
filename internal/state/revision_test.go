package state

import (
	"testing"
	"time"
)

func TestRevisionScope(t *testing.T) {
	s := New()
	now := time.Now()
	for _, id := range []string{"a", "b", "c", "other"} {
		v := Task{ID: id, Title: id, Acceptance: "pass", Status: Completed, VerifiedCommit: id}
		if id == "b" {
			v.Dependencies = []string{"a"}
		}
		if id == "c" {
			v.Dependencies = []string{"b"}
		}
		v.InputVersion = s.input(v)
		s.Tasks[id] = v
	}
	a := s.Tasks["a"]
	a.VerifiedCommit = "new"
	s.Tasks["a"] = a
	s.invalidate(now)
	if s.Tasks["a"].Status != Completed || s.Tasks["other"].Status != Completed || s.Tasks["b"].Status != Review || s.Tasks["c"].Status != Review || len(s.History) != 2 {
		t.Fatal(s)
	}
	v, err := s.Claim(now)
	if err != nil || v.ID != "b" {
		t.Fatal(v, err)
	}
	a.VerifiedCommit = "newer"
	s.Tasks["a"] = a
	if err = s.Resolve("b", v.OperationID, now, func(t *Task) error { t.Status = Completed; return nil }); err != nil || s.Tasks["b"].Status != Review {
		t.Fatal(err, s)
	}
}
