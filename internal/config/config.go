package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hatolife/AgentKeeper/internal/githubtasks"
	"github.com/hatolife/AgentKeeper/internal/discord"
)

type Config struct {
	StateDir string `json:"state_dir"`
	PollSeconds int `json:"poll_seconds"`
	StallSeconds int `json:"stall_seconds"`
	MaxAttempts int `json:"max_attempts"`
	CodexCommand string `json:"codex_command"`
	WorkerAgent *AgentProfile `json:"worker_agent,omitempty"`
	SupervisorAgent *AgentProfile `json:"supervisor_agent,omitempty"`
	WorktreeRoot string `json:"worktree_root,omitempty"`
	BaseRef string `json:"base_ref,omitempty"`
	GitHub *githubtasks.Settings `json:"github,omitempty"`
	KeyCore *KeyCoreSettings `json:"keycore,omitempty"`
	Discord *discord.Settings `json:"discord,omitempty"`
	HeartbeatURLFile string `json:"heartbeat_url_file,omitempty"`
}

type KeyCoreSettings struct {
	Planner string `json:"planner"`
	PlanFile string `json:"plan_file"`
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
	if c.WorktreeRoot != "" && !filepath.IsAbs(c.WorktreeRoot) { return fmt.Errorf("worktree_root must be absolute") }
	if c.GitHub != nil {
		if err := c.GitHub.Validate(); err != nil { return err }
		if c.WorktreeRoot == "" || !filepath.IsAbs(c.GitHub.TokenFile) { return fmt.Errorf("GitHub requires worktree_root and absolute token_file") }
	}
	if c.KeyCore != nil && (c.GitHub != nil || c.WorktreeRoot == "" || !filepath.IsAbs(c.KeyCore.Planner) || !filepath.IsAbs(c.KeyCore.PlanFile)) {
		return fmt.Errorf("KeyCore requires worktree_root, absolute planner and plan_file, and no GitHub issue source")
	}
	if c.Discord != nil { if err:=c.Discord.Validate();err!=nil{return err} }
	if c.HeartbeatURLFile!="" && !filepath.IsAbs(c.HeartbeatURLFile){return fmt.Errorf("heartbeat_url_file must be absolute")}
	for _, p := range []*AgentProfile{c.WorkerAgent,c.SupervisorAgent} { if p != nil { if err := p.Validate(); err != nil { return err } } }
	return nil
}

type AgentProfile struct {
	Driver string `json:"driver"`
	Command string `json:"command,omitempty"`
	Home string `json:"home,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model string `json:"model,omitempty"`
	IsolationConfigured bool `json:"isolation_configured,omitempty"`
}

// Validateは管理者が明示した実行設定だけを受理する。
func (p AgentProfile) Validate() error {
	switch p.Driver {
	case "codex":
		if p.Provider != "" && p.Provider != "openai" { return fmt.Errorf("codex driver requires openai provider") }
		if p.Home != "" && !filepath.IsAbs(p.Home) { return fmt.Errorf("agent home must be absolute") }
	case "command":
		if !p.IsolationConfigured { return fmt.Errorf("command agent requires administrator-configured OS isolation") }
		if !filepath.IsAbs(p.Command) || !filepath.IsAbs(p.Home) || strings.TrimSpace(p.Provider) == "" || strings.TrimSpace(p.Model) == "" { return fmt.Errorf("command agent requires absolute command/home and explicit provider/model") }
	default:
		return fmt.Errorf("unknown agent driver: %s",p.Driver)
	}
	return nil
}
