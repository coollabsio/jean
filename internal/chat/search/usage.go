package search

import (
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// UsageSummaryRow is the token usage of every run of one (backend, model)
// pair. Rust: UsageSummaryRow (camelCase).
type UsageSummaryRow struct {
	Backend                  model.Backend `json:"backend"`
	Model                    *string       `json:"model"`
	RunCount                 uint32        `json:"runCount"`
	InputTokens              uint64        `json:"inputTokens"`
	OutputTokens             uint64        `json:"outputTokens"`
	CacheReadInputTokens     uint64        `json:"cacheReadInputTokens"`
	CacheCreationInputTokens uint64        `json:"cacheCreationInputTokens"`
	// Sum of CLI-reported cost_usd over the runs that reported one.
	ReportedCostUSD  model.F64 `json:"reportedCostUsd"`
	ReportedCostRuns uint32    `json:"reportedCostRuns"`
}

// SummarizeUsage aggregates run usage per (backend, model), in first-seen
// order. Runs without usage, or started before since (unix seconds), are
// skipped. A run without its own backend inherits the session's.
func SummarizeUsage(sessions []*model.SessionMetadata, since *uint64) []UsageSummaryRow {
	rows := []UsageSummaryRow{}
	for _, session := range sessions {
		for i := range session.Runs {
			run := &session.Runs[i]
			usage := run.Usage
			if usage == nil || (since != nil && run.StartedAt < *since) {
				continue
			}
			backend := session.Backend
			if run.Backend != nil {
				backend = *run.Backend
			}
			row := findRow(rows, backend, run.Model)
			if row == nil {
				rows = append(rows, UsageSummaryRow{Backend: backend, Model: run.Model})
				row = &rows[len(rows)-1]
			}
			row.RunCount++
			row.InputTokens += usage.InputTokens
			row.OutputTokens += usage.OutputTokens
			row.CacheReadInputTokens += usage.CacheReadInputTokens
			row.CacheCreationInputTokens += usage.CacheCreationInputTokens
			if usage.CostUSD != nil {
				row.ReportedCostUSD += *usage.CostUSD
				row.ReportedCostRuns++
			}
		}
	}
	return rows
}

func findRow(rows []UsageSummaryRow, backend model.Backend, m *string) *UsageSummaryRow {
	for i := range rows {
		r := &rows[i]
		if r.Backend == backend && (r.Model == nil) == (m == nil) && (m == nil || *r.Model == *m) {
			return r
		}
	}
	return nil
}

// GetUsageSummary sums usage across all sessions on this server, optionally
// only runs started in the last days days. Rust: get_usage_summary.
func GetUsageSummary(rt *core.Runtime, days *uint32) ([]UsageSummaryRow, error) {
	var since *uint64
	if days != nil {
		now := uint64(time.Now().Unix())
		cut := uint64(*days) * 86_400
		s := uint64(0)
		if now > cut {
			s = now - cut
		}
		since = &s
	}
	ids, err := store.ListAllSessionIDs(rt)
	if err != nil {
		return nil, err
	}
	sessions := make([]*model.SessionMetadata, 0, len(ids))
	for _, id := range ids {
		if m, err := store.LoadMetadata(rt, id); err == nil && m != nil {
			sessions = append(sessions, m)
		}
	}
	return SummarizeUsage(sessions, since), nil
}
