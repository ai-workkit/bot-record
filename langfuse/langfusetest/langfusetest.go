// Package langfusetest는 봇 저장소의 테스트도 쓰는 가짜 Langfuse다. OTLP로 받은 span을 Langfuse 4.98.0의 events_full 테이블과
// 같은 키(trace, span, 시작 시각)로 저장하고 Observations API v2로 돌려준다. Score는 scores 테이블과
// 같은 키(날짜, 이름, id)로 저장한다.
package langfusetest

import (
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

// Observation은 저장한 span 하나다.
type Observation struct {
	ID        string    `json:"id"`
	TraceID   string    `json:"traceId"`
	ParentID  string    `json:"parentObservationId"`
	TraceName string    `json:"traceName"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`

	Environment string `json:"environment"`

	Metadata map[string]string `json:"metadata,omitempty"` // span 속성. 키에 "attributes."가 붙고 fields에 metadata가 있을 때만 돌려준다
}

type key struct {
	trace, span string
	start       int64
}

type scoreKey struct{ day, name, id string }

// Server는 가짜 Langfuse 하나다.
type Server struct {
	URL string // 인증 값이 붙지 않은 주소

	t            *testing.T
	mu           sync.Mutex
	observations map[key]Observation
	received     int
	scores       map[scoreKey]map[string]any
}

// New는 테스트가 끝나면 닫히는 서버를 띄운다.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{t: t, observations: map[key]Observation{}, scores: map[scoreKey]map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/public/otel/v1/traces", s.traces)
	mux.HandleFunc("GET /api/public/v2/observations", s.list)
	mux.HandleFunc("POST /api/public/scores", s.score)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Traces는 OTLP 수신 주소다.
func (s *Server) Traces() string { return s.URL + "/api/public/otel/v1/traces" }

// Received는 지금까지 받은 span 수다. 같은 span을 다시 받아도 센다.
func (s *Server) Received() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.received
}

// Observations는 저장된 span이다. 순서는 정해져 있지 않다.
func (s *Server) Observations() []Observation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Observation, 0, len(s.observations))
	for _, o := range s.observations {
		out = append(out, o)
	}
	return out
}

// Scores는 저장된 Score의 요청 본문이다. 순서는 정해져 있지 않다.
func (s *Server) Scores() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, 0, len(s.scores))
	for _, v := range s.scores {
		out = append(out, v)
	}
	return out
}

func (s *Server) score(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id, _ := body["id"].(string)
	name, _ := body["name"].(string)
	stamp, _ := body["timestamp"].(string)
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil { // 시각이 없으면 받은 시각으로 저장한다
		at = time.Now()
	}
	s.mu.Lock()
	s.scores[scoreKey{at.UTC().Format(time.DateOnly), name, id}] = body
	s.mu.Unlock()
	if err := json.NewEncoder(w).Encode(map[string]string{"id": id}); err != nil {
		s.t.Errorf("응답 쓰기 실패: %v", err)
	}
}

func (s *Server) traces(w http.ResponseWriter, r *http.Request) {
	req, err := decode(r)
	if err != nil {
		s.t.Errorf("OTLP 본문 해석 실패: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rs := range req.ResourceSpans {
		environment := langfuse(rs.Resource.GetAttributes(), "environment")
		if environment == "" {
			environment = "default"
		}
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				s.received++
				o := Observation{
					ID: hex.EncodeToString(sp.SpanId), TraceID: hex.EncodeToString(sp.TraceId),
					ParentID:    hex.EncodeToString(sp.ParentSpanId),
					TraceName:   langfuse(sp.Attributes, "trace.name"),
					StartTime:   time.Unix(0, int64(sp.StartTimeUnixNano)).UTC(),
					EndTime:     time.Unix(0, int64(sp.EndTimeUnixNano)).UTC(),
					Environment: environment,
					Metadata:    metadata(sp.Attributes),
				}
				s.observations[key{o.TraceID, o.ID, o.StartTime.UnixNano()}] = o
			}
		}
	}
}

func decode(r *http.Request) (*coltracepb.ExportTraceServiceRequest, error) {
	var body io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		body = zr
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	req := &coltracepb.ExportTraceServiceRequest{}
	return req, proto.Unmarshal(data, req)
}

// langfuse는 langfuse. 접두사를 뺀 이름으로 속성값을 찾는다.
func langfuse(attrs []*commonpb.KeyValue, name string) string {
	for _, kv := range attrs {
		if kv.Key == "langfuse."+name {
			return kv.Value.GetStringValue()
		}
	}
	return ""
}

func metadata(attrs []*commonpb.KeyValue) map[string]string {
	out := map[string]string{}
	for _, kv := range attrs {
		if v, ok := kv.Value.Value.(*commonpb.AnyValue_StringValue); ok && !strings.HasPrefix(kv.Key, "langfuse.") {
			out["attributes."+kv.Key] = v.StringValue
		}
	}
	return out
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bound := func(name string, fallback time.Time) time.Time {
		at, err := time.Parse(time.RFC3339, q.Get(name))
		if err != nil {
			return fallback
		}
		return at
	}
	from, to := bound("fromStartTime", time.Time{}), bound("toStartTime", time.Unix(1<<40, 0))
	var filters []struct{ Type, Column, Key, Operator, Value string }
	if raw := q.Get("filter"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &filters); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	match := func(o Observation) bool {
		for _, f := range filters {
			if f.Type != "stringObject" || f.Column != "metadata" || f.Operator != "=" {
				s.t.Errorf("가짜 Langfuse가 모르는 filter: %+v", f)
			}
			if o.Metadata[f.Key] != f.Value {
				return false
			}
		}
		return true
	}
	data := []Observation{}
	for _, o := range s.Observations() {
		if (q.Get("isRootObservation") == "true" && o.ParentID != "") ||
			(q.Get("traceId") != "" && q.Get("traceId") != o.TraceID) ||
			o.StartTime.Before(from) || !o.StartTime.Before(to) || !match(o) {
			continue
		}
		if !slices.Contains(strings.Split(q.Get("fields"), ","), "metadata") {
			o.Metadata = nil
		}
		data = append(data, o)
	}
	if err := json.NewEncoder(w).Encode(map[string]any{"data": data, "meta": map[string]any{}}); err != nil {
		s.t.Errorf("응답 쓰기 실패: %v", err)
	}
}
