package checks

import (
	"context"
	"github.com/hatolife/AgentKeeper/internal/state"
	"os"
	"path/filepath"
	"testing"
)

func TestEvidence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "check")
	c := Commands{Workspace: func(state.Task) (string, error) { return dir, nil }, VerifyCommand: path}
	for _, tc := range []struct {
		line  string
		code  string
		valid bool
	}{
		{`AK1 {"class":"test","id":"A","remaining":2,"retryable":true,"extra":"secret"}`, "1", true},
		{`AK1 {"class":"test","id":"bad id","remaining":2,"retryable":true}`, "1", false},
		{"AK1 {}", "0", false}, {"", "2", false},
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+tc.line+"'\nexit "+tc.code+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		ok, d, err := c.Verify(context.Background(), state.Task{})
		if ok || err != nil || (state.ParseFinding(d) != nil) != tc.valid || (!tc.valid && d != state.Unavailable) || len(d) > len(tc.line) && tc.valid {
			t.Fatal(d, err)
		}
	}
}
