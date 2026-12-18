package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
)

var wbsCandidateLink = regexp.MustCompile(`^- \[(WBS-[0-9]+)\]\(\.\./(v[0-9]+\.[0-9]+\.[0-9]+/issue/WBS-[0-9]+\.md)\)`)

type wbsCandidate struct {
	ID         string `json:"id"`
	Ticket     string `json:"ticket"`
	Revision   string `json:"revision"`
	Assignment string `json:"assignment"`
}

// inspectWBSは確定したGitコミットの候補一覧と個票を読み取る。
func inspectWBS(ctx context.Context, workspace string, output io.Writer) error {
	if workspace == "" {
		return errors.New("wbs-candidates requires -workspace")
	}
	readGit := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "-C", workspace}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		data, err := cmd.Output()
		return string(data), err
	}
	head, err := readGit("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return fmt.Errorf("read WBS HEAD: %w", err)
	}
	revision := strings.TrimSpace(head)
	read := func(path string) (string, error) {
		return readGit("show", revision+":"+path)
	}
	candidates, err := wbsCandidates(revision, read)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(candidates)
}

func wbsCandidates(revision string, read func(string) (string, error)) ([]wbsCandidate, error) {
	plan, err := read("plan/README.md")
	if err != nil {
		return nil, fmt.Errorf("read WBS plan: %w", err)
	}
	foundSection := false
	seen := make(map[string]bool)
	candidates := make([]wbsCandidate, 0)
	lines := bufio.NewScanner(strings.NewReader(plan))
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if !foundSection {
			foundSection = line == "## 並行可能な作業"
			continue
		}
		if strings.HasPrefix(line, "## ") {
			break
		}
		link := wbsCandidateLink.FindStringSubmatch(line)
		if link == nil {
			if strings.HasPrefix(line, "- [WBS-") {
				return nil, errors.New("invalid WBS candidate link")
			}
			continue
		}
		id, path := link[1], link[2]
		if seen[path] || !strings.HasSuffix(path, "/"+id+".md") {
			return nil, fmt.Errorf("duplicate or inconsistent WBS link: %s", path)
		}
		seen[path] = true
		ticket, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("read WBS ticket %s: %w", path, err)
		}
		candidates = append(candidates, wbsCandidate{id, path, revision, wbsAssignment(ticket)})
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if !foundSection {
		return nil, errors.New("WBS candidate section missing")
	}
	return candidates, nil
}

func wbsAssignment(ticket string) string {
	var hasUnassignedStatus bool
	for _, line := range strings.Split(ticket, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- 担当：") || strings.HasPrefix(line, "- 担当:") {
			return "確認待ち"
		}
		if strings.HasPrefix(line, "- 状態：") &&
			strings.Contains(line, "未着手") && strings.Contains(line, "割り当てなし") &&
			!strings.Contains(line, "作業中") && !strings.Contains(line, "対応待ち") {
			hasUnassignedStatus = true
		}
	}
	if hasUnassignedStatus {
		return "未着手・割り当てなし"
	}
	return "確認待ち"
}
