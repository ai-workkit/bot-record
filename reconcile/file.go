package reconcile

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"

	"github.com/ai-workkit/bot-record/callog"
)

// CallLog는 callog 파일을 CallCounter로 쓴다.
type CallLog struct{ Dir string }

// CountCalls는 그날 호출 기록 파일에서 봇별 서로 다른 trace 수를 센다.
func (c CallLog) CountCalls(_ context.Context, d Day) (map[string]int, error) {
	return callog.Count(c.Dir, d.Label)
}

// FileTraces는 {"day":"2026-12-22","traces":{"review-bot":5}} 모양의 JSON에서 trace 수를 읽는다.
// Langfuse를 쓰기 전과 테스트에서 쓴다.
type FileTraces struct{ Path string }

// CountTraces는 파일의 trace 수를 돌려준다. 날짜가 다르거나 모르는 필드, 음수 값은 오류다.
func (f FileTraces) CountTraces(_ context.Context, d Day) (map[string]int, error) {
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, fmt.Errorf("trace 수 파일 읽기: %w", err)
	}
	var in struct {
		Day    string         `json:"day"`
		Traces map[string]int `json:"traces"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("trace 수 파일 %s: %w", f.Path, err)
	}
	if in.Day != d.Label {
		return nil, fmt.Errorf("trace 수 파일 %s의 날짜 %q가 %q와 다름", f.Path, in.Day, d.Label)
	}
	for bot, n := range in.Traces {
		if n < 0 {
			return nil, fmt.Errorf("trace 수 파일 %s: %s의 값 %d가 음수", f.Path, bot, n)
		}
	}
	return in.Traces, nil
}

// FileOntology는 {"day":"2026-12-22","bot_runs":{"review-bot":5},"proposals":{"review-bot":1}} 모양의 JSON에서
// 온톨로지 객체 수를 읽는다. 온톨로지에 닿을 수 없는 곳과 테스트에서 쓴다. 바로 물을 때는 OntologyAPI를 쓴다.
type FileOntology struct{ Path string }

// CountOntology는 파일의 BotRun 수와 Proposal 수를 돌려준다. 두 값 중 하나라도 없으면 오류다.
func (f FileOntology) CountOntology(_ context.Context, d Day) (OntologyCounts, error) {
	name := "온톨로지 수 파일"
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return OntologyCounts{}, fmt.Errorf("%s 읽기: %w", name, err)
	}
	return parseOntology(name, f.Path, raw, d)
}

// parseOntology는 파일과 API가 같이 쓰는 모양을 읽는다.
func parseOntology(name, path string, raw []byte, d Day) (OntologyCounts, error) {
	var in struct {
		Day       string          `json:"day"`
		BotRuns   map[string]*int `json:"bot_runs"`
		Proposals map[string]*int `json:"proposals"`
	}
	if err := parseCounts(name, path, raw, &in); err != nil {
		return OntologyCounts{}, err
	}
	runs, err := checkCounts(name, path, "bot_runs", in.Day, d, in.BotRuns)
	if err != nil {
		return OntologyCounts{}, err
	}
	proposals, err := checkCounts(name, path, "proposals", in.Day, d, in.Proposals)
	if err != nil {
		return OntologyCounts{}, err
	}
	return OntologyCounts{BotRuns: runs, Proposals: proposals}, nil
}

// FileProposed는 {"day":"2026-12-22","proposed":{"review-bot":1}} 모양의 JSON에서 proposed 사건 수를 읽는다.
type FileProposed struct{ Path string }

// CountProposed는 파일의 proposed 사건 수를 제안한 봇별로 돌려준다.
func (f FileProposed) CountProposed(_ context.Context, d Day) (map[string]int, error) {
	var in struct {
		Day      string          `json:"day"`
		Proposed map[string]*int `json:"proposed"`
	}
	name := "proposed 사건 수 파일"
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, fmt.Errorf("%s 읽기: %w", name, err)
	}
	if err := parseCounts(name, f.Path, raw, &in); err != nil {
		return nil, err
	}
	return checkCounts(name, f.Path, "proposed", in.Day, d, in.Proposed)
}

// parseCounts는 JSON 하나를 v로 읽는다. 모르는 필드, 겹친 키, 뒤에 붙은 글은 오류다.
func parseCounts(name, path string, raw []byte, v any) error {
	if err := jsonv2.Unmarshal(raw, v, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%s %s: %w", name, path, err)
	}
	return nil
}

// checkCounts는 날짜와 값을 검사한다. 빠진 필드와 null은 0건이 아니라 오류다.
func checkCounts(name, path, field, day string, d Day, in map[string]*int) (map[string]int, error) {
	if day != d.Label {
		return nil, fmt.Errorf("%s %s의 날짜 %q가 %q와 다름", name, path, day, d.Label)
	}
	if in == nil {
		return nil, fmt.Errorf("%s %s에 %s가 없음", name, path, field)
	}
	out := make(map[string]int, len(in))
	for bot, n := range in {
		if n == nil {
			return nil, fmt.Errorf("%s %s: %s의 %s 값이 null", name, path, bot, field)
		}
		if *n < 0 {
			return nil, fmt.Errorf("%s %s: %s의 %s 값 %d가 음수", name, path, bot, field, *n)
		}
		out[bot] = *n
	}
	return out, nil
}
