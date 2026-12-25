package state

import "time"

// invalidateは依存版の更新を下流へ伝播し、関係のない承認を維持する。
func (s *State) invalidate(now time.Time) {
	for {
		changed := false
		for id, t := range s.Tasks {
			if t.Status != Completed || t.InputVersion == "" || t.InputVersion == s.input(t) {
				continue
			}
			s.revoke(id, now)
			changed = true
		}
		if !changed {
			return
		}
	}
}

// revokeは公開済みの履歴を保持し、再公開には人の確認を要求する。
func (s *State) revoke(id string, now time.Time) {
	t := s.Tasks[id]
	t.Status = Review
	if t.PublishedPR != 0 {
		t.Status = WaitHuman
	}
	t.VerifiedCommit = ""
	t.InputVersion = ""
	t.SupervisorSession = ""
	t.Decision = "invalidated"
	t.ReviewReason = "入力版が更新されたため再検証が必要です。"
	t.UpdatedAt = now
	s.record(s.Tasks[id], t, now)
	s.Tasks[id] = t
}

// SourceChangedは変更されたIssueを自動承認せず旧版の承認だけ失効させる。
func (s *State) SourceChanged(id string, now time.Time) bool {
	if s.Tasks[id].Status != Completed {
		return false
	}
	s.revoke(id, now)
	s.invalidate(now)
	return true
}
