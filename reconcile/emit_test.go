package reconcile

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/internal/fakelangfuse"
	"github.com/ai-workkit/bot-record/langfuse"
	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
)

// 세션, 버전, 환경, 비용은 대사가 세는 trace 수를 바꾸지 않는다.
func TestLangfuseTraces_IgnoresLangfuseAttributes(t *testing.T) {
	day, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	count := func(environment string, extra record.Span) map[string]int {
		srv := fakelangfuse.New(t)
		ctx := context.Background()
		tp, err := otelrecord.NewProvider(ctx, otelrecord.ExportConfig{EndpointURL: srv.Traces(), ServiceName: "t", Environment: environment})
		if err != nil {
			t.Fatal(err)
		}
		for i, bot := range []string{"review-bot", "review-bot", "work-bot"} {
			start := day.Start.Add(time.Duration(i) * time.Hour)
			r := record.Run{
				Attrs: record.Span{
					record.BotID: bot, record.BotVersion: "0.1.0", record.Trigger: "human", record.TaskKey: "T-1",
					record.ExecutionStatus: "success", record.DataScope: "internal",
				},
				Start: start, End: start.Add(time.Minute),
				Steps: []record.Step{{Name: "review", Start: start, End: start.Add(time.Second),
					Attrs: record.Span{record.ProviderName: "p", record.RequestModel: "m", record.CostUSD: 0.01}}},
			}
			maps.Copy(r.Attrs, extra)
			if _, err := otelrecord.Emit(ctx, tp.Tracer("t"), r, otelrecord.Options{}); err != nil {
				t.Fatal(err)
			}
		}
		if err := tp.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := LangfuseTraces{Client: &langfuse.Client{BaseURL: srv.URL, PublicKey: "pk", SecretKey: "sk"}}.CountTraces(ctx, day)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := map[string]int{"review-bot": 2, "work-bot": 1}
	if got := count("", nil); !maps.Equal(got, want) {
		t.Errorf("환경과 스레드가 없을 때 = %v, 기대 %v", got, want)
	}
	if got := count("local", record.Span{record.ChannelID: "C1", record.ThreadID: "1.1"}); !maps.Equal(got, want) {
		t.Errorf("환경과 스레드가 있을 때 = %v, 기대 %v", got, want)
	}
}
