package agent

import "context"

type Role string
const (
	Worker Role = "worker"
	Supervisor Role = "supervisor"
)

type Request struct {
	Role Role
	Workspace string
	SessionID string
	Prompt string
	Schema []byte
	OnSession func(string) error
	OnActivity func(string)
}

type Result struct {
	SessionID string
	Message string
}

type Transport interface { Run(context.Context, Request) (Result, error) }

