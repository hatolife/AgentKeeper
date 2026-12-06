package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/hatolife/AgentKeeper/internal/state"
	"github.com/hatolife/AgentKeeper/internal/worktree"
)

func TestKeyCoreWorktreeStartsOnVerifiedDependency(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "base")
	base := git("rev-parse", "HEAD")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "dependency")
	verified := git("rev-parse", "HEAD")
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Update(func(snapshot *state.State) error {
		if err := snapshot.Add(state.Task{ID: "keycore-dependency", Title: "fixture", Objective: "fixture", Acceptance: "fixture"}, time.Now()); err != nil {
			return err
		}
		dep := snapshot.Tasks["keycore-dependency"]
		dep.Status, dep.VerifiedCommit = state.Completed, verified
		snapshot.Tasks[dep.ID] = dep
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	task := state.Task{ID: "keycore-next", Dependencies: []string{"keycore-dependency"}}
	manager, err := keyCoreWorktreeBase(ctx, store, task, worktree.Manager{Repository: root, Root: t.TempDir(), Base: base})
	if err != nil || manager.Base != verified {
		t.Fatalf("base = %s, want %s: %v", manager.Base, verified, err)
	}
	dir, err := manager.Ensure(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	head := git("-C", dir, "rev-parse", "HEAD")
	if head != verified {
		t.Fatalf("head = %s, want %s", head, verified)
	}
}
