package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/langfuse"
	"github.com/ai-workkit/bot-record/langfuse/langfusetest"
	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
)

var start = time.Date(2026, 12, 20, 23, 59, 0, 0, time.UTC)

func testRun(event string, at time.Time) record.Run {
	return record.Run{
		Attrs: record.Span{
			record.BotID: "work-bot", record.BotVersion: "v1", record.Trigger: "human", record.TaskKey: event,
			record.EventID: event, record.ExecutionStatus: "success", record.DataScope: "internal",
		},
		Start: at, End: at.Add(time.Minute),
	}
}

// emit은 실행을 정해진 trace id로 보낸다.
func emit(t *testing.T, srv *langfusetest.Server, runs ...record.Run) {
	t.Helper()
	ctx := context.Background()
	tp, err := otelrecord.NewProvider(ctx, otelrecord.ExportConfig{EndpointURL: srv.Traces(), ServiceName: "t", Environment: "local"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if _, err := otelrecord.Emit(ctx, tp.Tracer("t"), r, otelrecord.Options{StableIDs: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tp.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func runsFile(t *testing.T, runs ...record.Run) string {
	t.Helper()
	var b bytes.Buffer
	for _, r := range runs {
		if err := json.NewEncoder(&b).Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type result struct {
	code           int
	stdout, stderr string
}

func score(baseURL, stdin string, args ...string) result {
	var stdout, stderr bytes.Buffer
	client := &langfuse.Client{BaseURL: baseURL, PublicKey: "pk", SecretKey: "sk-비밀"}
	code := run(context.Background(), args, client, strings.NewReader(stdin), &stdout, &stderr)
	return result{code, stdout.String(), stderr.String()}
}

func TestScore_SendTwice(t *testing.T) {
	srv := langfusetest.New(t)
	r := testRun("Ev1", start)
	emit(t, srv, r)
	id := otelrecord.StableTraceID(r).String()
	in := strings.Join([]string{
		fmt.Sprintf(`{"trace_id":%q,"name":"finding_label","value":"missed","subject":"f1","evidence":"메모"}`, id),
		fmt.Sprintf(`{"trace_id":%q,"name":"finding_label","value":"duplicate","subject":"f2"}`, id),
		fmt.Sprintf(`{"trace_id":%q,"name":"judge_score","value":0.5}`, id),
		`{"run_id":"Ev1","name":"answer_resolved","evidence":"reaction/x","value":"true","at":"2026-12-25T00:00:00Z"}`,
	}, "\n")
	runs := runsFile(t, r)
	first, second := score(srv.URL, in, "-runs", runs), score(srv.URL, in, "-runs", runs)
	if first.code != 0 || second.code != 0 || first.stdout != second.stdout || strings.Count(first.stdout, "score_id=") != 4 {
		t.Fatalf("종료 코드 %d, %d\n%s%s%s", first.code, second.code, first.stdout, first.stderr, second.stderr)
	}
	got := srv.Scores()
	if len(got) != 4 {
		t.Fatalf("Score 수 = %d, 기대 4", len(got))
	}
	for _, s := range got {
		if s["traceId"] != id || s["timestamp"] != "2026-12-20T23:59:00Z" || s["environment"] != "local" {
			t.Errorf("Score = %v", s)
		}
		for k := range s {
			if !strings.Contains(" id traceId name value dataType timestamp environment ", " "+k+" ") {
				t.Errorf("보내지 않기로 한 항목 %q", k)
			}
		}
		if text := fmt.Sprint(s); strings.Contains(text, "메모") || strings.Contains(text, "f1") {
			t.Errorf("근거나 대상이 나감: %s", text)
		}
	}
}

func TestScore_ChangedVerdictReplaces(t *testing.T) {
	srv := langfusetest.New(t)
	r := testRun("Ev1", start)
	emit(t, srv, r)
	runs := runsFile(t, r)
	line := func(value, at string) string {
		return fmt.Sprintf(`{"run_id":"Ev1","name":"helpful_reaction","evidence":"e","value":%q,"at":%q}`, value, at)
	}
	// 늦은 판정이 파일의 앞에 있어도 늦은 것이 남는다.
	in := line("false", "2026-12-26T00:00:00Z") + "\n" + line("true", "2026-12-25T00:00:00Z")
	got := score(srv.URL, in, "-runs", runs)
	if got.code != 0 || !strings.Contains(got.stdout, "line=2 superseded_by=1") {
		t.Fatalf("종료 코드 = %d\n%s%s", got.code, got.stdout, got.stderr)
	}
	if s := srv.Scores(); len(s) != 1 || s[0]["value"] != 0.0 {
		t.Fatalf("Score = %v", s)
	}
	// 시각이 같으면 뒤의 줄이다. 다시 보내면 값만 바뀐다.
	in = line("false", "2026-12-27T00:00:00Z") + "\n" + line("true", "2026-12-27T00:00:00Z")
	if got := score(srv.URL, in, "-runs", runs); got.code != 0 {
		t.Fatal(got.stderr)
	}
	if s := srv.Scores(); len(s) != 1 || s[0]["value"] != 1.0 {
		t.Errorf("Score = %v", s)
	}
}

func TestScore_RejectsLines(t *testing.T) {
	srv := langfusetest.New(t)
	r := testRun("Ev1", start)
	emit(t, srv, r)
	id := otelrecord.StableTraceID(r).String()
	missing := strings.Repeat("ab", 16)
	cases := []struct{ line, want string }{
		{`{"trace_id":"` + id + `","name":"unknown_score","value":"faq"}`, `모르는 Score 이름 "unknown_score"`},
		{`{"trace_id":"` + id + `","name":"quiz_correct","value":"원문값"}`, "quiz_correct: 값은 true나 false"},
		{`{"trace_id":"` + id + `","name":"judge_score","value":"원문값"}`, "judge_score: 값은 수"},
		{`{"trace_id":"` + id + `","name":"finding_label","value":"원문값"}`, "finding_label: 값은 true_positive, "},
		{`{"trace_id":"` + id + `","name":"quiz_correct","value":null}`, "값이 없음"},
		{`{"trace_id":"` + id + `","name":"quiz_correct"}`, "값이 없음"},
		{`{"trace_id":"` + missing + `","name":"quiz_correct","value":true}`, "trace가 없음"},
		{`{"name":"quiz_correct","value":true}`, "trace_id나 run_id 하나"},
		{`{"trace_id":"` + id + `","run_id":"Ev1","name":"quiz_correct","value":true}`, "trace_id나 run_id 하나"},
		{`{"trace_id":"XYZ","name":"quiz_correct","value":true}`, "trace_id 형식"},
		{`{"run_id":"Ev9","name":"quiz_correct","value":true}`, "-runs에 없는 run_id"},
		{`{"trace_id":"` + id + `","name":"quiz_correct","value":true,"comment":"원문"}`, "comment"},
		{`{"trace_id":"` + id + `"} {}`, "한 줄에 JSON 하나"},
		{`{`, "JSON"},
	}
	var in []string
	for _, c := range cases {
		in = append(in, c.line)
	}
	in = append(in, "", `{"trace_id":"`+id+`","name":"quiz_correct","value":true}`)
	got := score(srv.URL, strings.Join(in, "\n"), "-runs", runsFile(t, r))
	if got.code != 1 {
		t.Errorf("종료 코드 = %d, 기대 1", got.code)
	}
	for i, c := range cases {
		found := false
		for l := range strings.Lines(got.stderr) {
			found = found || strings.HasPrefix(l, fmt.Sprintf("%d번째 줄: ", i+1)) && strings.Contains(l, c.want)
		}
		if !found {
			t.Errorf("%d번째 줄에 %q가 없음", i+1, c.want)
		}
	}
	if !strings.Contains(got.stderr, "보내지 못한 줄: 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14\n") {
		t.Errorf("남은 줄이 없음:\n%s", got.stderr)
	}
	if strings.Contains(got.stderr, "원문값") || strings.Contains(got.stderr, "비밀") {
		t.Errorf("값이나 키가 출력됨:\n%s", got.stderr)
	}
	if !strings.HasPrefix(got.stdout, "line=16 ") || len(srv.Scores()) != 1 {
		t.Errorf("stdout = %q, Score %d개", got.stdout, len(srv.Scores()))
	}
}

// failNth는 n번째 Score 요청만 status로 답한다.
func failNth(t *testing.T, target string, n, status int) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy, seen := httputil.NewSingleHostReverseProxy(u), 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if seen++; seen == n {
				w.WriteHeader(status)
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestScore_PartialFailure(t *testing.T) {
	r := testRun("Ev1", start)
	id := otelrecord.StableTraceID(r).String()
	var in string
	for _, name := range []string{"quiz_attempted", "quiz_correct", "issue_created"} {
		in += fmt.Sprintf("{\"trace_id\":%q,\"name\":%q,\"value\":true}\n", id, name)
	}
	for _, c := range []struct {
		name          string
		status, saved int
		left          string
	}{
		{"그 줄만 거부", http.StatusBadRequest, 2, "보내지 못한 줄: 2\n"},
		{"서버 오류면 멈춤", http.StatusInternalServerError, 1, "보내지 못한 줄: 2, 3\n"},
		{"인증 오류면 멈춤", http.StatusUnauthorized, 1, "보내지 못한 줄: 2, 3\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := langfusetest.New(t)
			emit(t, srv, r)
			got := score(failNth(t, srv.URL, 2, c.status), in)
			if got.code != 1 || !strings.Contains(got.stderr, c.left) || len(srv.Scores()) != c.saved {
				t.Errorf("종료 코드 %d, Score %d개\n%s", got.code, len(srv.Scores()), got.stderr)
			}
			if got := score(srv.URL, in); got.code != 0 || len(srv.Scores()) != 3 {
				t.Errorf("다시 보낸 종료 코드 %d, Score %d개\n%s", got.code, len(srv.Scores()), got.stderr)
			}
		})
	}
}

// 같은 이벤트를 다시 처리하면 늦게 끝난 실행의 판정이다.
func TestScore_LatestRunWins(t *testing.T) {
	srv := langfusetest.New(t)
	early, late := testRun("Ev1", start), testRun("Ev1", start.Add(time.Hour))
	emit(t, srv, early, late)
	got := score(srv.URL, `{"run_id":"Ev1","name":"answer_resolved","value":true}`, "-runs", runsFile(t, late, early))
	if want := "trace_id=" + otelrecord.StableTraceID(late).String(); got.code != 0 || !strings.Contains(got.stdout, want) {
		t.Errorf("종료 코드 = %d, stdout = %q, 기대 %s\n%s", got.code, got.stdout, want, got.stderr)
	}
}

// 메시지 하나로 여러 봇이 돌면 이벤트 id가 같다. 어느 봇의 실행인지 모르면 다른 봇의 trace에 붙일 수 있다.
func TestScore_SameEventOtherBot(t *testing.T) {
	srv := langfusetest.New(t)
	mine, other := testRun("Ev1", start), testRun("Ev1", start.Add(time.Hour))
	other.Attrs[record.BotID] = "other-bot"
	emit(t, srv, mine, other)
	runs, in := runsFile(t, mine, other, other), `{"run_id":"Ev1","name":"answer_resolved","value":true}`
	if got := score(srv.URL, in, "-runs", runs); got.code != 1 || !strings.Contains(got.stderr, "여러 봇의 실행") || len(srv.Scores()) != 0 {
		t.Errorf("종료 코드 = %d, Score %d개\n%s", got.code, len(srv.Scores()), got.stderr)
	}
	got := score(srv.URL, in, "-runs", runs, "-bot", "work-bot")
	if want := "trace_id=" + otelrecord.StableTraceID(mine).String(); got.code != 0 || !strings.Contains(got.stdout, want) {
		t.Errorf("종료 코드 = %d, stdout = %q, 기대 %s\n%s", got.code, got.stdout, want, got.stderr)
	}
}

func TestScore_Options(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "x.jsonl")
	if err := os.WriteFile(broken, []byte("{\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	line := `{"trace_id":"` + strings.Repeat("ab", 16) + `","name":"quiz_correct","value":true}`
	for name, r := range map[string]result{
		"모르는 옵션":        score("http://127.0.0.1:1", line, "-x"),
		"남는 인자":         score("http://127.0.0.1:1", line, "a.jsonl"),
		"실행 파일 없음":      score("http://127.0.0.1:1", line, "-runs", broken+"x"),
		"-runs 없는 -bot": score("http://127.0.0.1:1", line, "-bot", "work-bot"),
		"깨진 실행 파일":      score("http://127.0.0.1:1", line, "-runs", broken),
		"원격 평문 http":    score("http://langfuse.example", line),
		"주소 없음":         score("", line),
	} {
		if r.code != 2 || r.stderr == "" {
			t.Errorf("%s: 종료 코드 = %d, stderr = %q", name, r.code, r.stderr)
		}
	}
}
