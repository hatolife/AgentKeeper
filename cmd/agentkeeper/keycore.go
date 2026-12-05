package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/state"
)

// validateKeyCorePathsは作業領域外の管理者管理ファイルに限定する。
func validateKeyCorePaths(settings config.KeyCoreSettings, roots []string) error {
	for _, path := range []string{settings.Planner, settings.PlanFile} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		for _, root := range roots {
			if pathWithin(root, filepath.Clean(path)) || pathWithin(root, resolved) {
				return fmt.Errorf("KeyCore planner and plan must be outside workspaces")
			}
		}
	}
	return nil
}

func syncKeyCore(ctx context.Context, cfg config.Config, store *state.Store, repo string) (map[string]bool, error) {
	snapshot, err := store.Snapshot()
	if err != nil {
		return nil, err
	}
	base := cfg.BaseRef
	if base == "" {
		base = "HEAD"
	}
	git := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	git.Dir = repo
	git.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_REPLACE_OBJECTS=1"}
	revision, err := git.Output()
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, cfg.KeyCore.Planner, repo, strings.TrimSpace(string(revision)), cfg.KeyCore.PlanFile, "--state", "-")
	cmd.Env = git.Env
	cmd.Stdin = bytes.NewReader(data)
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var result struct {
		Ready   []taskSpec `json:"ready"`
		Tracked []struct {
			ID           string `json:"id"`
			TicketStatus string `json:"ticket_status"`
		} `json:"tracked"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return nil, err
	}
	eligible := make(map[string]bool)
	for _, task := range result.Tracked {
		if task.TicketStatus == "未着手" || task.TicketStatus == "作業中" {
			eligible[task.ID] = true
		}
	}
	for _, spec := range result.Ready {
		eligible[spec.ID] = true
	}
	if len(result.Ready) == 0 {
		return eligible, nil
	}
	err = store.Update(func(st *state.State) error {
		for _, spec := range result.Ready {
			if _, ok := st.Tasks[spec.ID]; ok {
				continue
			}
			if spec.Acceptance == "" || spec.Objective == "" {
				return fmt.Errorf("KeyCore task must have work scope and acceptance")
			}
			if err := st.Add(state.Task{
				ID: spec.ID, Title: spec.Title, Objective: spec.Objective,
				Instruction: spec.Objective, Acceptance: spec.Acceptance,
				Priority: spec.Priority, Dependencies: spec.Dependencies,
			}, time.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	return eligible, err
}
