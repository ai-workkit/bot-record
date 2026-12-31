package schema

import (
	"slices"
	"testing"
)

func TestScores(t *testing.T) {
	got, err := Scores()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 20 {
		t.Errorf("Score 이름 = %d개, 기대 20", len(got))
	}
	if s := got["quiz_correct"]; s.Kind != Bool {
		t.Errorf("quiz_correct = %+v", s)
	}
	if s := got["judge_score"]; s.Kind != Number {
		t.Errorf("judge_score = %+v", s)
	}
	if s := got["finding_label"]; s.Kind != Category || len(s.Categories) != 6 || !slices.Contains(s.Categories, "missed") {
		t.Errorf("finding_label = %+v", s)
	}
	if s := got["route_label"]; s.Kind != Category || !slices.Equal(s.Categories, []string{"issue_lookup", "wiki_lookup", "code_agent", "clarify"}) {
		t.Errorf("route_label = %+v", s)
	}
}

func TestParseScores_Rejects(t *testing.T) {
	for name, in := range map[string]string{
		"score 없음":   "trace: {}\n",
		"모르는 종류":     "score:\n  a: text\n",
		"빈 목록":       "score:\n  a: []\n",
		"목록에 문자열 아님": "score:\n  a: [1, 2]\n",
		"형식 오류":      "score: [",
	} {
		if got, err := parseScores([]byte(in)); err == nil {
			t.Errorf("%s을 통과시킴: %v", name, got)
		}
	}
}

func TestScoreValue(t *testing.T) {
	label := Score{Kind: Category, Categories: []string{"a", "b"}}
	for _, c := range []struct {
		name  string
		score Score
		in    any
		want  any // nil이면 거부
	}{
		{"참", Score{Kind: Bool}, true, true},
		{"거짓", Score{Kind: Bool}, false, false},
		{"문자열 참", Score{Kind: Bool}, "true", true},
		{"문자열 거짓", Score{Kind: Bool}, "false", false},
		{"참이 아닌 문자열", Score{Kind: Bool}, "yes", nil},
		{"참 대신 수", Score{Kind: Bool}, 1.0, nil},
		{"수", Score{Kind: Number}, 0.5, 0.5},
		{"문자열 수", Score{Kind: Number}, "0.5", nil},
		{"목록에 있음", label, "a", "a"},
		{"목록에 없음", label, "c", nil},
		{"판정 못 함", Score{Kind: Bool}, nil, nil},
		{"빈 수", Score{Kind: Number}, nil, nil},
	} {
		got, err := c.score.Value(c.in)
		if (err == nil) != (c.want != nil) || got != c.want {
			t.Errorf("%s: %v, %v, 기대 %v", c.name, got, err, c.want)
		}
	}
}
