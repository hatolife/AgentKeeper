package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	for _, tc := range []struct{ input string; valid bool }{
		{"{}", true},
		{"{\"poll_seconds\":0}", false},
		{"{\"unknown\":1}", false},
		{"{} {}", false},
		{"{\"state_dir\":\"\"}", false},
		{"{\"max_attempts\":4}", true},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil { t.Fatal(err) }
		_, err := Load(path)
		if (err == nil) != tc.valid { t.Fatalf("%s: %v", tc.input, err) }
	}
}
