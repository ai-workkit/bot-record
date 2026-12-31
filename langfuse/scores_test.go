package langfuse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func scoreServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, PublicKey: "pk", SecretKey: "sk"}
}

func testScore(value any) Score {
	return Score{ID: "id1", TraceID: "t1", Name: "n", Value: value, Environment: "local",
		Timestamp: time.Date(2026, 12, 22, 1, 2, 3, 456000000, time.UTC)}
}

func TestCreateScore_Body(t *testing.T) {
	for _, c := range []struct {
		value    any
		wire     any
		dataType string
	}{
		{true, 1.0, "BOOLEAN"}, {false, 0.0, "BOOLEAN"}, {0.25, 0.25, "NUMERIC"}, {"missed", "missed", "CATEGORICAL"},
	} {
		var body map[string]any
		client := scoreServer(t, func(w http.ResponseWriter, r *http.Request) {
			user, pass, _ := r.BasicAuth()
			if r.Method != http.MethodPost || r.URL.Path != "/api/public/scores" || user != "pk" || pass != "sk" ||
				r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("요청 = %s %s %v", r.Method, r.URL, r.Header)
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			_, _ = io.WriteString(w, `{"id":"id1"}`)
		})
		if err := client.CreateScore(context.Background(), testScore(c.value)); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"id": "id1", "traceId": "t1", "name": "n", "value": c.wire, "dataType": c.dataType,
			"environment": "local", "timestamp": "2026-12-22T01:02:03.456Z"}
		if !maps.Equal(body, want) {
			t.Errorf("본문 = %v, 기대 %v", body, want)
		}
	}
}

func TestCreateScore_Errors(t *testing.T) {
	for _, c := range []struct {
		name     string
		status   int
		body     string
		rejected bool
	}{
		{"거부", 400, `{"message":"원문"}`, true},
		{"인증", 401, `{"message":"원문"}`, false},
		{"서버 오류", 500, "원문", false},
		{"다른 id", 200, `{"id":"other"}`, false},
		{"JSON 아님", 200, "<html>원문", false},
	} {
		client := scoreServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		err := client.CreateScore(context.Background(), testScore(true))
		if err == nil || errors.Is(err, ErrRejected) != c.rejected || strings.Contains(err.Error(), "원문") {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	if err := (&Client{BaseURL: "http://langfuse.example", PublicKey: "pk", SecretKey: "sk"}).CreateScore(context.Background(), testScore(true)); err == nil || !strings.Contains(err.Error(), "루프백") {
		t.Errorf("원격 평문 http: %v", err)
	}
	if err := (&Client{BaseURL: "http://127.0.0.1:1", PublicKey: "pk", SecretKey: "sk"}).CreateScore(context.Background(), testScore(3)); err == nil || !strings.Contains(err.Error(), "int") {
		t.Errorf("모르는 값 타입: %v", err)
	}
}

func TestCreateScore_RetriesOnce(t *testing.T) {
	calls := 0
	client := scoreServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		if len(b) == 0 {
			t.Error("본문이 빔")
		}
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{"id":"id1"}`)
	})
	if err := client.CreateScore(context.Background(), testScore(true)); err != nil || calls != 2 {
		t.Errorf("요청 %d번, err = %v", calls, err)
	}
}

func TestFindTrace(t *testing.T) {
	client := scoreServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("traceId") != "t1" || q.Get("isRootObservation") != "true" || q.Get("fields") != "core,basic" {
			t.Errorf("쿼리 = %v", q)
		}
		// 재시도가 같은 trace에 루트를 하나 더 붙였다. 둘째 쪽의 가운데에 가장 이른 것이 있다.
		if q.Get("cursor") == "" {
			_, _ = fmt.Fprint(w, `{"data":[{"traceId":"t1","startTime":"2026-12-22T02:00:00.000Z","environment":"b"}],"meta":{"cursor":"c"}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"data":[{"traceId":"t1","startTime":"2026-12-22T01:00:00.000Z","environment":"a"},
			{"traceId":"t1","startTime":"2026-12-22T01:30:00.000Z","environment":"c"}],"meta":{}}`)
	})
	got, err := client.FindTrace(context.Background(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Trace{Start: time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC), Environment: "a"}); got != want {
		t.Errorf("trace = %+v, 기대 %+v", got, want)
	}
}

func TestFindTrace_Errors(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		notFound   bool
	}{
		{"없음", `{"data":[],"meta":{}}`, 200, true},
		{"다른 trace", `{"data":[{"traceId":"t2","startTime":"2026-12-22T01:00:00Z"}],"meta":{}}`, 200, false},
		{"시각 형식", `{"data":[{"traceId":"t1","startTime":"x"}],"meta":{}}`, 200, false},
		{"서버 오류", `{}`, 500, false},
		{"끝나지 않는 쪽", `{"data":[],"meta":{"cursor":"c"}}`, 200, false},
	} {
		calls := 0
		client := scoreServer(t, func(w http.ResponseWriter, _ *http.Request) {
			if calls++; calls > 2 {
				t.Errorf("%s: MaxPages 2를 넘겨 읽음", c.name)
				return
			}
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		client.MaxPages = 2
		if _, err := client.FindTrace(context.Background(), "t1"); err == nil || errors.Is(err, ErrTraceNotFound) != c.notFound {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}
