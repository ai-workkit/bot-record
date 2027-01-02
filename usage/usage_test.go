package usage

import (
	"database/sql"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/record"
	"github.com/ai-workkit/bot-record/sfjournal"
)

var monday = time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC) // 2026-W52의 첫날

// run은 attrs를 더한 실행이다. 값이 nil인 속성은 뺀다.
func run(bot, task string, at time.Time, attrs record.Span, steps ...record.Span) record.Run {
	r := record.Run{Start: at, End: at.Add(time.Minute), Attrs: record.Span{
		record.BotID: bot, record.BotVersion: "v1", record.Trigger: "human", record.TaskKey: task,
		record.ExecutionStatus: "success", record.DataScope: "internal",
	}}
	for k, v := range attrs {
		r.Attrs[k] = v
	}
	for _, s := range steps {
		r.Steps = append(r.Steps, record.Step{Name: "s", Start: at, End: at, Attrs: s})
	}
	return r
}

// model은 모델 단계의 속성이다.
func model(attrs record.Span) record.Span {
	s := record.Span{record.RequestModel: "m", record.ProviderName: "p"}
	for k, v := range attrs {
		s[k] = v
	}
	return s
}

func set(t *testing.T, runs ...record.Run) *Set {
	t.Helper()
	var s Set
	for _, r := range runs {
		if err := s.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	return &s
}

func TestReport_Usage(t *testing.T) {
	tokens := record.Span{record.InputTokens: int64(10), record.OutputTokens: int64(2)}
	with := func(s record.Span, cost any) record.Span {
		out := record.Span{}
		for k, v := range s {
			out[k] = v
		}
		out[record.CostUSD] = cost
		return out
	}
	cases := []struct {
		name string
		run  record.Run
		want Counts
	}{
		{"루트와 단계에 모두 있으면 루트만", run("b", "1", monday, with(tokens, 0.5), model(with(tokens, 0.5))),
			Counts{Runs: 1, InputTokens: 10, OutputTokens: 2, CostUSD: 0.5}},
		{"루트에 없으면 단계의 합", run("b", "1", monday, nil, model(with(tokens, 0.25)), model(with(tokens, int64(1)))),
			Counts{Runs: 1, InputTokens: 20, OutputTokens: 4, CostUSD: 1.25}},
		{"비용을 모르는 단계가 있음", run("b", "1", monday, nil, model(with(tokens, 0.25)), model(tokens)),
			Counts{Runs: 1, InputTokens: 20, OutputTokens: 4, CostUSD: 0.25, CostUnknown: 1}},
		{"루트의 0은 단계를 모르면 모름", run("b", "1", monday, record.Span{record.CostUSD: 0.0}, model(tokens)),
			Counts{Runs: 1, InputTokens: 10, OutputTokens: 2, CostUnknown: 1}},
		{"루트가 아는 단계의 합뿐이면 모름", run("b", "1", monday, record.Span{record.CostUSD: 0.8}, model(with(tokens, 0.7)), model(with(tokens, 0.1)), model(tokens)),
			Counts{Runs: 1, InputTokens: 30, OutputTokens: 6, CostUSD: 0.8, CostUnknown: 1}},
		{"루트가 단계의 합보다 크면 앎", run("b", "1", monday, record.Span{record.CostUSD: 0.3}, model(tokens)),
			Counts{Runs: 1, InputTokens: 10, OutputTokens: 2, CostUSD: 0.3}},
		{"단계가 없고 루트에 모델만 있음", run("b", "1", monday, record.Span{record.RequestModel: "m"}),
			Counts{Runs: 1, TokensUnknown: 1, CostUnknown: 1}},
		{"단계가 없고 루트에 토큰만 있음", run("b", "1", monday, tokens),
			Counts{Runs: 1, InputTokens: 10, OutputTokens: 2, CostUnknown: 1}},
		{"입력 토큰만 있음", run("b", "1", monday, nil, model(record.Span{record.InputTokens: int64(10), record.CostUSD: 1.0})),
			Counts{Runs: 1, InputTokens: 10, TokensUnknown: 1, CostUSD: 1}},
		{"출력 토큰만 있음", run("b", "1", monday, nil, model(record.Span{record.OutputTokens: int64(2), record.CostUSD: 1.0})),
			Counts{Runs: 1, OutputTokens: 2, TokensUnknown: 1, CostUSD: 1}},
		{"모델을 부르지 않음", run("b", "1", monday, nil, record.Span{record.ToolName: "t", record.ToolReadonly: true, record.ToolResultStatus: "ok"}),
			Counts{Runs: 1}},
		{"모델을 부르지 않은 저널 실행의 비용 0", run("b", "1", monday, record.Span{record.CostUSD: 0.0}),
			Counts{Runs: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := set(t, c.run).Report(Day, time.Time{}, time.Time{}).Total; got != c.want {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestReport_NotSuccess(t *testing.T) {
	var runs []record.Run
	for i, status := range []string{"success", "failure", "timeout", "undecidable"} {
		runs = append(runs, run("b", strconv.Itoa(i), monday, record.Span{record.ExecutionStatus: status}))
	}
	if got := set(t, runs...).Report(Day, time.Time{}, time.Time{}).Total; got != (Counts{Runs: 4, NotSuccess: 3}) {
		t.Errorf("%+v", got)
	}
}

func TestReport_GroupsAndRange(t *testing.T) {
	seoul := time.FixedZone("KST", 9*60*60)
	cost := func(v float64) record.Span { return record.Span{record.CostUSD: v} }
	s := set(t,
		run("b", "1", monday.Add(-time.Nanosecond), cost(8)),
		run("b", "2", monday, cost(0.1)),
		run("b", "3", monday.Add(7*24*time.Hour-time.Nanosecond), cost(0.2)),
		run("a", "4", monday.Add(time.Hour).In(seoul), cost(4)),
		run("a", "5", time.Date(2026, 12, 28, 8, 0, 0, 0, seoul), cost(16)), // UTC로는 27일
		run("a", "6", monday.Add(7*24*time.Hour), cost(32)),
	)
	week := s.Report(Week, monday, monday.Add(7*24*time.Hour))
	want := Report{
		Rows: []Row{
			{"2026-W52", "a", Counts{Runs: 2, TokensUnknown: 2, CostUSD: 20}},
			{"2026-W52", "b", Counts{Runs: 2, TokensUnknown: 2, CostUSD: 0.3}},
		},
		Total: Counts{Runs: 4, TokensUnknown: 4, CostUSD: 20.3},
	}
	if !reflect.DeepEqual(week, want) {
		t.Errorf("got  %+v\nwant %+v", week, want)
	}
	var periods []string
	for _, r := range s.Report(Day, time.Time{}, time.Time{}).Rows {
		periods = append(periods, r.Period+" "+r.Bot)
	}
	if want := []string{"2026-12-20 b", "2026-12-21 a", "2026-12-21 b", "2026-12-27 a", "2026-12-27 b", "2026-12-28 a"}; !reflect.DeepEqual(periods, want) {
		t.Errorf("got  %v\nwant %v", periods, want)
	}
}

func TestWeek_YearBoundary(t *testing.T) {
	if got := Week(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)); got != "2026-W53" {
		t.Error(got)
	}
}

// 저널을 다시 변환하면 같은 실행이 머지 커밋만 더해져 또 나온다.
func TestAdd_SameRunKeepsLast(t *testing.T) {
	s := set(t,
		run("b", "1", monday, record.Span{record.CostUSD: 1.0}),
		run("b", "1", monday, record.Span{record.CostUSD: 2.0, record.MergeSHA: "abc"}),
		run("b", "1", monday.Add(time.Second), record.Span{record.CostUSD: 4.0}), // 같은 일의 재시도
	)
	if got := s.Report(Day, time.Time{}, time.Time{}).Total; got != (Counts{Runs: 2, TokensUnknown: 2, CostUSD: 6}) {
		t.Errorf("%+v", got)
	}
}

func TestAdd_Invalid(t *testing.T) {
	var s Set
	if err := s.Add(run("b", "1", monday, record.Span{record.CostUSD: -1.0})); err == nil {
		t.Error("음수 비용을 받음")
	}
	if got := s.Report(Day, time.Time{}, time.Time{}); got.Total.Runs != 0 || got.Rows == nil {
		t.Errorf("%+v", got)
	}
}

// 실제 변환기를 거친 저널: 비용을 적지 않는 모델의 단계는 모름으로, 모델을 부르지 않은 실행은 0으로 센다.
func TestReport_Journal(t *testing.T) {
	ms := monday.UnixMilli()
	row := func(id int64, cost int64) sfjournal.RunRow {
		return sfjournal.RunRow{ID: id, TaskID: strconv.FormatInt(id, 10), StartedAt: ms, EndedAt: sql.NullInt64{Int64: ms + 1000, Valid: true},
			Outcome: "published", CostMicros: cost, FactoryVersion: "v1"}
	}
	step := func(id, cost int64, name string) sfjournal.StepRow {
		return sfjournal.StepRow{RunID: id, Name: "code", StartedAt: ms, EndedAt: ms + 500, OK: true, Attempt: 1, Model: name, CostMicros: cost}
	}
	runs, _, err := sfjournal.Convert(
		[]sfjournal.RunRow{row(1, 300000), row(2, 0), row(3, 0), row(4, 100000)},
		map[int64][]sfjournal.StepRow{
			1: {step(1, 100000, "claude-x"), step(1, 200000, "claude-x")},
			2: {step(2, 0, "gpt-x")},
			4: {step(4, 100000, "claude-x"), step(4, 0, "gpt-x")},
		},
		sfjournal.Options{Repository: "o/r", Trigger: "human"})
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Runs: 4, TokensUnknown: 3, CostUSD: 0.4, CostUnknown: 2}
	if got := set(t, runs...).Report(Day, time.Time{}, time.Time{}).Total; got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}
