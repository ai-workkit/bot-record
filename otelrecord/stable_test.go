package otelrecord

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/ai-workkit/bot-record/record"
)

// python3 -c "import hashlib; print(hashlib.sha256(b'review-bot\0o/r\0PROJ-1\0Ev01\0'+b'1797897600000000000').hexdigest()[:32])"
const wantStable = "bac477c2dd106aced0f8b1635eb06cdb"

func stableRun() record.Run {
	r := validRun()
	r.Attrs[record.Repository] = "o/r"
	r.Attrs[record.EventID] = "Ev01"
	return r
}

func TestStableTraceID(t *testing.T) {
	if got := StableTraceID(stableRun()).String(); got != wantStable {
		t.Errorf("trace id = %s, 기대 %s", got, wantStable)
	}
	same := map[string]func(*record.Run){
		"끝 시각":     func(r *record.Run) { r.End = r.End.Add(time.Second) },
		"나중에 붙은 값": func(r *record.Run) { r.Attrs[record.MergeSHA] = "abc" },
		"봇 버전":     func(r *record.Run) { r.Attrs[record.BotVersion] = "9" },
		"단계":       func(r *record.Run) { r.Steps = nil },
		"시간대 표기":   func(r *record.Run) { r.Start = r.Start.In(time.FixedZone("KST", 9*3600)) },
	}
	for name, mutate := range same {
		r := stableRun()
		mutate(&r)
		if got := StableTraceID(r).String(); got != wantStable {
			t.Errorf("%s이 바뀌자 trace id가 바뀜: %s", name, got)
		}
	}
	other := map[string]func(*record.Run){
		"봇":     func(r *record.Run) { r.Attrs[record.BotID] = "work-bot" },
		"저장소":   func(r *record.Run) { r.Attrs[record.Repository] = "o/x" },
		"일":     func(r *record.Run) { r.Attrs[record.TaskKey] = "PROJ-2" },
		"이벤트":   func(r *record.Run) { r.Attrs[record.EventID] = "Ev02" },
		"시작 시각": func(r *record.Run) { r.Start = r.Start.Add(time.Nanosecond) },
	}
	for name, mutate := range other {
		r := stableRun()
		mutate(&r)
		if got := StableTraceID(r).String(); got == wantStable {
			t.Errorf("%s이 다른데 trace id가 같음", name)
		}
	}
}

func ids(spans []*tracepb.Span) map[string]string {
	m := map[string]string{}
	for _, s := range spans {
		m[s.Name] = string(s.TraceId) + string(s.SpanId)
	}
	return m
}

func exportWith(t *testing.T, ctx context.Context, r record.Run, opt Options) []*tracepb.Span {
	t.Helper()
	c := newCollector(t, &coltracepb.ExportTraceServiceResponse{})
	tp, err := NewProvider(ctx, ExportConfig{EndpointURL: c.url, ServiceName: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Emit(ctx, tp.Tracer("test"), r, opt); err != nil {
		t.Fatal(err)
	}
	if err := tp.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.spans
}

func TestEmit_StableIDs(t *testing.T) {
	ctx, r := context.Background(), stableRun()
	r.Steps = append(r.Steps, r.Steps[1]) // 이름과 시각이 같은 단계
	first, second := exportWith(t, ctx, r, Options{StableIDs: true}), exportWith(t, ctx, r, Options{StableIDs: true})
	if len(first) != 4 || len(second) != 4 {
		t.Fatalf("span 수 = %d, %d", len(first), len(second))
	}
	unique := map[string]bool{}
	for i := range first {
		if string(first[i].SpanId) != string(second[i].SpanId) || string(first[i].TraceId) != string(second[i].TraceId) {
			t.Errorf("%s: 다시 보낸 id가 다름", first[i].Name)
		}
		unique[string(first[i].SpanId)] = true
	}
	if len(unique) != 4 {
		t.Errorf("서로 다른 span id = %d", len(unique))
	}
	want := StableTraceID(r)
	if got := wireSpan(t, first, "invoke_agent review-bot").TraceId; string(got) != string(want[:]) {
		t.Errorf("trace id = %x, 기대 %s", got, want)
	}
}

func TestEmit_RandomIDsByDefault(t *testing.T) {
	a, b := exportWith(t, context.Background(), stableRun(), Options{}), exportWith(t, context.Background(), stableRun(), Options{})
	first, second := ids(a), ids(b)
	if len(first) != 3 {
		t.Fatalf("span 수 = %d", len(first))
	}
	stable := StableTraceID(stableRun())
	for name := range first {
		if first[name] == second[name] || first[name][:16] == string(stable[:]) {
			t.Errorf("%s: id가 정해진 값임", name)
		}
	}
}

func TestEmit_StableIDsKeepRemoteParent(t *testing.T) {
	ctx, err := ContextWithTraceParent(context.Background(), "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if err != nil {
		t.Fatal(err)
	}
	a, b := exportWith(t, ctx, stableRun(), Options{StableIDs: true}), exportWith(t, ctx, stableRun(), Options{StableIDs: true})
	for name, id := range ids(a) {
		if id != ids(b)[name] {
			t.Errorf("%s: 다시 보낸 id가 다름", name)
		}
	}
	root := wireSpan(t, a, "invoke_agent review-bot")
	if got := hex.EncodeToString(root.TraceId) + "/" + hex.EncodeToString(root.ParentSpanId); got != "4bf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba902b7" {
		t.Errorf("부모를 잃음: %s", got)
	}
}

// NewProvider가 아닌 tracer는 정한 id를 쓰지 않는다. 모르고 넘어가면 다시 보낼 때 trace가 겹친다.
func TestEmit_StableIDsNeedProvider(t *testing.T) {
	sr, tr := newTracer()
	if _, err := Emit(context.Background(), tr, stableRun(), Options{StableIDs: true}); err == nil {
		t.Error("오류를 기대함")
	}
	if n := len(sr.Ended()); n != 0 {
		t.Errorf("끝낸 span = %d", n)
	}
}
