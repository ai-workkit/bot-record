package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/internal/fakelangfuse"
	"github.com/ai-workkit/bot-record/langfuse"
	"github.com/ai-workkit/bot-record/record"
)

var past = time.Date(2026, 11, 3, 4, 5, 6, 789000000, time.UTC)

// line은 i시간 뒤에 시작한 실행 한 줄이다.
func line(t *testing.T, i int) string {
	t.Helper()
	start := past.Add(time.Duration(i) * time.Hour)
	b, err := json.Marshal(record.Run{
		Attrs: record.Span{
			record.BotID: "software-factory", record.BotVersion: "v1", record.Trigger: "human", record.TaskKey: fmt.Sprint(i),
			record.ExecutionStatus: "success", record.DataScope: "internal",
		},
		Start: start, End: start.Add(time.Minute),
		Steps: []record.Step{{Name: "agent", Start: start.Add(time.Second), End: start.Add(2 * time.Second)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func lines(t *testing.T, n int) string {
	var out []string
	for i := range n {
		out = append(out, line(t, i+1))
	}
	return strings.Join(out, "\n") + "\n"
}

type result struct {
	code           int
	stdout, stderr string
}

func batch(url, stdin string, args ...string) result {
	var stdout, stderr bytes.Buffer
	args = append([]string{"-endpoint", url, "-service", "t", "-batch"}, args...)
	code := run(context.Background(), args, sendTimeout, strings.NewReader(stdin), &stdout, &stderr)
	return result{code, stdout.String(), stderr.String()}
}

func traceCount(t *testing.T, srv *fakelangfuse.Server) int {
	t.Helper()
	c := &langfuse.Client{BaseURL: srv.URL, PublicKey: "pk", SecretKey: "sk"}
	counts, err := c.RootTraceCounts(context.Background(), past.AddDate(0, 0, -1), past.AddDate(0, 0, 30))
	if err != nil {
		t.Fatal(err)
	}
	return counts["software-factory"]
}

func TestBatch_SendTwice(t *testing.T) {
	srv := fakelangfuse.New(t)
	in := lines(t, 3)
	first := batch(srv.Traces(), in)
	second := batch(srv.Traces(), in)
	if first.code != 0 || second.code != 0 {
		t.Fatalf("종료 코드 %d, %d\n%s%s", first.code, second.code, first.stderr, second.stderr)
	}
	if first.stdout != second.stdout || strings.Count(first.stdout, "line=") != 3 || !strings.HasPrefix(first.stdout, "line=1 trace_id=") {
		t.Errorf("stdout이 다름:\n%s%s", first.stdout, second.stdout)
	}
	if srv.Received() != 12 {
		t.Fatalf("받은 span = %d, 기대 12", srv.Received())
	}
	if got := traceCount(t, srv); got != 3 {
		t.Errorf("trace 수 = %d, 기대 3", got)
	}
	if got := len(srv.Observations()); got != 6 {
		t.Errorf("observation 수 = %d, 기대 6", got)
	}
}

func TestBatch_KeepsPastTimes(t *testing.T) {
	srv := fakelangfuse.New(t)
	if r := batch(srv.Traces(), line(t, 0)); r.code != 0 {
		t.Fatal(r.stderr)
	}
	for _, o := range srv.Observations() {
		start, end := past, past.Add(time.Minute)
		if o.ParentID != "" {
			start, end = past.Add(time.Second), past.Add(2*time.Second)
		}
		if !o.StartTime.Equal(start) || !o.EndTime.Equal(end) {
			t.Errorf("시각 %v~%v, 기대 %v~%v", o.StartTime, o.EndTime, start, end)
		}
	}
}

// flaky는 n번째 요청을 저장까지 한 뒤 500으로 답한다. 보낸 쪽은 저장됐는지 알 수 없다.
func flaky(t *testing.T, target string, n int) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	seen := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		if seen != n {
			proxy.ServeHTTP(w, r)
			return
		}
		proxy.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/api/public/otel/v1/traces"
}

func TestBatch_ResumeAfterFailure(t *testing.T) {
	srv := fakelangfuse.New(t)
	endpoint := flaky(t, srv.URL, 3)
	in := lines(t, 5)
	first := batch(endpoint, in)
	if first.code != 1 {
		t.Fatalf("종료 코드 = %d, 기대 1\n%s", first.code, first.stderr)
	}
	if strings.Count(first.stdout, "line=") != 2 || !strings.Contains(first.stderr, "3번째 줄 송신 실패") || !strings.Contains(first.stderr, "-from 3") {
		t.Errorf("stdout:\n%sstderr:\n%s", first.stdout, first.stderr)
	}
	if srv.Received() != 6 {
		t.Errorf("송신 실패 뒤에도 계속 보냄: 받은 span %d, 기대 6", srv.Received())
	}
	second := batch(endpoint, in, "-from", "3")
	if second.code != 0 || strings.Count(second.stdout, "line=") != 3 || !strings.HasPrefix(second.stdout, "line=3 ") {
		t.Fatalf("종료 코드 = %d\n%s%s", second.code, second.stdout, second.stderr)
	}
	if got := traceCount(t, srv); got != 5 {
		t.Errorf("trace 수 = %d, 기대 5", got)
	}
	if got := len(srv.Observations()); got != 10 {
		t.Errorf("observation 수 = %d, 기대 10", got)
	}
}

// 단계가 많으면 span이 여러 요청으로 나뉜다. 앞 요청만 실패하면 ForceFlush는 성공으로 끝난다.
func TestBatch_FirstRequestFails(t *testing.T) {
	srv := fakelangfuse.New(t)
	r := record.Run{}
	if err := json.Unmarshal([]byte(line(t, 1)), &r); err != nil {
		t.Fatal(err)
	}
	for range 599 {
		r.Steps = append(r.Steps, r.Steps[0])
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	got := batch(flaky(t, srv.URL, 1), string(b))
	if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "1번째 줄 송신 실패") {
		t.Errorf("종료 코드 = %d\n%s%s", got.code, got.stdout, got.stderr)
	}
	if n := srv.Received(); n != 601 {
		t.Errorf("받은 span = %d, 기대 601", n)
	}
}

func TestBatch_ReportsBadLines(t *testing.T) {
	srv := fakelangfuse.New(t)
	invalid := strings.Replace(line(t, 2), `"bot.id":"software-factory",`, "", 1)
	twin := strings.Replace(line(t, 1), `"success"`, `"failure"`, 1)
	if invalid == line(t, 2) || twin == line(t, 1) {
		t.Fatal("입력을 바꾸지 못함")
	}
	in := strings.Join([]string{
		line(t, 1), "", invalid, "{", twin, line(t, 1), line(t, 3), `{"attrs":`, // 마지막 줄은 쓰다 끊긴 것
	}, "\n")
	r := batch(srv.Traces(), in)
	if r.code != 1 {
		t.Fatalf("종료 코드 = %d, 기대 1", r.code)
	}
	for _, want := range []string{"3번째 줄: 필수 속성 없음: bot.id", "4번째 줄: ", "5번째 줄: 1번째 줄과 같은 실행인데 내용이 다름", "8번째 줄: ", "보내지 못한 줄: 3, 4, 5, 8"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr에 %q 없음:\n%s", want, r.stderr)
		}
	}
	for _, want := range []string{"line=1 ", "line=6 ", "line=7 "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout에 %q 없음:\n%s", want, r.stdout)
		}
	}
	if got := traceCount(t, srv); got != 2 {
		t.Errorf("trace 수 = %d, 기대 2", got)
	}
	// 앞줄을 건너뛰어도 겹친 실행을 찾는다.
	if r := batch(srv.Traces(), in, "-from", "5"); !strings.Contains(r.stderr, "5번째 줄: 1번째 줄과 같은 실행인데 내용이 다름") || strings.Contains(r.stderr, "3번째 줄") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

func TestBatch_Options(t *testing.T) {
	srv := fakelangfuse.New(t)
	for name, args := range map[string][]string{
		"traceparent와 함께": {"-traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
		"0번째 줄부터":         {"-from", "0"},
		"입력보다 뒤":          {"-from", "3"},
	} {
		if r := batch(srv.Traces(), lines(t, 2), args...); r.code != 2 || r.stderr == "" {
			t.Errorf("%s: 종료 코드 = %d, stderr = %q", name, r.code, r.stderr)
		}
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"-endpoint", srv.Traces(), "-service", "t", "-from", "2"},
		sendTimeout, strings.NewReader(line(t, 1)), io.Discard, &stderr); code != 2 {
		t.Errorf("-batch 없는 -from의 종료 코드 = %d", code)
	}
	if srv.Received() != 0 {
		t.Errorf("받은 span = %d", srv.Received())
	}
	if r := batch(srv.Traces(), ""); r.code != 0 {
		t.Errorf("빈 입력의 종료 코드 = %d: %s", r.code, r.stderr)
	}
}
