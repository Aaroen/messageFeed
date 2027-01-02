package service

import (
	"testing"
	"time"
)

func TestCrossYearTemporalValidation(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, agentTimeLocation())

	// Yearless Dec 29 / Dec 31 on Jan 2 2027 must resolve to 2026, not future 2027.
	for _, txt := range []string{"LLaDA3.0-Live 开源 12月29日 发布", "12月31日 收盘汇总"} {
		check := validateAgentToolTemporalRequest(txt, "查一下最新新闻", now)
		if !check.OK {
			t.Fatalf("expected cross-year query %q to pass on %s, got %+v", txt, now.Format("2006-01-02"), check)
		}
	}

	// Evidence from 2026-12-31 must NOT conflict with yearless query "12月31日".
	ev := assessAgentWebEvidenceTemporalStatus("12月31日 Anthropic 事件", "最新进展", "发布于 2026-12-31", "2026-12-31T18:00:00Z", now)
	if !ev.OK || ev.Status != agentTemporalEvidenceCurrent {
		t.Fatalf("expected 2026-12-31 evidence to be current on 2027-01-02, got %+v", ev)
	}

	// Explicit future date in 2027 must still be blocked.
	fut := validateAgentToolTemporalRequest("2027-06-01 发布会预告", "查一下今天新闻", now)
	if fut.OK || fut.Status != agentTemporalQueryFutureDate {
		t.Fatalf("expected explicit future date 2027-06-01 rejected, got %+v", fut)
	}

	// Explicit wrong year mismatch must still be blocked.
	conf := assessAgentWebEvidenceTemporalStatus("2026-12-31 财报", "2026-12-31 财报", "2025-12-31 旧闻", "2025-12-31T10:00:00Z", now)
	if conf.OK || conf.Status != agentTemporalEvidenceDateConflict {
		t.Fatalf("expected explicit year conflict 2025-12-31 vs 2026-12-31 rejected, got %+v", conf)
	}
}
