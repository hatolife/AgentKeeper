package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

type Config struct {
	StateDir string `json:"state_dir"`
	PollSeconds int `json:"poll_seconds"`
	StallSeconds int `json:"stall_seconds"`
	MaxAttempts int `json:"max_attempts"`
	CodexCommand string `json:"codex_command"`
}

// Defaultは軽量な常駐動作の初期値を返す。
func Default() Config {
	return Config{StateDir: "state", PollSeconds: 10, StallSeconds: 300, MaxAttempts: 3, CodexCommand: "codex"}
}

// Loadは設定を読み込み、未知の項目と不正な値を拒否する。
func Load(path string) (Config, error) {
	cfg := Default()
	f, err := os.Open(path)
	if err != nil { return Config{}, err }
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil { return Config{}, err }
	if len(data) > 1<<20 || bytes.Equal(bytes.TrimSpace(data), []byte("null")) { return Config{}, fmt.Errorf("invalid configuration size or object") }
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil { return Config{}, err }
	var extra any
	if err := d.Decode(&extra); err != io.EOF { return Config{}, fmt.Errorf("unexpected trailing configuration data") }
	if err := cfg.Validate(); err != nil { return Config{}, err }
	return cfg, nil
}

// Validateは設定値の範囲を検証する。
func (c Config) Validate() error {
	if strings.TrimSpace(c.StateDir) == "" || strings.TrimSpace(c.CodexCommand) == "" { return fmt.Errorf("state_dir and codex_command are required") }
	if c.PollSeconds < 1 || c.PollSeconds > 3600 { return fmt.Errorf("poll_seconds must be 1..3600") }
	if c.StallSeconds < c.PollSeconds || c.StallSeconds > 86400 { return fmt.Errorf("stall_seconds must be poll_seconds..86400") }
	if c.MaxAttempts < 1 || c.MaxAttempts > 100 { return fmt.Errorf("max_attempts must be 1..100") }
	return nil
}
