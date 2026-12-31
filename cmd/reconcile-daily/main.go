// reconcile-daily는 하루 단위 대사를 돌린다. 봇 호출 기록과 trace 수를 맞춰 보고,
// 온톨로지 쪽 수를 받으면 BotRun 수와 Proposal 수도 맞춰 본다.
// 문제나 수집 오류가 있으면 종료 코드 1, 인자나 기대 목록이 틀리면 2를 돌려준다.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/ai-workkit/bot-approval/reqauth"
	"github.com/ai-workkit/bot-record/langfuse"
	"github.com/ai-workkit/bot-record/reconcile"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], time.Now, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, now func() time.Time, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reconcile-daily", flag.ContinueOnError)
	fs.SetOutput(stderr)
	expectPath := fs.String("expect", "", "기대 봇 목록 JSON 파일")
	callsDir := fs.String("calls-dir", "", "호출 기록 폴더")
	tracesSrc := fs.String("traces", "file", "trace 수 출처: file 또는 langfuse(LANGFUSE_BASE_URL, LANGFUSE_PUBLIC_KEY, LANGFUSE_SECRET_KEY 환경 변수)")
	tracesFile := fs.String("traces-file", "", "trace 수 JSON 파일(-traces file일 때)")
	ontologyFile := fs.String("ontology-file", "", "온톨로지 BotRun·Proposal 수 JSON 파일(proposed 사건 수와 함께)")
	ontologyURL := fs.String("ontology-url", "", "BotRun·Proposal 수를 물을 온톨로지 API 주소. -ontology-file 대신 씀(-ontology-key-file, proposed 사건 수와 함께)")
	ontologyKey := fs.String("ontology-key-file", "", "온톨로지가 아는 bot-record의 요청 서명 키(16진 64자)를 적은 파일")
	proposedSrc := fs.String("proposed", "file", "proposed 사건 수 출처: file 또는 langfuse(-traces langfuse와 같은 환경 변수, -langfuse-keep-days와 함께)")
	keepDays := fs.Int("langfuse-keep-days", 0, "Langfuse가 기록을 지우지 않고 두는 날 수(-proposed langfuse일 때)")
	proposedFile := fs.String("proposed-file", "", "proposed 사건 수 JSON 파일(-proposed file일 때, -ontology-file이나 -ontology-url과 함께)")
	dayArg := fs.String("day", "", "대사할 UTC 날짜 YYYY-MM-DD(기본: 어제)")
	asJSON := fs.Bool("json", false, "JSON으로 출력")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *expectPath == "" || *callsDir == "" {
		return usageError(stderr, "-expect, -calls-dir가 필요함")
	}
	objects, err := ontologySource(*ontologyFile, *ontologyURL, *ontologyKey)
	if err != nil {
		return usageError(stderr, err)
	}
	started := now()
	proposed, err := proposedSource(*proposedSrc, *proposedFile, *keepDays, now)
	if err != nil {
		return usageError(stderr, err)
	}
	if (objects == nil) != (proposed == nil) {
		return usageError(stderr, "-proposed-file이나 -proposed langfuse는 -ontology-file이나 -ontology-url과 함께 줘야 함")
	}
	traces, err := tracesSource(*tracesSrc, *tracesFile)
	if err != nil {
		return usageError(stderr, err)
	}
	if *dayArg == "" {
		*dayArg = started.UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	}
	day, err := reconcile.ParseDay(*dayArg)
	if err != nil {
		return usageError(stderr, err)
	}
	expect, err := readExpect(*expectPath)
	if err != nil {
		return usageError(stderr, err)
	}

	calls := reconcile.CallLog{Dir: *callsDir}
	var report reconcile.Report
	var errs []error
	if objects == nil {
		report, errs = reconcile.Collect(ctx, day, expect, calls, traces)
	} else {
		report, errs = reconcile.CollectOntology(ctx, day, expect, calls, traces, proposed, objects)
		if *proposedSrc == "langfuse" { // 파일은 언제 센 수인지 모른다
			report.Ontology = reconcile.HoldOpenProposals(report.Ontology, day, started)
		}
	}
	if *asJSON {
		err = writeJSON(stdout, report, errs)
	} else {
		err = writeText(stdout, report, errs)
	}
	if err != nil {
		return usageError(stderr, err)
	}
	if !report.OK() || len(errs) > 0 {
		return 1
	}
	return 0
}

func tracesSource(src, file string) (reconcile.TraceCounter, error) {
	switch src {
	case "file":
		if file == "" {
			return nil, errors.New("-traces file에는 -traces-file이 필요함")
		}
		return reconcile.FileTraces{Path: file}, nil
	case "langfuse":
		if file != "" {
			return nil, errors.New("-traces langfuse와 -traces-file은 함께 쓸 수 없음")
		}
		c, err := langfuseClient("-traces")
		if err != nil {
			return nil, err
		}
		return reconcile.LangfuseTraces{Client: c}, nil
	default:
		return nil, fmt.Errorf("-traces는 file 또는 langfuse여야 함: %q", src)
	}
}

// proposedSource는 proposed 사건 수의 출처를 고른다. 주지 않았으면 nil이다.
func proposedSource(src, file string, keepDays int, now func() time.Time) (reconcile.ProposedCounter, error) {
	switch {
	case src == "file" && keepDays != 0:
		return nil, errors.New("-langfuse-keep-days는 -proposed langfuse에만 씀")
	case src == "file" && file == "":
		return nil, nil
	case src == "file":
		return reconcile.FileProposed{Path: file}, nil
	case src != "langfuse":
		return nil, fmt.Errorf("-proposed는 file 또는 langfuse여야 함: %q", src)
	case file != "":
		return nil, errors.New("-proposed langfuse와 -proposed-file은 함께 쓸 수 없음")
	case keepDays <= 0:
		return nil, errors.New("-proposed langfuse에는 1 이상의 -langfuse-keep-days가 필요함: 지워진 날을 0건으로 세지 않기 위함")
	}
	c, err := langfuseClient("-proposed")
	if err != nil {
		return nil, err
	}
	return reconcile.LangfuseProposed{Client: c, KeepDays: keepDays, Now: now}, nil
}

func langfuseClient(option string) (*langfuse.Client, error) {
	c := &langfuse.Client{
		BaseURL:   os.Getenv("LANGFUSE_BASE_URL"),
		PublicKey: os.Getenv("LANGFUSE_PUBLIC_KEY"),
		SecretKey: os.Getenv("LANGFUSE_SECRET_KEY"),
	}
	if c.BaseURL == "" || c.PublicKey == "" || c.SecretKey == "" {
		return nil, fmt.Errorf("%s langfuse에는 LANGFUSE_BASE_URL, LANGFUSE_PUBLIC_KEY, LANGFUSE_SECRET_KEY 환경 변수가 필요함", option)
	}
	return c, nil
}

// ontologySource는 온톨로지 수의 출처를 고른다. 온톨로지 대사를 하지 않으면 nil이다.
func ontologySource(file, url, keyFile string) (reconcile.OntologyCounter, error) {
	switch {
	case file != "" && (url != "" || keyFile != ""):
		return nil, errors.New("-ontology-file은 -ontology-url, -ontology-key-file과 함께 쓸 수 없음")
	case file != "":
		return reconcile.FileOntology{Path: file}, nil
	case url == "" && keyFile == "":
		return nil, nil
	case url == "" || keyFile == "":
		return nil, errors.New("-ontology-url과 -ontology-key-file은 함께 줘야 함")
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		// 경로 자리에 키를 적었을 수 있어 오류에서 경로를 뺀다.
		if pe, ok := errors.AsType[*os.PathError](err); ok {
			err = pe.Err
		}
		return nil, fmt.Errorf("-ontology-key-file 읽기: %w", err)
	}
	key, err := reqauth.ParseKey(string(raw))
	if err != nil {
		return nil, fmt.Errorf("-ontology-key-file: %w", err)
	}
	api, err := reconcile.NewOntologyAPI(url, key)
	if err != nil {
		return nil, fmt.Errorf("-ontology-url: %w", err)
	}
	return api, nil
}

// usageError는 stderr에 원인을 적고 인자·입력 오류 종료 코드를 돌려준다. 진단 출력이 막혀도 할 수 있는 일이 없어 쓰기 오류는 버린다.
func usageError(stderr io.Writer, msg any) int {
	_, _ = fmt.Fprintln(stderr, msg)
	return 2
}

func readExpect(path string) ([]reconcile.Expectation, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("기대 목록 읽기: %w", err)
	}
	var expect []reconcile.Expectation
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&expect); err != nil {
		return nil, fmt.Errorf("기대 목록 %s: %w", path, err)
	}
	return expect, nil
}

func writeText(w io.Writer, r reconcile.Report, errs []error) error {
	if _, err := fmt.Fprintf(w, "day=%s ok=%t problems=%d\n", r.Day, r.OK() && len(errs) == 0, len(r.Problems)+len(r.Ontology)); err != nil {
		return err
	}
	for _, p := range r.Problems {
		if _, err := fmt.Fprintf(w, "%s bot=%s calls=%d traces=%d %s\n", p.Kind, p.Bot, p.Calls, p.Traces, p.Detail); err != nil {
			return err
		}
	}
	for _, p := range r.Ontology {
		if _, err := fmt.Fprintf(w, "%s bot=%s records=%s objects=%s %s\n", p.Kind, p.Bot, countOrDash(p.Records), countOrDash(p.Objects), p.Detail); err != nil {
			return err
		}
	}
	for _, e := range errs {
		if _, err := fmt.Fprintf(w, "error %s\n", e); err != nil {
			return err
		}
	}
	return nil
}

// countOrDash는 수가 없는 봇을 0과 구분해 적는다.
func countOrDash(n *int) string {
	if n == nil {
		return "-"
	}
	return strconv.Itoa(*n)
}

func writeJSON(w io.Writer, r reconcile.Report, errs []error) error {
	out := struct {
		Day      string              `json:"day"`
		OK       bool                `json:"ok"`
		Problems []reconcile.Problem `json:"problems"`
		// 온톨로지 대사를 하지 않았으면 필드가 없고, 했는데 문제가 없으면 빈 배열이다.
		Ontology []reconcile.OntologyProblem `json:"ontology_problems,omitzero"`
		Errors   []string                    `json:"errors"`
	}{
		Day:      r.Day,
		OK:       r.OK() && len(errs) == 0,
		Problems: append([]reconcile.Problem{}, r.Problems...),
		Ontology: r.Ontology,
		Errors:   make([]string, 0, len(errs)),
	}
	for _, e := range errs {
		out.Errors = append(out.Errors, e.Error())
	}
	return json.NewEncoder(w).Encode(out)
}
