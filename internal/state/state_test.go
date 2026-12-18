package state

import (
	"errors"
	"testing"
	"time"
)

func TestRecoveryAndPause(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	s, err := Open(dir)
	if err != nil { t.Fatal(err) }
	if other, err := Open(dir); err == nil { other.Close(); t.Fatal("second controller acquired lock") }
	if err := s.Update(func(st *State) error {
		if err := st.Add(Task{ID:"a", Title:"A", Acceptance:"test passes"}, now); err != nil { return err }
		return st.Add(Task{ID:"b", Title:"B", Acceptance:"test passes", Priority:10, Dependencies:[]string{"a"}}, now)
	}); err != nil { t.Fatal(err) }
	var claim Task
	if err := s.Update(func(st *State) error { var err error; claim, err = st.Claim(now); return err }); err != nil { t.Fatal(err) }
	if claim.ID != "a" || claim.OperationID == "" { t.Fatalf("unexpected claim: %+v", claim) }
	if err := s.Update(func(st *State) error { st.Paused = true; return nil }); err != nil { t.Fatal(err) }
	if err := s.Close(); err != nil { t.Fatal(err) }
	s, err = Open(dir)
	if err != nil { t.Fatal(err) }
	defer s.Close()
	if err := s.Update(func(st *State) error { st.Recover(now); return nil }); err != nil { t.Fatal(err) }
	st, err := s.Snapshot()
	if err != nil { t.Fatal(err) }
	if !st.Paused || st.Tasks["a"].Status != Reconcile || st.Tasks["a"].UncertainOperation != claim.OperationID { t.Fatalf("lost recovery state: %+v", st) }
	if _, err := st.Claim(now); !errors.Is(err, ErrPaused) { t.Fatalf("pause ignored: %v", err) }
	if err := s.Update(func(st *State) error {
		st.Paused = false
		review, err := st.Claim(now)
		if err != nil { return err }
		if review.Status != Reviewing { t.Fatalf("not reconciled: %+v", review) }
		if err := st.Resolve("a", claim.OperationID, now, func(task *Task) error { return nil }); !errors.Is(err, ErrStaleOperation) { t.Fatalf("stale result accepted: %v", err) }
		return st.Resolve("a", review.OperationID, now, func(task *Task) error { task.UncertainOperation = ""; task.Status = Completed; return nil })
	}); err != nil { t.Fatal(err) }
	st, err = s.Snapshot()
	if err != nil { t.Fatal(err) }
	next, err := st.Claim(now)
	if err != nil || next.ID != "b" { t.Fatalf("dependency not released: %+v %v", next, err) }
}

func TestFailedUpdate(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	defer s.Close()
	if err := s.Update(func(st *State) error { st.Paused = true; return errors.New("abort") }); err == nil { t.Fatal("expected failure") }
	st, err := s.Snapshot()
	if err != nil || st.Paused { t.Fatalf("partial update persisted: %+v %v", st, err) }
}

func TestReadSnapshotWhileControllerOwnsLock(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Update(func(st *State) error {
		st.Paused = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("second writer acquired the controller lock")
	}
	got, err := ReadSnapshot(dir)
	if err != nil || !got.Paused {
		t.Fatalf("read live snapshot: paused %v, error %v", got.Paused, err)
	}
}
