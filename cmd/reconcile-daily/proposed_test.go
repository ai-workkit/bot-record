package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/langfuse/langfusetest"
	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
)

// intake는 게이트가 접수한 제안 하나다. by나 recorded가 비면 그 속성을 남기지 않는다.
type intake struct{ at, by, recorded string }

// gate는 bot-approval과 같은 속성으로 접수와 서명을 남긴다.
func gate(t *testing.T, srv *langfusetest.Server, intakes ...intake) {
	t.Helper()
	ctx := context.Background()
	tp, err := otelrecord.NewProvider(ctx, otelrecord.ExportConfig{EndpointURL: srv.Traces(), Headers: map[string]string{}, ServiceName: "bot-approval"})
	if err != nil {
		t.Fatal(err)
	}
	for i, in := range intakes {
		at, err := time.Parse(time.RFC3339, in.at)
		if err != nil {
			t.Fatal(err)
		}
		parent, err := otelrecord.ContextWithTraceParent(ctx, fmt.Sprintf("00-%032x-%016x-01", i+1, 1))
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range []string{"proposed", "signed"} {
			attrs := record.Span{
				record.BotID: "bot-approval", record.BotVersion: "v1", record.TaskKey: fmt.Sprintf("p-%d", i), record.DataScope: "internal",
				record.OnBehalfOf: "person:1", record.Trigger: "bot", record.ExecutionStatus: "success", "bot.event": event,
			}
			if event == "proposed" && in.by != "" {
				attrs[record.RequestedBy] = in.by
			}
			if event == "proposed" && in.recorded != "" {
				attrs[record.ProposalRecordedAt] = in.recorded
			}
			if _, err := otelrecord.Emit(parent, tp.Tracer("test"), record.Run{Attrs: attrs, Start: at, End: at}, otelrecord.Options{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tp.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func langfuseEnv(t *testing.T, url string) {
	t.Helper()
	t.Setenv("LANGFUSE_BASE_URL", url)
	t.Setenv("LANGFUSE_PUBLIC_KEY", "pk")
	t.Setenv("LANGFUSE_SECRET_KEY", "sk")
}

// proposed 파일 없이 Langfuse에서 세어 대사한다.
func TestRunProposedLangfuse(t *testing.T) {
	first := intake{"2026-12-22T09:00:01Z", "bot:review", "2026-12-22T09:00:00Z"}
	late := intake{"2026-12-23T00:00:05Z", "bot:review", "2026-12-22T23:59:58Z"} // 자정을 넘겨 접수
	next := intake{"2026-12-23T00:00:06Z", "bot:review", "2026-12-23T00:00:00Z"} // 다음 날의 제안
	const (
		settled = "2026-12-24T03:00:00Z"
		noCount = "day=2026-12-22 ok=false problems=1\nnot_compared bot= records=- objects=- proposed 사건 수가 없어 비교하지 못함\nerror proposed 사건 수 수집: "
	)
	tests := []struct {
		name, now string
		intakes   []intake
		wantCode  int
		wantOut   string
	}{
		{"일치", settled, []intake{first, late, next}, 0, "day=2026-12-22 ok=true problems=0\n"},
		{"접수가 끝난 날에 모자람", settled, []intake{first, next}, 1,
			"day=2026-12-22 ok=false problems=1\nproposal_mismatch bot=review records=1 objects=2 proposed 사건 1건, Proposal 2건\n"},
		{"더 접수될 수 있는 날에 모자람", "2026-12-23T03:00:00Z", []intake{first, next}, 1,
			"day=2026-12-22 ok=false problems=1\nnot_compared bot=review records=1 objects=2 proposed 사건 1건, Proposal 2건. 기한이 남은 제안이 더 접수될 수 있음, 2026-12-24T00:05:00Z 뒤에 다시 대사\n"},
		{"더 접수될 수 있어도 이미 다 접수됨", "2026-12-23T03:00:00Z", []intake{first, late}, 0, "day=2026-12-22 ok=true problems=0\n"},
		{"옛 게이트의 기록이 섞임", settled, []intake{first, late, {at: "2026-12-22T10:00:00Z"}}, 1,
			noCount + "trace 00000000000000000000000000000003의 proposed 기록 SPAN에 읽을 수 있는 bot.proposal_recorded_at가 없음\n"},
		{"보관 기간이 지남", "2027-03-22T00:00:00Z", []intake{first, late}, 1, noCount + "보관 기간 90일이 지나 2026-12-22의 기록이 지워졌을 수 있음\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := langfusetest.New(t)
			gate(t, srv, tt.intakes...)
			langfuseEnv(t, srv.URL)
			dir := copyTestdata(t)
			write(t, dir+"/ontology.json", `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":2}}`)
			now, err := time.Parse(time.RFC3339, tt.now)
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), proposedArgs(dir), func() time.Time { return now }, &stdout, &stderr)
			got := stdout.String()
			for _, o := range srv.Observations() {
				got = strings.ReplaceAll(got, o.ID, "SPAN")
			}
			if code != tt.wantCode || got != tt.wantOut {
				t.Errorf("종료 코드 %d, 출력\n%s%s기대 %d\n%s", code, got, stderr.String(), tt.wantCode, tt.wantOut)
			}
		})
	}
}

func proposedArgs(dir string) []string {
	return []string{"-expect", dir + "/expect.json", "-calls-dir", dir + "/calls", "-traces-file", dir + "/traces.json", "-day", "2026-12-22",
		"-ontology-file", dir + "/ontology.json", "-proposed", "langfuse", "-langfuse-keep-days", "90"}
}

func TestRunProposedLangfuseOptions(t *testing.T) {
	tests := []struct {
		name string
		env  string // LANGFUSE_BASE_URL
		args []string
		want string
	}{
		{"온톨로지 없음", "http://127.0.0.1:1", []string{"-ontology-file", ""}, "함께 줘야 함"},
		{"파일과 함께", "http://127.0.0.1:1", []string{"-proposed-file", "x.json"}, "함께 쓸 수 없음"},
		{"보관 일수 없음", "http://127.0.0.1:1", []string{"-langfuse-keep-days", "0"}, "-langfuse-keep-days"},
		{"파일에 보관 일수", "http://127.0.0.1:1", []string{"-proposed", "file", "-proposed-file", "x.json"}, "-proposed langfuse에만"},
		{"환경 변수 없음", "", nil, "LANGFUSE_BASE_URL"},
		{"모르는 출처", "http://127.0.0.1:1", []string{"-proposed", "api"}, "file 또는 langfuse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			langfuseEnv(t, tt.env)
			var stderr bytes.Buffer
			code := run(context.Background(), append(proposedArgs(copyTestdata(t)), tt.args...), time.Now, io.Discard, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tt.want) || strings.Contains(stderr.String(), "Usage") {
				t.Errorf("종료 코드 %d, stderr %q", code, stderr.String())
			}
		})
	}
}
