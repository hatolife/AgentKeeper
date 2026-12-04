package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/hatolife/AgentKeeper/internal/agent"
	"github.com/hatolife/AgentKeeper/internal/codex"
	"github.com/hatolife/AgentKeeper/internal/config"
	"github.com/hatolife/AgentKeeper/internal/state"
)

func isCommand(p *config.AgentProfile) bool { return p != nil && p.Driver == "command" }

func pathWithin(parent,child string) bool {
	rel,err := filepath.Rel(parent,child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel,".."+string(filepath.Separator))
}

// makeAdapterは管理者の設定だけでエージェントの実行先を決める。
func makeAdapter(cfg config.Config,profile *config.AgentProfile,legacyHome,workspaceRoot string,store *state.Store,workspace func(state.Task)(string,error), extraRoots ...string)(agent.Adapter,string,error) {
	p := config.AgentProfile{Driver:"codex"}
	if profile != nil { p = *profile }
	if err := p.Validate(); err != nil { return agent.Adapter{},"",err }
	if p.Driver == "codex" {
		if p.Command == "" { p.Command = cfg.CodexCommand }
		if p.Home == "" { p.Home = legacyHome }
		p.Provider = "openai"
	}
	if p.Home == "" { return agent.Adapter{},"",fmt.Errorf("agent home is required") }
	home,err := filepath.Abs(p.Home)
	if err != nil { return agent.Adapter{},"",err }
	home,err = filepath.EvalSymlinks(home)
	if err != nil { return agent.Adapter{},"",err }
	info,err := os.Stat(home)
	if err != nil { return agent.Adapter{},"",err }
	if !info.IsDir() || pathWithin(workspaceRoot,home) || pathWithin(home,workspaceRoot) { return agent.Adapter{},"",fmt.Errorf("agent home must be a directory separate from workspace") }
	command,err := exec.LookPath(p.Command)
	if err != nil { return agent.Adapter{},"",err }
	command,err = filepath.Abs(command)
	if err != nil { return agent.Adapter{},"",err }
	command,err = filepath.EvalSymlinks(command)
	if err != nil { return agent.Adapter{},"",err }
	if pathWithin(workspaceRoot,command) { return agent.Adapter{},"",fmt.Errorf("agent executable must be outside workspace") }
	for _,root := range extraRoots {
		if pathWithin(root,home) || pathWithin(home,root) || pathWithin(root,command) { return agent.Adapter{},"",fmt.Errorf("agent home/executable overlaps worktree root") }
	}
	p.Home,p.Command = home,command
	b,err := json.Marshal(p)
	if err != nil { return agent.Adapter{},"",err }
	a := agent.Adapter{ProfileID:fmt.Sprintf("%x",sha256.Sum256(b)),AllowLegacySession:profile == nil,Store:store,Workspace:workspace}
	switch p.Driver {
	case "codex":
		a.Transport = codex.Client{Command:command,Home:home,Model:p.Model}
	case "command":
		a.Transport = agent.Command{Executable:command,Home:home,Provider:p.Provider,Model:p.Model}
	default:
		return agent.Adapter{},"",fmt.Errorf("unsupported agent driver")
	}
	return a,home,nil
}
