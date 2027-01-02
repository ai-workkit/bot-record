// Package usage는 봇 실행 기록(record.Run)에서 기간과 봇별 실행 수, 토큰, 비용을 더한다.
package usage

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
)

// costTolerance는 단계 비용을 더할 때 생기는 부동소수점 오차다.
const costTolerance = 1e-9

// Counts는 실행 여럿을 더한 값이다. Unknown이 붙은 수의 실행은 값이 일부나 전부 빠져 있어 합이 실제보다 작다.
type Counts struct {
	Runs          int     `json:"runs"`
	NotSuccess    int     `json:"not_success"` // failure, timeout, undecidable
	InputTokens   int64   `json:"input_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	TokensUnknown int     `json:"tokens_unknown"`
	CostUSD       float64 `json:"cost_usd"`
	CostUnknown   int     `json:"cost_unknown"`
}

// Row는 한 기간의 봇 하나다.
type Row struct {
	Period string `json:"period"`
	Bot    string `json:"bot"`
	Counts
}

// Report는 기간, 봇 이름 순으로 늘어놓은 줄과 전체 합이다.
type Report struct {
	Rows  []Row  `json:"rows"`
	Total Counts `json:"total"`
}

// Day는 UTC 날짜다. 일일 대사와 같은 하루다.
func Day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// Week는 UTC 기준 ISO 주다. 예: 2026-W53
func Week(t time.Time) string {
	year, week := t.UTC().ISOWeek()
	return fmt.Sprintf("%04d-W%02d", year, week)
}

// Set은 실행을 모은다. 같은 실행을 여러 번 넣으면 마지막 것만 센다.
type Set struct {
	runs map[trace.TraceID]record.Run
}

// Add는 검사를 통과한 실행을 넣는다. 같은 실행인지는 otelrecord.StableTraceID로 본다.
// 저널을 다시 변환하면 지난 실행이 머지 커밋 같은 값만 바뀌어 또 나오기 때문이다.
func (s *Set) Add(r record.Run) error {
	if err := r.Validate(nil); err != nil {
		return err
	}
	if s.runs == nil {
		s.runs = map[trace.TraceID]record.Run{}
	}
	s.runs[otelrecord.StableTraceID(r)] = r
	return nil
}

// Report는 시작 시각이 [since, until)인 실행을 period가 준 기간별로 더한다. 0인 시각은 그쪽 끝을 막지 않는다.
func (s *Set) Report(period func(time.Time) string, since, until time.Time) Report {
	type key struct{ period, bot string }
	groups := map[key]*Counts{}
	var total Counts
	for _, r := range s.runs {
		if !since.IsZero() && r.Start.Before(since) || !until.IsZero() && !r.Start.Before(until) {
			continue
		}
		bot, _ := r.Attrs[record.BotID].(string)
		k := key{period(r.Start), bot}
		if groups[k] == nil {
			groups[k] = &Counts{}
		}
		groups[k].add(r)
		total.add(r)
	}
	rows := make([]Row, 0, len(groups))
	for k, c := range groups {
		rows = append(rows, Row{k.period, k.bot, c.rounded()})
	}
	slices.SortFunc(rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Period, b.Period), cmp.Compare(a.Bot, b.Bot))
	})
	return Report{rows, total.rounded()}
}

func (c *Counts) add(r record.Run) {
	c.Runs++
	if r.Attrs[record.ExecutionStatus] != "success" {
		c.NotSuccess++
	}
	input, inputKnown := amount(r, record.InputTokens)
	output, outputKnown := amount(r, record.OutputTokens)
	c.InputTokens += int64(input)
	c.OutputTokens += int64(output)
	if !inputKnown || !outputKnown {
		c.TokensUnknown++
	}
	cost, costKnown := amount(r, record.CostUSD)
	c.CostUSD += cost
	if !costKnown {
		c.CostUnknown++
	}
}

// rounded는 비용을 백만분의 1달러로 반올림한다. 더하는 순서에 따라 끝자리가 달라지지 않게 한다.
func (c Counts) rounded() Counts {
	c.CostUSD = math.Round(c.CostUSD*1e6) / 1e6
	return c
}

// amount는 실행 하나의 토큰이나 비용이다. 루트의 값은 단계의 합이므로(docs/design/otel-span.md) 둘을 더하지 않는다.
// known이 거짓이면 빠진 값이 있다. 값을 모르는 모델 단계가 있는데 루트가 아는 단계의 합보다 크지 않으면 루트도
// 모르는 것이다. software-factory 저널은 비용을 모를 때도 루트에 0을 적는다.
func amount(r record.Run, key string) (value float64, known bool) {
	var steps float64
	models, missing := 0, 0
	for _, s := range r.Steps {
		v, ok := number(s.Attrs[key])
		steps += v
		if s.Kind() == record.StepModel {
			models++
			if !ok {
				missing++
			}
		}
	}
	root, ok := number(r.Attrs[key])
	switch {
	case ok:
		return root, missing == 0 || root > steps+costTolerance
	case models > 0:
		return steps, missing == 0
	default:
		return steps, !usedModel(r.Attrs)
	}
}

// usedModel은 모델 단계가 없는 실행의 루트에 모델을 부른 흔적이 있는지 본다. 없으면 규칙만 돈 실행이라 사용량이 0이다.
// 저널은 모델을 부르지 않은 실행에도 비용 0을 적으므로 0은 흔적이 아니다.
func usedModel(root record.Span) bool {
	for _, k := range []string{record.ProviderName, record.RequestModel, record.ResponseModel} {
		if _, ok := root[k]; ok {
			return true
		}
	}
	for _, k := range []string{record.InputTokens, record.OutputTokens, record.CostUSD} {
		if v, _ := number(root[k]); v > 0 {
			return true
		}
	}
	return false
}

// number는 Validate를 통과한 숫자 속성을 읽는다.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	}
	return 0, false
}
