package langfuse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const scoresPath = "/api/public/scores"

// ErrTraceNotFound는 Langfuse에 그 trace의 루트가 없다는 오류다. 아직 처리되지 않았을 수도 있다.
var ErrTraceNotFound = errors.New("langfuse에 trace가 없음")

// ErrRejected는 Langfuse가 그 Score를 받지 않았다는(400) 오류다. 다른 Score는 받을 수 있다.
var ErrRejected = errors.New("langfuse가 거부함")

// Check는 주소와 키를 요청 없이 검사한다.
func (c *Client) Check() error {
	_, err := c.endpoint("")
	return err
}

// Trace는 Score를 붙일 trace다.
type Trace struct {
	Start       time.Time // 가장 먼저 시작한 루트의 시작 시각
	Environment string
}

// FindTrace는 trace의 루트를 찾는다. 없으면 ErrTraceNotFound다.
func (c *Client) FindTrace(ctx context.Context, traceID string) (Trace, error) {
	q := url.Values{}
	q.Set("traceId", traceID)
	q.Set("isRootObservation", "true")
	q.Set("fields", "core,basic")
	q.Set("limit", "1000")
	var found Trace
	for page := 1; ; page++ {
		p, err := c.fetch(ctx, q)
		if err != nil {
			return Trace{}, err
		}
		for _, o := range p.Data {
			if o.TraceID != traceID {
				return Trace{}, errors.New("langfuse가 다른 trace를 돌려줌")
			}
			start, err := time.Parse(time.RFC3339Nano, o.StartTime)
			if err != nil {
				return Trace{}, fmt.Errorf("observation의 startTime %q 해석 실패: %w", o.StartTime, err)
			}
			if found.Start.IsZero() || start.Before(found.Start) {
				found = Trace{Start: start, Environment: o.Environment}
			}
		}
		if p.Meta.Cursor == "" {
			break
		}
		if page >= c.maxPages() {
			return Trace{}, fmt.Errorf("페이지 %d개를 넘음", c.maxPages())
		}
		q.Set("cursor", p.Meta.Cursor)
	}
	if found.Start.IsZero() {
		return Trace{}, ErrTraceNotFound
	}
	return found, nil
}

// Score는 trace 하나에 붙이는 평가다. 메모와 근거는 담지 않는다.
type Score struct {
	// ID와 Timestamp의 날짜, Name이 같으면 Langfuse가 새로 만들지 않고 바꾼다.
	ID        string
	Timestamp time.Time

	TraceID, Name string
	Value         any // bool, float64, string(목록의 값)
	Environment   string
}

// CreateScore는 Score 한 건을 만들거나 바꾼다. 응답 본문은 오류에 담지 않는다.
func (c *Client) CreateScore(ctx context.Context, s Score) error {
	body := struct {
		ID          string `json:"id"`
		TraceID     string `json:"traceId"`
		Name        string `json:"name"`
		Value       any    `json:"value"`
		DataType    string `json:"dataType"`
		Environment string `json:"environment,omitempty"`
		Timestamp   string `json:"timestamp"`
	}{
		ID: s.ID, TraceID: s.TraceID, Name: s.Name, Value: s.Value,
		Environment: s.Environment, Timestamp: s.Timestamp.UTC().Format(time.RFC3339Nano),
	}
	switch v := s.Value.(type) {
	case bool: // Langfuse는 참과 거짓을 1과 0으로 받는다
		body.DataType, body.Value = "BOOLEAN", 0
		if v {
			body.Value = 1
		}
	case float64:
		body.DataType = "NUMERIC"
	case string:
		body.DataType = "CATEGORICAL"
	default:
		return fmt.Errorf("값 타입 %T는 Score로 보낼 수 없음", s.Value)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	u, err := c.endpoint(scoresPath)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(data))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, err
	})
	if err != nil {
		return err
	}
	rejected := resp.StatusCode == http.StatusBadRequest
	var saved struct {
		ID string `json:"id"`
	}
	if err := decode(resp, &saved); err != nil {
		if rejected {
			return errors.Join(ErrRejected, err)
		}
		return err
	}
	if saved.ID != s.ID {
		return errors.New("langfuse 응답의 Score id가 보낸 것과 다름")
	}
	return nil
}
