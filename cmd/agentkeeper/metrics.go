package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"

	"github.com/hatolife/AgentKeeper/internal/state"
)

type reference struct {
	Expected *bool    `json:"expected"`
	Cost     *float64 `json:"cost,omitempty"`
}
type metrics struct {
	Cases             int      `json:"cases"`
	Verified          int      `json:"verified"`
	Attempts          int      `json:"attempts"`
	Seconds           float64  `json:"seconds"`
	AttemptsPerResult *float64 `json:"attempts_per_result"`
	SecondsPerResult  *float64 `json:"seconds_per_result"`
	CostPerResult     *float64 `json:"cost_per_result"`
	FalseAccepts      int      `json:"false_accepts"`
	FalseRejects      int      `json:"false_rejects"`
	Pending           int      `json:"pending"`
	Unknown           int      `json:"unlabeled"`
}

// measureは同一の正解表で実行を比較し、保留と未判定を区別する。
func measure(st state.State, refs map[string]reference) (metrics, error) {
	var m metrics
	known := refs != nil
	cost := 0.0
	ids := []string{}
	if refs == nil {
		for id := range st.Tasks {
			ids = append(ids, id)
		}
	} else {
		if len(refs) == 0 {
			return m, fmt.Errorf("empty reference set")
		}
		for id := range refs {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		t, ok := st.Tasks[id]
		if !ok {
			return m, fmt.Errorf("missing case %q", id)
		}
		r := refs[id]
		if refs != nil && r.Expected == nil {
			return m, fmt.Errorf("missing expected verdict %q", id)
		}
		m.Cases++
		m.Attempts += t.Attempts
		m.Seconds += t.Elapsed.Seconds()
		if r.Cost == nil {
			known = false
		} else if *r.Cost < 0 || math.IsInf(cost+*r.Cost, 0) {
			return m, fmt.Errorf("invalid cost")
		} else {
			cost += *r.Cost
		}
		if r.Expected == nil {
			m.Unknown++
		}
		switch t.Status {
		case state.Completed:
			m.Verified++
			if r.Expected != nil && !*r.Expected {
				m.FalseAccepts++
			}
		case state.Blocked:
			if t.VerificationFailures == 0 || t.VerificationUnavailable > 0 || t.MeasurementFailures > 0 {
				m.Pending++
			} else if r.Expected != nil && *r.Expected {
				m.FalseRejects++
			}
		default:
			m.Pending++
		}
	}
	if m.Verified > 0 {
		n := float64(m.Verified)
		a, s, c := float64(m.Attempts)/n, m.Seconds/n, cost/n
		m.AttemptsPerResult = &a
		m.SecondsPerResult = &s
		if known {
			m.CostPerResult = &c
		}
	}
	return m, nil
}

// reportMetricsは課金APIを利用せずローカルの正解表と実測費用を読み込む。
func reportMetrics(st state.State, path string) error {
	var refs map[string]reference
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &refs); err != nil {
			return err
		}
		if refs == nil {
			return fmt.Errorf("expected reference object")
		}
	}
	m, err := measure(st, refs)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(m)
}
