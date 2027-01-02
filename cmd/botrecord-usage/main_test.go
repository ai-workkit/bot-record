package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "testdata/runs.jsonl"

func exec(stdin string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRun_Table(t *testing.T) {
	want := `period    bot               runs  not_success  input_tokens  output_tokens  tokens_unknown  cost_usd  cost_unknown
2026-W52  review-bot        2     1            17000         1000           0               0.0495    1
2026-W53  software-factory  1     0            -             -              1               -         1
total                       3     1            17000         1000           1               0.0495    2
`
	code, out, errOut := exec("", fixture)
	if code != 0 || out != want || errOut != "" {
		t.Errorf("code=%d stderr=%q\ngot:\n%s\nwant:\n%s", code, errOut, out, want)
	}
}

func TestRun_JSONAndRange(t *testing.T) {
	want := `{"by":"day","invalid_lines":0,"rows":[{"period":"2026-12-23","bot":"review-bot","runs":1,"not_success":1,"input_tokens":5000,"output_tokens":100,"tokens_unknown":0,"cost_usd":0,"cost_unknown":1}],"total":{"runs":1,"not_success":1,"input_tokens":5000,"output_tokens":100,"tokens_unknown":0,"cost_usd":0,"cost_unknown":1}}` + "\n"
	code, out, errOut := exec("", "-by", "day", "-since", "2026-12-22", "-until", "2026-12-23", "-json", fixture)
	if code != 0 || out != want || errOut != "" {
		t.Errorf("code=%d stderr=%q\ngot  %s\nwant %s", code, errOut, out, want)
	}
}

func TestRun_StdinAndSeveralFiles(t *testing.T) {
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	_, want, _ := exec("", fixture)
	if code, out, _ := exec(string(data)); code != 0 || out != want {
		t.Errorf("표준 입력: code=%d\n%s", code, out)
	}
	// 겹치는 파일을 함께 줘도 같은 실행은 한 번만 센다
	if code, out, _ := exec("", fixture, fixture); code != 0 || out != want {
		t.Errorf("두 파일: code=%d\n%s", code, out)
	}
}

func TestRun_InvalidLines(t *testing.T) {
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := os.WriteFile(path, append([]byte("{깨짐\n{\"attrs\":{}}\n"), data...), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := exec("", path)
	_, want, _ := exec("", fixture)
	if code != 1 || out != want {
		t.Errorf("code=%d\n%s", code, out)
	}
	for _, s := range []string{path + " 1번째 줄: ", path + " 2번째 줄: ", "합에서 빠진 줄 2개"} {
		if !strings.Contains(errOut, s) {
			t.Errorf("%q가 없음: %s", s, errOut)
		}
	}
	if _, out, _ := exec("", "-json", path); !strings.Contains(out, `"invalid_lines":2`) {
		t.Error(out)
	}
}

func TestRun_Usage(t *testing.T) {
	for _, args := range [][]string{
		{"-by", "month", fixture},
		{"-since", "12-21", fixture},
		{"-until", "2026-13-01", fixture},
		{"-since", "2026-12-22", "-until", "2026-12-21", fixture},
		{"-모름", fixture},
		{fixture, "없는파일.jsonl"},
	} {
		if code, out, errOut := exec("", args...); code != 2 || out != "" || errOut == "" {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("닫힘") }

func TestRun_WriteFailure(t *testing.T) {
	for _, args := range [][]string{{fixture}, {"-json", fixture}} {
		var errOut bytes.Buffer
		if code := run(args, strings.NewReader(""), brokenWriter{}, &errOut); code != 2 || !strings.Contains(errOut.String(), "출력 실패") {
			t.Errorf("%v: code=%d %s", args, code, errOut.String())
		}
	}
}
