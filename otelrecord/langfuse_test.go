package otelrecord

import (
	"context"
	"math"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/ai-workkit/bot-record/record"
)

// printf 'C1\0001700000001.000100' | shasum -a 256 의 앞 32자
const wantSession = "894b56b7399ea5982cb883c132593bee"

func TestEmit_Version(t *testing.T) {
	sr, tr := newTracer()
	mustEmit(t, context.Background(), tr, validRun())
	if n := len(sr.Ended()); n != 3 {
		t.Fatalf("span 수 = %d", n)
	}
	for _, s := range sr.Ended() {
		wantAttr(t, s, "langfuse.version", attribute.StringValue("0.1.0"))
	}
}

func TestEmit_Session(t *testing.T) {
	cases := []struct {
		name  string
		attrs record.Span
		want  string
	}{
		{"방과 스레드", record.Span{record.ChannelID: "C1", record.ThreadID: "1700000001.000100"}, wantSession},
		{"스레드 없음", record.Span{record.ChannelID: "C1"}, ""},
		{"빈 스레드", record.Span{record.ChannelID: "C1", record.ThreadID: ""}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sr, tr := newTracer()
			r := validRun()
			for k, v := range c.attrs {
				r.Attrs[k] = v
			}
			mustEmit(t, context.Background(), tr, r)
			for _, s := range sr.Ended() {
				if c.want == "" {
					noAttr(t, s, "langfuse.session.id")
				} else {
					wantAttr(t, s, "langfuse.session.id", attribute.StringValue(c.want))
				}
			}
		})
	}
}

// Slack의 스레드 id는 방 안에서만 겹치지 않는다.
func TestSessionID_ChannelMatters(t *testing.T) {
	a, b := sessionID("C1", "1700000001.000100"), sessionID("C2", "1700000001.000100")
	if a == b {
		t.Errorf("다른 방의 같은 스레드 id가 한 세션이 됨: %s", a)
	}
	if sessionID("C1", "2") == sessionID("C", "12") {
		t.Error("방과 스레드의 경계가 없음")
	}
}

func TestEmit_Cost(t *testing.T) {
	const key = "langfuse.observation.cost_details"
	cases := []struct {
		name string
		cost any
		want string
	}{
		{"실수", 0.0123, `{"total":0.0123}`},
		{"int64", int64(2), `{"total":2}`},
		{"int", 3, `{"total":3}`},
		{"카드번호로 가려지는 소수", 0.5542320000000001, `{"total":0.554232}`},
		{"0", 0.0, `{"total":0}`},
		{"없음", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sr, tr := newTracer()
			r := validRun()
			if c.cost != nil {
				r.Attrs[record.CostUSD] = c.cost
				r.Steps[1].Attrs[record.CostUSD] = c.cost
			}
			mustEmit(t, context.Background(), tr, r)
			model := byName(t, sr, "chat m")
			if c.want == "" {
				noAttr(t, model, key)
			} else {
				wantAttr(t, model, key, attribute.StringValue(c.want))
			}
			// 루트의 비용은 단계의 합이라 함께 보내면 두 번 더해진다.
			noAttr(t, byName(t, sr, "invoke_agent review-bot"), key)
			noAttr(t, byName(t, sr, "execute_tool read_file"), key)
		})
	}
	t.Run("JSON으로 적을 수 없는 값", func(t *testing.T) {
		sr, tr := newTracer()
		r := validRun()
		r.Steps[1].Attrs[record.CostUSD] = math.Inf(1)
		if _, err := Emit(context.Background(), tr, r, Options{}); err == nil {
			t.Error("오류를 기대함")
		}
		if len(sr.Started()) != 0 {
			t.Errorf("시작한 span = %d", len(sr.Started()))
		}
	})
}

func TestEmit_NoUserID(t *testing.T) {
	sr, tr := newTracer()
	r := validRun()
	r.Attrs[record.OnBehalfOf] = "U123"
	mustEmit(t, context.Background(), tr, r)
	for _, s := range sr.Ended() {
		for _, k := range []string{"langfuse.user.id", "user.id", "user.name"} {
			noAttr(t, s, k)
		}
	}
}

func resourceAttrs(t *testing.T, env string) map[string]string {
	t.Helper()
	var got []*commonpb.KeyValue
	c := newCollector(t, &coltracepb.ExportTraceServiceResponse{})
	tp, err := NewProvider(context.Background(), ExportConfig{EndpointURL: c.url, ServiceName: "t", Environment: env})
	if err != nil {
		t.Fatal(err)
	}
	mustEmit(t, context.Background(), tp.Tracer("test"), validRun())
	if err := tp.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	got = c.resource
	out := map[string]string{}
	for _, kv := range got {
		out[kv.Key] = kv.Value.GetStringValue()
	}
	return out
}

func TestNewProvider_Environment(t *testing.T) {
	if got := resourceAttrs(t, "local"); got["langfuse.environment"] != "local" || got["service.name"] != "t" {
		t.Errorf("리소스 속성 = %v", got)
	}
	if got := resourceAttrs(t, ""); len(got) != 1 || got["service.name"] != "t" {
		t.Errorf("환경을 정하지 않은 리소스 속성 = %v", got)
	}
}

// Langfuse는 형식이 틀린 환경 이름을 오류 없이 default로 바꾸거나 앞부분을 잘라 저장한다.
func TestNewProvider_RejectsEnvironment(t *testing.T) {
	for _, env := range []string{"Prod", "a b", "langfuse-x", "한글", "a.b", "a234567890123456789012345678901234567890x"} {
		tp, err := NewProvider(context.Background(), ExportConfig{EndpointURL: "http://127.0.0.1:1/v1/traces", ServiceName: "t", Environment: env})
		if err == nil {
			t.Errorf("%q를 통과시킴", env)
			shutdown(t, tp)
		}
	}
}

func shutdown(t *testing.T, tp *sdktrace.TracerProvider) {
	t.Helper()
	if err := tp.Shutdown(context.Background()); err != nil {
		t.Error(err)
	}
}
