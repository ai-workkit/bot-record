package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-approval/reqauth"
)

func copyTestdata(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir("testdata", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("testdata", path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRun(t *testing.T) {
	fixedNow := func() time.Time { return time.Date(2026, 12, 23, 0, 30, 0, 0, time.UTC) }
	tests := []struct {
		name     string
		prepare  func(t *testing.T, dir string)
		args     func(dir string) []string
		wantCode int
		wantOut  []string
	}{
		{
			name:     "정상",
			wantCode: 0,
			wantOut:  []string{"day=2026-12-22 ok=true problems=0\n"},
		},
		{
			name: "trace 1건 뺌",
			prepare: func(t *testing.T, dir string) {
				write(t, filepath.Join(dir, "traces.json"), `{"day":"2026-12-22","traces":{"review":4}}`)
			},
			wantCode: 1,
			wantOut:  []string{"ok=false problems=1", "mismatch bot=review calls=5 traces=4"},
		},
		{
			name: "호출 기록 폴더 없음",
			args: func(dir string) []string {
				return []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/nope", "-traces-file", dir + "/traces.json", "-day", "2026-12-22"}
			},
			wantCode: 1,
			wantOut:  []string{"error 호출 수 수집:"},
		},
		{
			name: "trace 파일 없음",
			args: func(dir string) []string {
				return []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/nope.json", "-day", "2026-12-22"}
			},
			wantCode: 1,
			wantOut:  []string{"error trace 수 수집:"},
		},
		{
			name: "기대 목록 깨짐",
			prepare: func(t *testing.T, dir string) {
				write(t, filepath.Join(dir, "expect.json"), `[{"bot":1}]`)
			},
			wantCode: 2,
		},
		{
			name: "기대 목록 모르는 필드",
			prepare: func(t *testing.T, dir string) {
				write(t, filepath.Join(dir, "expect.json"), `[{"bot":"a","min":1}]`)
			},
			wantCode: 2,
		},
		{
			name: "day 형식 오류",
			args: func(dir string) []string {
				return []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json", "-day", "2026/12/22"}
			},
			wantCode: 2,
		},
		{
			name: "필수 인자 없음",
			args: func(dir string) []string {
				return []string{"-expect", dir + "/expect.json"}
			},
			wantCode: 2,
		},
		{
			name: "등록 안 된 봇",
			prepare: func(t *testing.T, dir string) {
				f, err := os.OpenFile(filepath.Join(dir, "calls", "2026-12-22.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
				if err != nil {
					t.Fatal(err)
				}
				_, werr := f.WriteString(`{"bot_id":"shadow","trace_id":"` + strings.Repeat("a", 32) + `","at":"2026-12-22T09:00:00Z"}` + "\n")
				if err := errors.Join(werr, f.Close()); err != nil {
					t.Fatal(err)
				}
			},
			wantCode: 1,
			wantOut:  []string{"unknown bot=shadow"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := copyTestdata(t)
			if tt.prepare != nil {
				tt.prepare(t, dir)
			}
			args := []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json"}
			if tt.args != nil {
				args = tt.args(dir)
			}
			var stdout bytes.Buffer
			code := run(context.Background(), args, fixedNow, &stdout, io.Discard)
			if code != tt.wantCode {
				t.Fatalf("종료 코드 %d, want %d\n%s", code, tt.wantCode, stdout.String())
			}
			for _, w := range tt.wantOut {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("출력에 %q 없음:\n%s", w, stdout.String())
				}
			}
		})
	}
}

func TestRunDefaultDayIsYesterdayUTC(t *testing.T) {
	dir := copyTestdata(t)
	now := func() time.Time { return time.Date(2026, 12, 23, 0, 30, 0, 0, time.UTC) }
	var stdout bytes.Buffer
	code := run(context.Background(), []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json"}, now, &stdout, io.Discard)
	if code != 0 || !strings.HasPrefix(stdout.String(), "day=2026-12-22 ") {
		t.Fatalf("code %d, out %q", code, stdout.String())
	}
}

func TestRunJSON(t *testing.T) {
	dir := copyTestdata(t)
	write(t, filepath.Join(dir, "traces.json"), `{"day":"2026-12-22","traces":{"review":4}}`)
	var stdout bytes.Buffer
	code := run(context.Background(), []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json", "-day", "2026-12-22", "-json"}, time.Now, &stdout, io.Discard)
	if code != 1 {
		t.Fatalf("종료 코드 %d", code)
	}
	var got struct {
		Day      string `json:"day"`
		OK       bool   `json:"ok"`
		Problems []struct {
			Bot    string `json:"bot"`
			Kind   string `json:"kind"`
			Calls  int    `json:"calls"`
			Traces int    `json:"traces"`
		} `json:"problems"`
		Errors []string `json:"errors"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.OK || got.Day != "2026-12-22" || len(got.Problems) != 1 || got.Problems[0].Kind != "mismatch" || len(got.Errors) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestRunLangfuseOptions(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  map[string]string
	}{
		{"파일 인자와 함께 씀", []string{"-traces", "langfuse", "-traces-file", "x.json"}, map[string]string{"LANGFUSE_BASE_URL": "http://127.0.0.1:1", "LANGFUSE_PUBLIC_KEY": "a", "LANGFUSE_SECRET_KEY": "b"}},
		{"환경 변수 없음", []string{"-traces", "langfuse"}, nil},
		{"키 하나 없음", []string{"-traces", "langfuse"}, map[string]string{"LANGFUSE_BASE_URL": "http://127.0.0.1:1", "LANGFUSE_PUBLIC_KEY": "a"}},
		{"모르는 출처", []string{"-traces", "sqlite"}, nil},
		{"file인데 파일 없음", []string{"-traces", "file"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{"LANGFUSE_BASE_URL", "LANGFUSE_PUBLIC_KEY", "LANGFUSE_SECRET_KEY"} {
				t.Setenv(k, tt.env[k])
			}
			dir := copyTestdata(t)
			args := append([]string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-day", "2026-12-22"}, tt.args...)
			if code := run(context.Background(), args, time.Now, io.Discard, io.Discard); code != 2 {
				t.Fatalf("종료 코드 %d, want 2", code)
			}
		})
	}
}

func TestRunLangfuse(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		// review 호출 기록은 5건인데 Langfuse에는 4건만 있다.
		rows := make([]string, 0, 4)
		for _, id := range []string{"a", "b", "c", "d"} {
			rows = append(rows, `{"traceId":"`+id+`","traceName":"review","startTime":"2026-12-22T01:00:00.000Z"}`)
		}
		_, _ = w.Write([]byte(`{"data":[` + strings.Join(rows, ",") + `],"meta":{}}`))
	}))
	defer srv.Close()
	t.Setenv("LANGFUSE_BASE_URL", srv.URL)
	t.Setenv("LANGFUSE_PUBLIC_KEY", "pk")
	t.Setenv("LANGFUSE_SECRET_KEY", "sk")
	dir := copyTestdata(t)
	var stdout bytes.Buffer
	args := []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces", "langfuse", "-day", "2026-12-22"}
	code := run(context.Background(), args, time.Now, &stdout, io.Discard)
	if code != 1 || !strings.Contains(stdout.String(), "mismatch bot=review calls=5 traces=4") {
		t.Fatalf("code %d, out %q", code, stdout.String())
	}
	if !strings.Contains(gotQuery, "isRootObservation=true") {
		t.Errorf("쿼리 %q", gotQuery)
	}
}

func TestRunOntology(t *testing.T) {
	const (
		okOntology = `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":2}}`
		okProposed = `{"day":"2026-12-22","proposed":{"review":2}}`
	)
	tests := []struct {
		name     string
		ontology string // 비면 파일을 만들지 않음
		proposed string
		traces   string // 비면 testdata 그대로
		wantCode int
		wantOut  string // 출력 전체
	}{
		{"일치", okOntology, okProposed, "", 0,
			"day=2026-12-22 ok=true problems=0\n"},
		{"BotRun이 적음", `{"day":"2026-12-22","bot_runs":{"review":4},"proposals":{"review":2}}`, okProposed, "", 1,
			"day=2026-12-22 ok=false problems=1\nbot_run_mismatch bot=review records=5 objects=4 trace 5건, BotRun 4건\n"},
		{"Proposal이 많음", `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":3}}`, okProposed, "", 1,
			"day=2026-12-22 ok=false problems=1\nproposal_mismatch bot=review records=2 objects=3 proposed 사건 2건, Proposal 3건\n"},
		{"BotRun 수가 없는 봇", `{"day":"2026-12-22","bot_runs":{},"proposals":{"review":2}}`, okProposed, "", 1,
			"day=2026-12-22 ok=false problems=1\nbot_run_mismatch bot=review records=5 objects=- trace 5건, BotRun 수 없음\n"},
		{"호출 불일치와 함께", `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":2}}`, okProposed, `{"day":"2026-12-22","traces":{"review":4}}`, 1,
			"day=2026-12-22 ok=false problems=2\nmismatch bot=review calls=5 traces=4 호출 5건, 기록 4건\nbot_run_mismatch bot=review records=4 objects=5 trace 4건, BotRun 5건\n"},
		{"온톨로지 파일 없음", "", okProposed, "", 1,
			"day=2026-12-22 ok=false problems=2\nnot_compared bot= records=- objects=- BotRun 수가 없어 비교하지 못함\nnot_compared bot= records=- objects=- Proposal 수가 없어 비교하지 못함\nerror 온톨로지 수 수집: 온톨로지 수 파일 읽기: open DIR/ontology.json: no such file or directory\n"},
		{"proposed 날짜 다름", okOntology, `{"day":"2026-12-21","proposed":{"review":2}}`, "", 1,
			"day=2026-12-22 ok=false problems=1\nnot_compared bot= records=- objects=- proposed 사건 수가 없어 비교하지 못함\nerror proposed 사건 수 수집: proposed 사건 수 파일 DIR/proposed.json의 날짜 \"2026-12-21\"가 \"2026-12-22\"와 다름\n"},
		{"trace 파일 깨짐", okOntology, okProposed, `{`, 1,
			"day=2026-12-22 ok=false problems=2\nsilent bot=review calls=0 traces=0 수집 결과가 없음: 수집기가 멈췄는지 확인\nnot_compared bot= records=- objects=- trace 수가 없어 비교하지 못함\nerror trace 수 수집: trace 수 파일 DIR/traces.json: unexpected EOF\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := copyTestdata(t)
			for file, content := range map[string]string{"ontology.json": tt.ontology, "proposed.json": tt.proposed, "traces.json": tt.traces} {
				if content != "" {
					write(t, filepath.Join(dir, file), content)
				}
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), ontologyArgs(dir), time.Now, &stdout, &stderr)
			if code != tt.wantCode {
				t.Fatalf("종료 코드 %d, want %d\n%s%s", code, tt.wantCode, stdout.String(), stderr.String())
			}
			if got := strings.ReplaceAll(stdout.String(), dir, "DIR"); got != tt.wantOut {
				t.Errorf("출력\n%s기대\n%s", got, tt.wantOut)
			}
		})
	}
}

func ontologyArgs(dir string) []string {
	return []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json",
		"-ontology-file", dir + "/ontology.json", "-proposed-file", dir + "/proposed.json", "-day", "2026-12-22"}
}

// 한쪽만 주면 두 비교 가운데 하나가 빠진 채 정상으로 끝나므로 인자 오류로 본다.
func TestRunOntologyNeedsBothFiles(t *testing.T) {
	for _, flag := range []string{"-ontology-file", "-proposed-file"} {
		t.Run(flag, func(t *testing.T) {
			dir := copyTestdata(t)
			args := []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json", "-day", "2026-12-22", flag, dir + "/x.json"}
			var stderr bytes.Buffer
			if code := run(context.Background(), args, time.Now, io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), "함께") {
				t.Fatalf("종료 코드 %d, stderr %q", code, stderr.String())
			}
		})
	}
}

func TestRunOntologyJSON(t *testing.T) {
	dir := copyTestdata(t)
	write(t, filepath.Join(dir, "proposed.json"), `{"day":"2026-12-22","proposed":{}}`)
	tests := []struct{ name, ontology, want string }{
		{"일치", `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{}}`,
			`{"day":"2026-12-22","ok":true,"problems":[],"ontology_problems":[],"errors":[]}`},
		{"수가 없으면 null", `{"day":"2026-12-22","bot_runs":{},"proposals":{}}`,
			`{"day":"2026-12-22","ok":false,"problems":[],"ontology_problems":[{"bot":"review","kind":"bot_run_mismatch","records":5,"objects":null,"detail":"trace 5건, BotRun 수 없음"}],"errors":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			write(t, filepath.Join(dir, "ontology.json"), tt.ontology)
			var stdout bytes.Buffer
			run(context.Background(), append(ontologyArgs(dir), "-json"), time.Now, &stdout, io.Discard)
			if got := strings.TrimSpace(stdout.String()); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// 온톨로지 파일을 주지 않으면 출력이 전과 같다.
func TestRunWithoutOntologyKeepsOutput(t *testing.T) {
	dir := copyTestdata(t)
	write(t, filepath.Join(dir, "traces.json"), `{"day":"2026-12-22","traces":{"review":4}}`)
	args := []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json", "-day", "2026-12-22"}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{args, "day=2026-12-22 ok=false problems=1\nmismatch bot=review calls=5 traces=4 호출 5건, 기록 4건\n"},
		{append(args, "-json"), `{"day":"2026-12-22","ok":false,"problems":[{"bot":"review","kind":"mismatch","calls":5,"traces":4,"detail":"호출 5건, 기록 4건"}],"errors":[]}` + "\n"},
	} {
		var stdout bytes.Buffer
		if code := run(context.Background(), tt.args, time.Now, &stdout, io.Discard); code != 1 || stdout.String() != tt.want {
			t.Errorf("code %d\ngot  %swant %s", code, stdout.String(), tt.want)
		}
	}
}

const ontologyTestKey = "0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a"

func ontologyAPIArgs(dir, url string) []string {
	return []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json",
		"-ontology-url", url, "-ontology-key-file", dir + "/key", "-proposed-file", dir + "/proposed.json", "-day", "2026-12-22"}
}

// 온톨로지에 물어도 파일로 받을 때와 출력이 같다. 대사하지 못한 것은 불일치와 다른 종류로 나온다.
func TestRunOntologyAPI(t *testing.T) {
	const okBody = `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":2}}`
	const notCompared = "day=2026-12-22 ok=false problems=2\nnot_compared bot= records=- objects=- BotRun 수가 없어 비교하지 못함\nnot_compared bot= records=- objects=- Proposal 수가 없어 비교하지 못함\nerror 온톨로지 수 수집: "
	key, err := reqauth.ParseKey(ontologyTestKey)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		status   int
		body     string
		wantCode int
		wantOut  string
	}{
		{"일치", 200, okBody, 0, "day=2026-12-22 ok=true problems=0\n"},
		{"BotRun이 적음", 200, `{"day":"2026-12-22","bot_runs":{"review":4},"proposals":{"review":2}}`, 1,
			"day=2026-12-22 ok=false problems=1\nbot_run_mismatch bot=review records=5 objects=4 trace 5건, BotRun 4건\n"},
		{"셀 수 없는 날", 409, `{"code":"day_not_countable"}`, 1,
			notCompared + "온톨로지 응답 409 day_not_countable: 끝나지 않은 날이거나 보관 기간이 지난 날\n"},
		{"다른 날짜", 200, `{"day":"2026-12-21","bot_runs":{"review":5},"proposals":{"review":2}}`, 1,
			notCompared + "온톨로지 응답 /v1/daily-counts의 날짜 \"2026-12-21\"가 \"2026-12-22\"와 다름\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if caller, err := reqauth.Verify(map[string][]reqauth.Key{"bot-record": {key}}, r, nil, time.Now()); err != nil {
					t.Errorf("서명 %q: %v", caller, err)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			dir := copyTestdata(t)
			write(t, dir+"/key", ontologyTestKey+"\n")
			write(t, dir+"/proposed.json", `{"day":"2026-12-22","proposed":{"review":2}}`)
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), ontologyAPIArgs(dir, srv.URL), time.Now, &stdout, &stderr)
			if code != tt.wantCode || stdout.String() != tt.wantOut {
				t.Errorf("종료 코드 %d, 출력\n%s%s기대 %d\n%s", code, stdout.String(), stderr.String(), tt.wantCode, tt.wantOut)
			}
		})
	}
}

func TestRunOntologyAPIOptions(t *testing.T) {
	const url = "http://127.0.0.1:1"
	tests := []struct {
		name, key string // key가 비면 파일을 만들지 않음
		args      func(dir string) []string
		want      string
	}{
		{"파일과 함께 씀", ontologyTestKey, func(d string) []string { return append(ontologyAPIArgs(d, url), "-ontology-file", d+"/o.json") }, "함께 쓸 수 없음"},
		{"파일과 키 파일을 함께 씀", ontologyTestKey, func(d string) []string {
			return append(ontologyAPIArgs(d, ""), "-ontology-file", d+"/o.json")
		}, "함께 쓸 수 없음"},
		{"키 파일을 안 줌", ontologyTestKey, func(d string) []string { return append(ontologyAPIArgs(d, url), "-ontology-key-file", "") }, "함께 줘야 함"},
		{"주소를 안 줌", ontologyTestKey, func(d string) []string { return ontologyAPIArgs(d, "") }, "함께 줘야 함"},
		{"proposed 파일을 안 줌", ontologyTestKey, func(d string) []string { return append(ontologyAPIArgs(d, url), "-proposed-file", "") }, "함께 줘야 함"},
		{"평문 원격 주소", ontologyTestKey, func(d string) []string { return ontologyAPIArgs(d, "http://ontology.example") }, "루프백"},
		{"키 파일 없음", "", func(d string) []string { return ontologyAPIArgs(d, url) }, "no such file"},
		{"키가 짧음", ontologyTestKey[:62], func(d string) []string { return ontologyAPIArgs(d, url) }, "64자"},
		{"경로 자리에 키를 씀", "", func(d string) []string {
			return append(ontologyAPIArgs(d, url), "-ontology-key-file", ontologyTestKey)
		}, "no such file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := copyTestdata(t)
			if tt.key != "" {
				write(t, dir+"/key", tt.key)
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), tt.args(dir), time.Now, &stdout, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("종료 코드 %d, stderr %q", code, stderr.String())
			}
			if out := stdout.String() + stderr.String(); strings.Contains(out, ontologyTestKey[:16]) {
				t.Errorf("키가 보임: %s", out)
			}
		})
	}
}
