package reconcile

import (
	"context"
	"fmt"
	"time"
)

// Day는 UTC 하루 [Start, End)다. 호출 기록 파일 이름과 trace 조회 구간이 모두 이 경계를 따른다.
type Day struct {
	Label string    // "2026-12-22"
	Start time.Time // 그날 00:00:00Z
	End   time.Time // 다음 날 00:00:00Z
}

// ParseDay는 YYYY-MM-DD를 UTC 하루로 읽는다.
func ParseDay(s string) (Day, error) {
	start, err := time.ParseInLocation(time.DateOnly, s, time.UTC)
	if err != nil {
		return Day{}, fmt.Errorf("날짜 %q는 YYYY-MM-DD여야 함: %w", s, err)
	}
	return Day{Label: s, Start: start, End: start.AddDate(0, 0, 1)}, nil
}

// CallCounter는 봇이 스스로 센 호출 수를 봇별로 모아 온다.
type CallCounter interface {
	CountCalls(ctx context.Context, d Day) (map[string]int, error)
}

// TraceCounter는 기록 저장소에 들어간 trace 수를 봇별로 모아 온다.
type TraceCounter interface {
	CountTraces(ctx context.Context, d Day) (map[string]int, error)
}

// ProposedCounter는 승인 게이트가 남긴 proposed 사건 수를 제안한 봇별로 모아 온다.
type ProposedCounter interface {
	CountProposed(ctx context.Context, d Day) (map[string]int, error)
}

// OntologyCounter는 온톨로지에 쓰인 객체 수를 봇별로 모아 온다.
type OntologyCounter interface {
	CountOntology(ctx context.Context, d Day) (OntologyCounts, error)
}

// Collect는 두 수를 모아 Run을 부른다. 어느 한쪽이 실패하면 그쪽을 nil로 넘겨
// Run이 기대 봇 전부를 문제로 올리게 하고, 실패 원인은 errs로 함께 돌려준다.
func Collect(ctx context.Context, d Day, expect []Expectation, calls CallCounter, traces TraceCounter) (Report, []error) {
	rep, _, errs := collectRuns(ctx, d, expect, calls, traces)
	return rep, errs
}

// CollectOntology는 Collect에 온톨로지 대사를 더한다. 수를 받지 못한 비교는 NotCompared로 올리고,
// 실패 원인은 errs로 함께 돌려준다.
func CollectOntology(ctx context.Context, d Day, expect []Expectation, calls CallCounter, traces TraceCounter, proposed ProposedCounter, objects OntologyCounter) (Report, []error) {
	rep, t, errs := collectRuns(ctx, d, expect, calls, traces)
	p, err := proposed.CountProposed(ctx, d)
	if err != nil {
		errs = append(errs, fmt.Errorf("proposed 사건 수 수집: %w", err))
		p = nil
	}
	o, err := objects.CountOntology(ctx, d)
	if err != nil {
		errs = append(errs, fmt.Errorf("온톨로지 수 수집: %w", err))
		o = OntologyCounts{}
	}
	rep.Ontology = RunOntology(expect, t, p, o)
	return rep, errs
}

// collectRuns는 받은 trace 수도 돌려준다. 받지 못했으면 nil이다.
func collectRuns(ctx context.Context, d Day, expect []Expectation, calls CallCounter, traces TraceCounter) (Report, map[string]int, []error) {
	var errs []error
	c, err := calls.CountCalls(ctx, d)
	if err != nil {
		errs = append(errs, fmt.Errorf("호출 수 수집: %w", err))
		c = nil
	} else if c == nil {
		c = map[string]int{}
	}
	counted, err := traces.CountTraces(ctx, d)
	t := counted
	if err != nil {
		errs = append(errs, fmt.Errorf("trace 수 수집: %w", err))
		counted, t = nil, nil
	} else if t == nil {
		t = map[string]int{}
	}
	return Run(d.Label, expect, c, t), counted, errs
}
