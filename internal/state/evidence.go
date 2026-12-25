package state

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Findingは検証器が返す未解決点を自由記述なしで保持する。
type Finding struct {
	Class     string `json:"class"`
	ID        string `json:"id"`
	Remaining *int   `json:"remaining"`
	Retryable *bool  `json:"retryable"`
	Artifact  string `json:"artifact,omitempty"`
}

const EvidencePrefix = "AK1 "
const Unavailable = "verification unavailable"

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// ParseFindingは許可した識別子と非負の残件数だけを採用する。
func ParseFinding(detail string) *Finding {
	var f Finding
	if !strings.HasPrefix(detail, EvidencePrefix) || json.Unmarshal([]byte(strings.TrimPrefix(detail, EvidencePrefix)), &f) != nil ||
		!identifier.MatchString(f.Class) || !identifier.MatchString(f.ID) || f.Remaining == nil || *f.Remaining < 0 || f.Retryable == nil ||
		(f.Artifact != "" && !identifier.MatchString(f.Artifact)) {
		return nil
	}
	return &f
}

type Trend struct {
	Last  int `json:"last"`
	Best  int `json:"best"`
	Count int `json:"count"`
}

// Observeは原因ごとに残件数を比較し、過去最少を更新した場合だけ改善とする。
func (t *Task) Observe(f *Finding) bool {
	t.Finding = f
	if f == nil {
		return false
	}
	if t.Trends == nil {
		t.Trends = make(map[string]Trend)
	}
	key := f.Class + "/" + f.ID
	v, seen := t.Trends[key]
	if !seen && len(t.Trends) >= 64 {
		return false
	}
	v.Count++
	v.Last = *f.Remaining
	improved := seen && v.Last < v.Best
	if !seen || improved {
		v.Best = v.Last
	}
	t.Trends[key] = v
	return improved
}
