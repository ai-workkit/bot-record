package langfuse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const observationsPath = "/api/public/v2/observations"

type observation struct {
	ID        string `json:"id"`
	TraceID   string `json:"traceId"`
	TraceName string `json:"traceName"`
	StartTime string `json:"startTime"`

	Environment string `json:"environment"` // fields에 basic이 있을 때만

	// fields에 metadata가 있을 때만. span 속성은 "attributes." 뒤에 이름이 그대로 붙은 평평한 키로 온다.
	Metadata struct {
		Event       string `json:"attributes.bot.event"`
		RequestedBy string `json:"attributes.bot.requested_by"`
		RecordedAt  string `json:"attributes.bot.proposal_recorded_at"`
	} `json:"metadata"`
}

type observationsPage struct {
	Data []observation `json:"data"`
	Meta struct {
		Cursor string `json:"cursor"`
	} `json:"meta"`
}

// RootTraceCounts는 [from, to) 사이에 시작한 루트 observation을 모두 읽어
// traceName별 서로 다른 traceId 수를 돌려준다. traceName이 빈 루트는 "" 키로 센다.
//
// 재시도가 같은 trace에 원격 부모로 붙으면 루트 observation이 trace보다 많아지므로
// observation 수가 아니라 traceId를 직접 센다.
func (c *Client) RootTraceCounts(ctx context.Context, from, to time.Time) (map[string]int, error) {
	seen := map[string]map[string]struct{}{}
	q := url.Values{"isRootObservation": {"true"}, "fields": {"core,trace_context"}}
	if err := c.each(ctx, q, from, to, func(o observation) error {
		if seen[o.TraceName] == nil {
			seen[o.TraceName] = map[string]struct{}{}
		}
		seen[o.TraceName][o.TraceID] = struct{}{}
		return nil
	}); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(seen))
	for name, ids := range seen {
		out[name] = len(ids)
	}
	return out, nil
}

// ProposedEvent는 승인 게이트(bot-approval)가 제안을 접수하고 남긴 기록 하나다.
// 옛 게이트가 남겼거나 Collector가 값을 가렸을 수 있어 뒤의 두 값은 온 그대로 둔다. 없으면 비어 있다.
type ProposedEvent struct {
	TraceID, ID string
	RequestedBy string // 제안한 봇(bot:<id>)
	RecordedAt  string // 온톨로지가 제안을 기록한 때
}

// proposedFilter는 게이트가 남기는 여러 사건 가운데 접수만 고른다.
const proposedFilter = `[{"type":"stringObject","column":"metadata","key":"attributes.bot.event","operator":"=","value":"proposed"}]`

// ProposedEvents는 [from, to) 사이에 게이트가 접수한 기록을 모두 돌려준다. 같은 span은 한 번만 넣는다.
func (c *Client) ProposedEvents(ctx context.Context, from, to time.Time) ([]ProposedEvent, error) {
	var out []ProposedEvent
	seen := map[[2]string]bool{}
	q := url.Values{"filter": {proposedFilter}, "fields": {"core,metadata"}}
	if err := c.each(ctx, q, from, to, func(o observation) error {
		switch {
		case o.ID == "":
			return errors.New("응답에 id가 없는 observation이 있음")
		case o.Metadata.Event != "proposed": // filter나 metadata의 모양이 다른 버전이면 수를 믿을 수 없다
			return errors.New("응답에 proposed가 아닌 observation이 있음")
		case !seen[[2]string{o.TraceID, o.ID}]:
			seen[[2]string{o.TraceID, o.ID}] = true
			out = append(out, ProposedEvent{o.TraceID, o.ID, o.Metadata.RequestedBy, o.Metadata.RecordedAt})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// each는 q에 맞고 [from, to) 사이에 시작한 observation을 모두 읽어 visit에 넘긴다. 일부만 읽었으면 오류다.
func (c *Client) each(ctx context.Context, q url.Values, from, to time.Time, visit func(observation) error) error {
	q.Set("fromStartTime", from.UTC().Format(time.RFC3339))
	q.Set("toStartTime", to.UTC().Format(time.RFC3339))
	q.Set("limit", "1000")
	for page := 1; ; page++ {
		p, err := c.fetch(ctx, q)
		if err != nil {
			return err
		}
		for _, o := range p.Data {
			if o.TraceID == "" {
				return errors.New("응답에 traceId가 없는 observation이 있음")
			}
			start, err := time.Parse(time.RFC3339Nano, o.StartTime)
			if err != nil {
				return fmt.Errorf("observation의 startTime %q 해석 실패: %w", o.StartTime, err)
			}
			// toStartTime이 포함 경계인지 문서에 없어 직접 거른다.
			if !start.Before(to) {
				continue
			}
			if err := visit(o); err != nil {
				return err
			}
		}
		// 빈 페이지에도 커서가 올 수 있어 데이터 유무가 아니라 커서로만 끝을 정한다.
		if p.Meta.Cursor == "" {
			return nil
		}
		if page >= c.maxPages() {
			return fmt.Errorf("페이지 %d개를 넘음, 수를 자를 수 없음", c.maxPages())
		}
		q.Set("cursor", p.Meta.Cursor)
	}
}

func (c *Client) fetch(ctx context.Context, q url.Values) (observationsPage, error) {
	var p observationsPage
	u, err := c.endpoint(observationsPath)
	if err != nil {
		return p, err
	}
	u.RawQuery = q.Encode()
	resp, err := c.do(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	})
	if err != nil {
		return p, err
	}
	return p, decode(resp, &p)
}

// do는 newRequest로 만든 요청을 보낸다. 429면 Retry-After만큼 기다려 한 번만 다시 보낸다.
func (c *Client) do(ctx context.Context, newRequest func() (*http.Request, error)) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := newRequest()
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(c.PublicKey, c.SecretKey)
		resp, err := c.httpClient().Do(req)
		if err != nil {
			// url.Error는 요청 주소를 담는다. 쿼리에는 비밀이 없지만 원인만 남긴다.
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return nil, fmt.Errorf("langfuse 요청 실패: %w", err)
		}
		if resp.StatusCode != http.StatusTooManyRequests || attempt > 0 {
			return resp, nil
		}
		wait := retryAfter(resp.Header.Get("Retry-After"))
		_ = resp.Body.Close()
		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func decode(resp *http.Response, v any) (err error) {
	defer func() { err = errors.Join(err, resp.Body.Close()) }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("langfuse 응답 %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v); err != nil {
		return fmt.Errorf("langfuse 응답 해석 실패: %w", err)
	}
	return nil
}

// retryAfter는 초 단위 Retry-After를 읽는다. 없거나 읽을 수 없으면 1초.
func retryAfter(h string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || n < 0 {
		return time.Second
	}
	return time.Duration(n) * time.Second
}

func sleep(ctx context.Context, d time.Duration) error {
	if d == 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
