package reconcile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRunOntology(t *testing.T) {
	type m = map[string]int
	expect := []Expectation{{Bot: "review"}, {Bot: "status-board"}}
	tests := []struct {
		name                string
		traces, botRuns     m
		proposed, proposals m
		want                []OntologyProblem
	}{
		{"모두 같음", m{"review": 5, "status-board": 1}, m{"review": 5, "status-board": 1}, m{"review": 2}, m{"review": 2}, nil},
		{"아무 일도 없는 날", m{}, m{}, m{}, m{}, nil},
		{"양쪽 다 0으로 적음", m{"review": 0}, m{"review": 0}, m{"shadow": 0}, m{"shadow": 0}, nil},
		{"BotRun이 적음", m{"review": 5}, m{"review": 4}, m{}, m{},
			[]OntologyProblem{{"review", BotRunMismatch, new(5), new(4), "trace 5건, BotRun 4건"}}},
		{"BotRun이 많음", m{"review": 4}, m{"review": 5}, m{}, m{},
			[]OntologyProblem{{"review", BotRunMismatch, new(4), new(5), "trace 4건, BotRun 5건"}}},
		{"Proposal이 적음", m{}, m{}, m{"review": 2}, m{"review": 1},
			[]OntologyProblem{{"review", ProposalMismatch, new(2), new(1), "proposed 사건 2건, Proposal 1건"}}},
		{"Proposal이 많음", m{}, m{}, m{"review": 1}, m{"review": 2},
			[]OntologyProblem{{"review", ProposalMismatch, new(1), new(2), "proposed 사건 1건, Proposal 2건"}}},
		{"합은 같고 봇이 다름", m{"review": 2, "status-board": 1}, m{"review": 1, "status-board": 2}, m{}, m{},
			[]OntologyProblem{
				{"review", BotRunMismatch, new(2), new(1), "trace 2건, BotRun 1건"},
				{"status-board", BotRunMismatch, new(1), new(2), "trace 1건, BotRun 2건"},
			}},
		{"trace에만 있는 봇", m{"review": 5}, m{}, m{}, m{},
			[]OntologyProblem{{"review", BotRunMismatch, new(5), nil, "trace 5건, BotRun 수 없음"}}},
		{"BotRun에만 있는 봇", m{}, m{"review": 5}, m{}, m{},
			[]OntologyProblem{{"review", BotRunMismatch, nil, new(5), "trace 수 없음, BotRun 5건"}}},
		{"proposed에만 있는 봇", m{}, m{}, m{"review": 1}, m{},
			[]OntologyProblem{{"review", ProposalMismatch, new(1), nil, "proposed 사건 1건, Proposal 수 없음"}}},
		{"Proposal에만 있는 봇", m{}, m{}, m{}, m{"review": 1},
			[]OntologyProblem{{"review", ProposalMismatch, nil, new(1), "proposed 사건 수 없음, Proposal 1건"}}},
		{"0건과 수 없음은 다름", m{"review": 0}, m{}, m{}, m{"review": 0},
			[]OntologyProblem{
				{"review", BotRunMismatch, new(0), nil, "trace 0건, BotRun 수 없음"},
				{"review", ProposalMismatch, nil, new(0), "proposed 사건 수 없음, Proposal 0건"},
			}},
		{"등록 안 된 봇의 수가 다름", m{"shadow": 3}, m{"shadow": 2}, m{}, m{},
			[]OntologyProblem{{"shadow", BotRunMismatch, new(3), new(2), "trace 3건, BotRun 2건"}}},
		{"등록 안 된 봇이 제안만 남김", m{}, m{}, m{"shadow": 1}, m{"shadow": 1},
			[]OntologyProblem{{"shadow", Unknown, new(1), new(1), "기대 목록에 없는 봇"}}},
		{"등록 안 된 봇에 trace도 있으면 Run이 올림", m{"shadow": 1}, m{"shadow": 1}, m{"shadow": 1}, m{"shadow": 1}, nil},
		{"trace 수를 못 받음", nil, m{"review": 5}, m{"review": 1}, m{"review": 2},
			[]OntologyProblem{
				{Kind: NotCompared, Detail: "trace 수가 없어 비교하지 못함"},
				{"review", ProposalMismatch, new(1), new(2), "proposed 사건 1건, Proposal 2건"},
			}},
		{"온톨로지 수를 못 받음", m{}, nil, m{}, nil,
			[]OntologyProblem{
				{Kind: NotCompared, Detail: "BotRun 수가 없어 비교하지 못함"},
				{Kind: NotCompared, Detail: "Proposal 수가 없어 비교하지 못함"},
			}},
		{"proposed 수를 못 받음", m{}, m{}, nil, m{},
			[]OntologyProblem{{Kind: NotCompared, Detail: "proposed 사건 수가 없어 비교하지 못함"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RunOntology(expect, tt.traces, tt.proposed, OntologyCounts{BotRuns: tt.botRuns, Proposals: tt.proposals})
			if got == nil {
				t.Fatal("비교했는데 nil이라 대사를 하지 않은 것과 구분되지 않음")
			}
			if len(got) != len(tt.want) || len(got) > 0 && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			if ok := (Report{Ontology: got}).OK(); ok != (len(tt.want) == 0) {
				t.Errorf("OK = %v", ok)
			}
		})
	}
}

type fakeOntology struct {
	proposed map[string]int
	objects  OntologyCounts
	err      error
}

func (f fakeOntology) CountProposed(context.Context, Day) (map[string]int, error) {
	return f.proposed, f.err
}
func (f fakeOntology) CountOntology(context.Context, Day) (OntologyCounts, error) {
	return f.objects, f.err
}

func TestCollectOntology(t *testing.T) {
	boom := errors.New("boom")
	day, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	five := fakeCounts{m: map[string]int{"review": 5}}
	good := fakeOntology{proposed: map[string]int{}, objects: OntologyCounts{map[string]int{"review": 5}, map[string]int{}}}
	// 오류와 함께 온 수는 믿지 않는다.
	bad := good
	bad.err = boom
	tests := []struct {
		name              string
		traces            fakeCounts
		proposed, objects fakeOntology
		wantDetails       []string
		wantErrs          []string
	}{
		{"정상", five, good, good, nil, nil},
		{"trace 수집 실패", fakeCounts{m: five.m, err: boom}, good, good,
			[]string{"trace 수가 없어 비교하지 못함"}, []string{"trace 수 수집: boom"}},
		{"trace 수가 nil", fakeCounts{}, good, good, []string{"trace 수가 없어 비교하지 못함"}, nil},
		{"proposed 수집 실패", five, bad, good,
			[]string{"proposed 사건 수가 없어 비교하지 못함"}, []string{"proposed 사건 수 수집: boom"}},
		{"온톨로지 수집 실패", five, good, bad,
			[]string{"BotRun 수가 없어 비교하지 못함", "Proposal 수가 없어 비교하지 못함"}, []string{"온톨로지 수 수집: boom"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, errs := CollectOntology(context.Background(), day, []Expectation{{Bot: "review"}}, five, tt.traces, tt.proposed, tt.objects)
			var details, messages []string
			for _, p := range rep.Ontology {
				details = append(details, p.Detail)
			}
			for _, e := range errs {
				messages = append(messages, e.Error())
			}
			if !reflect.DeepEqual(details, tt.wantDetails) || !reflect.DeepEqual(messages, tt.wantErrs) {
				t.Errorf("문제 %q, 오류 %q", details, messages)
			}
			if rep.Ontology == nil || rep.OK() != (tt.wantDetails == nil) {
				t.Errorf("OK = %v, %+v", rep.OK(), rep)
			}
		})
	}
}

func TestFileOntologyAndProposed(t *testing.T) {
	day, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	ontology := func(path string) (any, error) {
		return FileOntology{Path: path}.CountOntology(context.Background(), day)
	}
	proposed := func(path string) (any, error) {
		return FileProposed{Path: path}.CountProposed(context.Background(), day)
	}
	tests := []struct {
		name    string
		read    func(string) (any, error)
		content string
		want    any
		wantErr string
	}{
		{"온톨로지 정상", ontology, `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":0}}`,
			OntologyCounts{map[string]int{"review": 5}, map[string]int{"review": 0}}, ""},
		{"온톨로지 빈 날", ontology, `{"day":"2026-12-22","bot_runs":{},"proposals":{}}`, OntologyCounts{map[string]int{}, map[string]int{}}, ""},
		{"온톨로지 날짜 다름", ontology, `{"day":"2026-12-21","bot_runs":{},"proposals":{}}`, nil, "날짜"},
		{"온톨로지 날짜 없음", ontology, `{"bot_runs":{},"proposals":{}}`, nil, "날짜"},
		{"bot_runs 없음", ontology, `{"day":"2026-12-22","proposals":{}}`, nil, "bot_runs가 없음"},
		{"proposals 없음", ontology, `{"day":"2026-12-22","bot_runs":{}}`, nil, "proposals가 없음"},
		{"proposals가 null", ontology, `{"day":"2026-12-22","bot_runs":{},"proposals":null}`, nil, "proposals가 없음"},
		{"봇의 수가 null", ontology, `{"day":"2026-12-22","bot_runs":{"review":null},"proposals":{}}`, nil, "review의 bot_runs 값이 null"},
		{"음수", ontology, `{"day":"2026-12-22","bot_runs":{},"proposals":{"review":-1}}`, nil, "음수"},
		{"소수", ontology, `{"day":"2026-12-22","bot_runs":{"review":1.5},"proposals":{}}`, nil, "bot_runs"},
		{"모르는 필드", ontology, `{"day":"2026-12-22","bot_runs":{},"proposals":{},"traces":{}}`, nil, "traces"},
		{"같은 봇이 두 번", ontology, `{"day":"2026-12-22","bot_runs":{"review":5,"review":4},"proposals":{}}`, nil, "review"},
		{"잘린 파일", ontology, `{"day":"2026-12-22","bot_runs":{"review":5}`, nil, "EOF"},
		{"뒤에 붙은 글", ontology, `{"day":"2026-12-22","bot_runs":{},"proposals":{}}{}`, nil, "after top-level value"},
		{"빈 파일", ontology, ``, nil, "EOF"},
		{"proposed 정상", proposed, `{"day":"2026-12-22","proposed":{"review":2}}`, map[string]int{"review": 2}, ""},
		{"proposed 날짜 다름", proposed, `{"day":"2026-12-23","proposed":{}}`, nil, "날짜"},
		{"proposed 없음", proposed, `{"day":"2026-12-22"}`, nil, "proposed가 없음"},
		{"proposed에 온톨로지 파일을 줌", proposed, `{"day":"2026-12-22","bot_runs":{},"proposals":{}}`, nil, "bot_runs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "in.json")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := tt.read(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), path) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	for _, read := range []func(string) (any, error){ontology, proposed} {
		if _, err := read(filepath.Join(t.TempDir(), "none.json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("파일이 없는데 err = %v", err)
		}
	}
}
