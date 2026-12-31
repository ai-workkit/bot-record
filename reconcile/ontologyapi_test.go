package reconcile

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-approval/reqauth"
)

func ontologyKey(t *testing.T, pair string) reqauth.Key {
	t.Helper()
	key, err := reqauth.ParseKey(strings.Repeat(pair, 32))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func countFrom(t *testing.T, base string, key reqauth.Key) (OntologyCounts, error) {
	t.Helper()
	day, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	api, err := NewOntologyAPI(base, key)
	if err != nil {
		t.Fatal(err)
	}
	return api.CountOntology(context.Background(), day)
}

// 서버는 온톨로지처럼 reqauth로 서명을 확인하고 day 하나만 받는다.
func TestOntologyAPI_Signed(t *testing.T) {
	keys := map[string][]reqauth.Key{"bot-record": {ontologyKey(t, "0b")}, "ontology-ui": {ontologyKey(t, "0c")}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, err := reqauth.Verify(keys, r, nil, time.Now())
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthorized"}`))
			return
		}
		if caller != "bot-record" || r.Method != http.MethodGet || r.RequestURI != "/in/v1/daily-counts?day=2026-12-22" || r.ContentLength != 0 {
			t.Errorf("요청 %s %s %s, 본문 %d바이트", caller, r.Method, r.RequestURI, r.ContentLength)
		}
		_, _ = w.Write([]byte(`{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{}}`))
	}))
	defer srv.Close()

	got, err := countFrom(t, srv.URL+"/in/", ontologyKey(t, "0b"))
	if want := (OntologyCounts{map[string]int{"review": 5}, map[string]int{}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := countFrom(t, srv.URL, ontologyKey(t, "0c")); err == nil || !strings.Contains(err.Error(), "401 unauthorized") {
		t.Fatalf("다른 키: %+v, %v", got, err)
	}
}

// 모두 센 200만 수로 읽는다. 나머지는 모두 오류여서 대사가 「비교하지 못함」이 된다.
func TestOntologyAPI_RefusesAnswer(t *testing.T) {
	const ok = `{"day":"2026-12-22","bot_runs":{"review":5},"proposals":{"review":1}}`
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"셀 수 없는 날", 409, `{"code":"day_not_countable"}`, "409 day_not_countable: 끝나지 않은 날이거나 보관 기간이 지난 날"},
		{"세지 못함", 503, `{"code":"daily_counts_unavailable"}`, "503 daily_counts_unavailable"},
		{"다른 호출자", 403, `{"code":"wrong_caller"}`, "403 wrong_caller"},
		{"서명 거부", 401, `{"code":"unauthorized"}`, "401 unauthorized"},
		{"오류인데 본문은 수", 503, ok, "503"},
		{"수가 든 202", 202, ok, "202"},
		{"모르는 code", 500, `{"code":"echo-secret"}`, "500"},
		{"JSON이 아닌 오류", 502, `<html>echo-secret</html>`, "502"},
		{"다른 날짜", 200, `{"day":"2026-12-21","bot_runs":{"review":5},"proposals":{}}`, "날짜"},
		{"날짜 없음", 200, `{"bot_runs":{},"proposals":{}}`, "날짜"},
		{"proposals 없음", 200, `{"day":"2026-12-22","bot_runs":{"review":5}}`, "proposals가 없음"},
		{"모르는 필드", 200, `{"day":"2026-12-22","bot_runs":{},"proposals":{},"truncated":true}`, "truncated"},
		{"빈 본문", 200, ``, "EOF"},
		{"로그인 화면", 200, `<html></html>`, "invalid character"},
		{"상한을 넘음", 200, ok + strings.Repeat(" ", maxOntologyAnswer-len(ok)+1), "바이트를 넘음"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			got, err := countFrom(t, srv.URL, ontologyKey(t, "0b"))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || strings.Contains(err.Error(), "echo-secret") {
				t.Fatalf("err = %v, 기대 %q", err, tt.wantErr)
			}
			if got.BotRuns != nil || got.Proposals != nil {
				t.Errorf("오류와 함께 수를 돌려줌: %+v", got)
			}
		})
	}
	// 상한에 딱 맞으면 읽는다.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(ok + strings.Repeat(" ", maxOntologyAnswer-len(ok))))
	}))
	defer srv.Close()
	if _, err := countFrom(t, srv.URL, ontologyKey(t, "0b")); err != nil {
		t.Errorf("상한 크기의 응답: %v", err)
	}
}

// 리다이렉트를 따라가면 다른 서버가 준 수로 대사한다.
func TestOntologyAPI_NoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("리다이렉트를 따라감")
		_, _ = w.Write([]byte(`{"day":"2026-12-22","bot_runs":{},"proposals":{}}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	if _, err := countFrom(t, srv.URL, ontologyKey(t, "0b")); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("err = %v", err)
	}
}

func TestOntologyAPI_BrokenConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte(`{"day":"2026-12-22","bot_runs":{},"proposals":{}}`))
	}))
	if _, err := countFrom(t, srv.URL, ontologyKey(t, "0b")); err == nil {
		t.Error("잘린 응답을 받음")
	}
	srv.Close()
	if _, err := countFrom(t, srv.URL, ontologyKey(t, "0b")); err == nil {
		t.Error("닫힌 서버인데 오류가 없음")
	}
}

func TestNewOntologyAPI(t *testing.T) {
	key := ontologyKey(t, "0b")
	for _, url := range []string{"http://127.0.0.1:1", "http://localhost:1", "https://ontology.example", "https://ontology.example/in"} {
		if _, err := NewOntologyAPI(url, key); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}
	for _, url := range []string{"", "ontology.example", "http://ontology.example", "ftp://127.0.0.1", "https://", "https://u:secret@ontology.example",
		"https://ontology.example?secret", "https://ontology.example#secret", "https://secret host"} {
		if _, err := NewOntologyAPI(url, key); err == nil {
			t.Errorf("%q를 받음", url)
		} else if strings.Contains(fmt.Sprint(err), "secret") {
			t.Errorf("오류에 주소가 있음: %v", err)
		}
	}
	if _, err := NewOntologyAPI("https://ontology.example", reqauth.Key{}); err == nil {
		t.Error("빈 키를 받음")
	}
}
