package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/langfuse/langfusetest"
	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/schema"
)

const outcomeTrace = "0af7651916cd43dd8448eb211c80319c"

// exported는 온톨로지의 collector outcome export가 쓰는 한 줄이다. 필드의 순서까지 같다.
func exported(trace, subject, kind, value string) string {
	return fmt.Sprintf(`{"id":"outcome:%[3]s:%[2]s","trace_id":%[1]q,"subject":%[2]q,"kind":%[3]q,"value":%[4]s,"decided_by":"rule","decided_at":"2026-12-22T01:02:03Z"}`,
		trace, subject, kind, value)
}

// 온톨로지 docs/design/outcomes.md의 두 표를 그대로 옮긴 변환 표다.
func TestOutcome_Table(t *testing.T) {
	names, err := schema.Scores()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, c := range []struct {
		subject, kind, value string
		name                 string // 비면 건너뜀
		want                 any    // 건너뛰면 세는 이름
	}{
		{"proposal:p-1", "reverted_within_14d", "true", "revert_or_fix_within_14d", true},
		{"proposal:p-1", "reverted_within_14d", "false", "", "reverted_within_14d=false"},
		{"proposal:p-1", "wrong_block", "true", "", "wrong_block"},
		{"proposal:p-1", "assignee_accepted", "false", "assignee_accepted", false},
		{"proposal:p-1", "p50_delta_ms", "-12.5", "p50_delta_ms", -12.5},
		// 지적의 판정은 review-bot이 보낸다. trace_id가 있어도 건너뛴다.
		{"finding:2", "applied_before_merge", "true", "", "applied_before_merge"},
		{"finding:2", "applied_before_merge", "false", "", "applied_before_merge"},
		{"finding:2", "finding_label", `"missed"`, "", "finding_label"},
		{"finding:2", "outdated_7d", "true", "", "outdated_7d"},
	} {
		kinds[c.kind] = true
		l, skipped, err := parseOutcome([]byte(exported(outcomeTrace, c.subject, c.kind, c.value)), names)
		if err != nil {
			t.Errorf("%s=%s: %v", c.kind, c.value, err)
			continue
		}
		if c.name == "" {
			if skipped != c.want || l.score.Name != "" {
				t.Errorf("%s=%s: %+v, 건너뜀 %q, 기대 %q", c.kind, c.value, l, skipped, c.want)
			}
			continue
		}
		if skipped != "" || l.score.Name != c.name || l.score.Value != c.want || l.score.TraceID != outcomeTrace ||
			!l.at.Equal(time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)) {
			t.Errorf("%s=%s: %+v, 건너뜀 %q", c.kind, c.value, l, skipped)
		}
	}
	for kind := range outcomeKinds {
		if !kinds[kind] {
			t.Errorf("표에 없는 kind %s를 바꿈", kind)
		}
	}
}

func TestOutcome_Rejects(t *testing.T) {
	names, err := schema.Scores()
	if err != nil {
		t.Fatal(err)
	}
	good := exported(outcomeTrace, "proposal:p-1", "reverted_within_14d", "true")
	for name, c := range map[string]struct{ line, want string }{
		"모르는 kind":        {exported(outcomeTrace, "proposal:p-1", "correct_block", "true"), `모르는 kind "correct_block"`},
		"score 이름을 kind로": {exported(outcomeTrace, "proposal:p-1", "revert_or_fix_within_14d", "true"), "모르는 kind"},
		"trace가 없는 제안":    {exported("", "proposal:p-1", "reverted_within_14d", "true"), "trace_id가 비어"},
		"지적 kind에 제안":     {exported(outcomeTrace, "proposal:p-1", "applied_before_merge", "true"), "대상은 finding:"},
		"제안 kind에 지적":     {exported(outcomeTrace, "finding:1", "wrong_block", "true"), "대상은 proposal:"},
		"지적의 id 없음":       {exported("", "finding:", "applied_before_merge", "true"), "대상은 finding:"},
		"지적의 판정 시각 없음":    {`{"id":"outcome:outdated_7d:finding:1","trace_id":"","subject":"finding:1","kind":"outdated_7d","value":true,"decided_by":"rule"}`, "decided_at"},
		"지적의 id가 대상과 다름":  {strings.Replace(exported("", "finding:1", "outdated_7d", "true"), `"subject":"finding:1"`, `"subject":"finding:2"`, 1), "id가"},
		"trace 형식":        {exported("bot_run:1", "proposal:p-1", "reverted_within_14d", "true"), "trace_id 형식"},
		"지적의 값의 종류":       {exported("", "finding:1", "applied_before_merge", "1"), "applied_before_merge"},
		"되돌림의 값이 수":       {exported(outcomeTrace, "proposal:p-1", "reverted_within_14d", "0"), "revert_or_fix_within_14d"},
		"값이 null":         {exported(outcomeTrace, "proposal:p-1", "reverted_within_14d", "null"), "revert_or_fix_within_14d"},
		"목록에 없는 라벨":       {exported(outcomeTrace, "finding:1", "finding_label", `"good"`), "finding_label"},
		"거짓인 오차단":         {exported(outcomeTrace, "proposal:p-1", "wrong_block", "false"), "wrong_block의 값은 true"},
		"id가 대상과 다름":      {strings.Replace(good, `"subject":"proposal:p-1"`, `"subject":"proposal:p-2"`, 1), "id가"},
		"대상 없음":           {exported(outcomeTrace, "", "reverted_within_14d", "true"), "대상은 proposal:"},
		"판정 시각 없음":        {strings.Replace(good, `,"decided_at":"2026-12-22T01:02:03Z"`, "", 1), "decided_at"},
		"모르는 필드":          {strings.Replace(good, `"decided_by"`, `"markings":["security"],"decided_by"`, 1), "markings"},
		"평가 기록의 형식":       {`{"trace_id":"` + outcomeTrace + `","name":"outdated_7d","value":true}`, "JSON 해석 실패"},
		"한 줄에 둘":          {good + good, "하나만"},
	} {
		if l, skipped, err := parseOutcome([]byte(c.line), names); err == nil || !strings.Contains(err.Error(), c.want) || skipped != "" {
			t.Errorf("%s: %+v, 건너뜀 %q, 오류 %v, 기대 %q", name, l, skipped, err, c.want)
		}
	}
}

// 온톨로지는 늘 전체를 내보낸다. 다시 읽어도 Score는 하나이고, 건너뛴 것과 보내지 못한 것이 수로 나온다.
func TestOutcome_SendTwice(t *testing.T) {
	srv := langfusetest.New(t)
	r := testRun("Ev1", start)
	emit(t, srv, r)
	id := otelrecord.StableTraceID(r).String()
	lines := []string{
		exported(id, "proposal:p-1", "reverted_within_14d", "true"),
		exported(id, "proposal:p-2", "reverted_within_14d", "true"), // 한 실행이 낸 제안 둘
		exported(id, "proposal:p-3", "reverted_within_14d", "false"),
		exported(id, "proposal:p-4", "wrong_block", "true"),
		exported("", "proposal:p-5", "wrong_block", "true"),
		exported("", "finding:1", "applied_before_merge", "true"),
		exported(id, "finding:2", "applied_before_merge", "false"),
		exported("", "finding:1", "finding_label", `"missed"`),
	}
	in := strings.Join(lines, "\n")
	first := score(srv.URL, in, "-outcomes")
	slices.Reverse(lines)
	second := score(srv.URL, strings.Join(lines, "\n"), "-outcomes")
	const want = "건너뜀 applied_before_merge 2건\n건너뜀 finding_label 1건\n건너뜀 reverted_within_14d=false 1건\n건너뜀 wrong_block 2건\n"
	if first.code != 0 || second.code != 0 || first.stderr != "" || !strings.HasSuffix(first.stdout, want) || !strings.HasSuffix(second.stdout, want) {
		t.Fatalf("종료 코드 %d, %d\n%s%s%s", first.code, second.code, first.stdout, first.stderr, second.stdout)
	}
	got := srv.Scores()
	if len(got) != 2 {
		t.Fatalf("Score 수 = %d, 기대 2: %v", len(got), got)
	}
	for _, s := range got {
		if s["name"] != "revert_or_fix_within_14d" || s["value"] != 1.0 || s["traceId"] != id {
			t.Errorf("Score = %v", s)
		}
	}

	failed := score(srv.URL, exported("", "proposal:p-6", "reverted_within_14d", "true")+"\n"+exported(id, "proposal:p-1", "correct_block", "true")+"\n"+in, "-outcomes")
	if failed.code != 1 || !strings.Contains(failed.stderr, "보내지 못한 줄: 1, 2\n") || !strings.HasSuffix(failed.stdout, want) {
		t.Errorf("종료 코드 %d\n%s%s", failed.code, failed.stdout, failed.stderr)
	}
	if n := len(srv.Scores()); n != 2 {
		t.Errorf("Score 수 = %d, 기대 2", n)
	}
}

func TestOutcome_Options(t *testing.T) {
	if got := score("http://127.0.0.1:1", "", "-outcomes", "-runs", runsFile(t, testRun("Ev1", start))); got.code != 2 || !strings.Contains(got.stderr, "-outcomes") {
		t.Errorf("종료 코드 %d, %s", got.code, got.stderr)
	}
	// 형식을 밝히지 않으면 판정을 평가 기록으로 읽지 않는다.
	if got := score("http://127.0.0.1:1", exported(outcomeTrace, "proposal:p-1", "wrong_block", "true")); got.code != 1 {
		t.Errorf("종료 코드 %d, %s", got.code, got.stderr)
	}
}
