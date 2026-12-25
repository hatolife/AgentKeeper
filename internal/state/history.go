package state

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

// Eventはローカルの判断履歴であり、エージェントへの入力には含めない。
type Event struct {
	Task      string    `json:"task"`
	Operation string    `json:"operation"`
	Input     string    `json:"input"`
	From      Status    `json:"from"`
	To        Status    `json:"to"`
	Decision  string    `json:"decision,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Next      string    `json:"next,omitempty"`
	RetryAt   time.Time `json:"retry_at"`
	At        time.Time `json:"at"`
	Commit    string    `json:"commit,omitempty"`
	Uncertain string    `json:"uncertain,omitempty"`
}

// inputは要求と直接の依存版を順序付きで固定する。
func (s State) input(t Task) string {
	parts := []string{t.ID, t.Title, t.Objective, t.Acceptance, t.SourceRevision}
	for _, id := range t.Dependencies {
		d := s.Tasks[id]
		parts = append(parts, id, string(d.Status), d.SourceRevision, d.VerifiedCommit, d.InputVersion)
	}
	data, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// recordは状態遷移と同じトランザクションで直近の判断を保存する。
func (s *State) record(before, after Task, now time.Time) {
	event := Event{Task: before.ID, Operation: before.OperationID, Input: before.InputVersion, From: before.Status, To: after.Status, Decision: after.Decision, Next: after.WaitFor, RetryAt: after.RetryAt, At: now, Commit: after.VerifiedCommit, Uncertain: before.UncertainOperation}
	if after.UncertainOperation != "" {
		event.Uncertain = after.UncertainOperation
	}
	if before.Status == Reviewing || after.ReviewReason != before.ReviewReason {
		event.Reason = after.ReviewReason
		if len(event.Reason) > 512 {
			event.Reason = event.Reason[:512]
		}
	}
	s.History = append(s.History, event)
	if len(s.History) > 256 {
		s.History = s.History[len(s.History)-256:]
	}
}
