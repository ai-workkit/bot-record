package reconcile

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/bot-record/langfuse"
)

func TestLangfuseTraces(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if got := r.URL.Query().Get("fromStartTime"); got != "2026-12-22T00:00:00Z" {
			t.Errorf("fromStartTime = %q", got)
		}
		if got := r.URL.Query().Get("toStartTime"); got != "2026-12-23T00:00:00Z" {
			t.Errorf("toStartTime = %q", got)
		}
		if n == 1 {
			_, _ = w.Write([]byte(`{"data":[{"traceId":"a","traceName":"review","startTime":"2026-12-22T01:00:00.000Z"}],"meta":{"cursor":"c"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"traceId":"b","traceName":"review","startTime":"2026-12-22T02:00:00.000Z"}],"meta":{}}`))
	}))
	defer srv.Close()
	client := &langfuse.Client{BaseURL: srv.URL, PublicKey: "pk", SecretKey: "sk"}
	d, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}

	got, err := LangfuseTraces{Client: client}.CountTraces(context.Background(), d)
	if err != nil || !reflect.DeepEqual(got, map[string]int{"review": 2}) {
		t.Fatalf("got %v, %v", got, err)
	}

	// MaxPages는 호출자의 Client를 바꾸지 않고 이번 조회에만 적용된다.
	n = 0
	if _, err := (LangfuseTraces{Client: client, MaxPages: 1}).CountTraces(context.Background(), d); err == nil {
		t.Fatal("MaxPages 1인데 오류가 없음")
	}
	if client.MaxPages != 0 {
		t.Errorf("Client.MaxPages가 바뀜: %d", client.MaxPages)
	}
}

// proposedServer는 구간에 든 proposed 기록만 돌려준다. rows는 접수한 시각, 제안한 봇, 기록한 때.
func proposedServer(t *testing.T, rows [][3]string) (*langfuse.Client, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var data []string
		for i, row := range rows {
			if q := r.URL.Query(); row[0] < q.Get("fromStartTime") || row[0] >= q.Get("toStartTime") {
				continue
			}
			data = append(data, fmt.Sprintf(`{"id":"o%d","traceId":"t%d","startTime":%q,"metadata":{"attributes.bot.event":"proposed","attributes.bot.requested_by":%q,"attributes.bot.proposal_recorded_at":%q}}`,
				i, i, row[0], row[1], row[2]))
		}
		_, _ = fmt.Fprintf(w, `{"data":[%s],"meta":{}}`, strings.Join(data, ","))
	}))
	t.Cleanup(srv.Close)
	return &langfuse.Client{BaseURL: srv.URL, PublicKey: "pk", SecretKey: "sk"}, &calls
}

func at(t *testing.T, s string) func() time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return func() time.Time { return v }
}

func TestLangfuseProposed(t *testing.T) {
	const ops, review = "bot:ops", "bot:review"
	noon := [3]string{"2026-12-22T12:00:01Z", ops, "2026-12-22T12:00:00Z"}
	tests := []struct {
		name    string
		rows    [][3]string
		want    map[string]int
		wantErr string
	}{
		{"봇별", [][3]string{noon, noon, {"2026-12-22T13:00:00Z", review, "2026-12-22T12:59:59Z"}}, map[string]int{"ops": 2, "review": 1}, ""},
		{"없음", nil, map[string]int{}, ""},
		{"자정 직전에 기록하고 다음 날 접수", [][3]string{{"2026-12-23T00:00:02Z", ops, "2026-12-22T23:59:59Z"}}, map[string]int{"ops": 1}, ""},
		{"자정에 기록", [][3]string{{"2026-12-22T00:00:01Z", ops, "2026-12-22T00:00:00Z"}}, map[string]int{"ops": 1}, ""},
		{"전날 기록하고 이날 접수", [][3]string{noon, {"2026-12-22T00:00:01Z", ops, "2026-12-21T23:59:59Z"}}, map[string]int{"ops": 1}, ""},
		{"다음 날 자정에 기록", [][3]string{noon, {"2026-12-23T00:00:01Z", ops, "2026-12-23T00:00:00Z"}}, map[string]int{"ops": 1}, ""},
		{"기한 직전에 접수", [][3]string{{"2026-12-23T23:59:58Z", ops, "2026-12-22T23:59:59Z"}}, map[string]int{"ops": 1}, ""},
		{"게이트의 시계가 4분 늦음", [][3]string{{"2026-12-21T23:56:00Z", ops, "2026-12-22T00:00:00Z"}}, map[string]int{"ops": 1}, ""},
		{"게이트의 시계가 4분 빠름", [][3]string{{"2026-12-24T00:03:58Z", ops, "2026-12-22T23:59:59Z"}}, map[string]int{"ops": 1}, ""},
		{"봇을 모르는 기록", [][3]string{noon, {"2026-12-22T12:00:01Z", "", "2026-12-22T12:00:00Z"}}, nil, "bot.requested_by"},
		{"가려진 봇", [][3]string{noon, {"2026-12-22T12:00:01Z", "****", "2026-12-22T12:00:00Z"}}, nil, "bot.requested_by"},
		{"이름 없는 봇", [][3]string{{"2026-12-22T12:00:01Z", "bot:", "2026-12-22T12:00:00Z"}}, nil, "bot.requested_by"},
		{"기록한 때를 모르는 기록", [][3]string{noon, {"2026-12-23T12:00:01Z", ops, ""}}, nil, "bot.proposal_recorded_at"},
		{"다른 날의 봇을 모르는 기록", [][3]string{noon, {"2026-12-23T12:00:01Z", "", "2026-12-23T12:00:00Z"}}, map[string]int{"ops": 1}, ""},
	}
	d, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := proposedServer(t, tt.rows)
			got, err := LangfuseProposed{Client: client, KeepDays: 90, Now: at(t, "2026-12-24T03:00:00Z")}.CountProposed(context.Background(), d)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || got != nil {
					t.Fatalf("got %v, %v", got, err)
				}
				if strings.Contains(err.Error(), "****") {
					t.Errorf("오류에 값이 있음: %v", err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

// 보관 기간이 지난 날은 0건이 아니라 오류다. Langfuse를 부르지도 않는다.
func TestLangfuseProposedKeepDays(t *testing.T) {
	d, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		keep int
		now  string
		ok   bool
	}{
		{7, "2026-12-27T23:59:59Z", true},
		{7, "2026-12-28T00:00:00Z", false}, // 12-21의 기록부터 지워짐
		{8, "2026-12-28T00:00:00Z", true},
		{0, "2026-12-23T03:00:00Z", false},
	} {
		client, calls := proposedServer(t, nil)
		got, err := LangfuseProposed{Client: client, KeepDays: tt.keep, Now: at(t, tt.now)}.CountProposed(context.Background(), d)
		if (err == nil) != tt.ok || (*calls > 0) != tt.ok || (got != nil) != tt.ok {
			t.Errorf("%d일, %s: %v %v, 호출 %d번", tt.keep, tt.now, got, err, *calls)
		}
	}
}

func TestHoldOpenProposals(t *testing.T) {
	d, err := ParseDay("2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	problems := func() []OntologyProblem {
		return RunOntology(nil, map[string]int{"short": 1}, map[string]int{"short": 1, "extra": 2, "same": 3},
			OntologyCounts{BotRuns: map[string]int{"short": 2}, Proposals: map[string]int{"short": 2, "none": 1, "extra": 1, "same": 3}})
	}
	kinds := func(now string) map[string]Kind {
		out := map[string]Kind{}
		for _, p := range HoldOpenProposals(problems(), d, at(t, now)()) {
			if p.Detail == "" || (p.Kind == NotCompared) != strings.Contains(p.Detail, "2026-12-24T00:05:00Z") {
				t.Errorf("%s: 설명 %q", now, p.Detail)
			}
			out[p.Bot+" "+strconv.Itoa(*cmp.Or(p.Objects, new(int)))+" "+string(p.Kind)] = p.Kind
		}
		return out
	}
	want := map[string]Kind{"extra 1 proposal_mismatch": ProposalMismatch, "none 1 proposal_mismatch": ProposalMismatch,
		"short 2 bot_run_mismatch": BotRunMismatch, "short 2 proposal_mismatch": ProposalMismatch, "same 3 unknown": Unknown}
	if got := kinds("2026-12-24T00:05:00Z"); !reflect.DeepEqual(got, want) {
		t.Errorf("접수가 끝난 날: %v", got)
	}
	// 모자란 봇만 미룬다. 많은 것은 더 접수돼도 맞지 않고, 실행 수는 상관없다
	delete(want, "none 1 proposal_mismatch")
	delete(want, "short 2 proposal_mismatch")
	want["none 1 not_compared"], want["short 2 not_compared"] = NotCompared, NotCompared
	if got := kinds("2026-12-24T00:04:59Z"); !reflect.DeepEqual(got, want) {
		t.Errorf("접수될 수 있는 날: %v", got)
	}
}
