package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/ai-workkit/bot-approval/reqauth"
	"github.com/ai-workkit/bot-record/internal/loopback"
)

const (
	ontologyCaller    = "bot-record"
	dailyCountsPath   = "/v1/daily-counts"
	maxOntologyAnswer = 64 << 10         // 봇 이름과 수뿐이라 봇이 수백이어도 넉넉하다
	ontologyTimeout   = 20 * time.Second // 온톨로지의 기한 10초보다 길어야 503을 받는다
)

// ontologyRefusals는 온톨로지가 문서에 적은 거부 코드와 덧붙일 설명이다.
var ontologyRefusals = map[string]string{
	"bad_request":              "",
	"unauthorized":             ": 키나 시계를 확인",
	"wrong_caller":             "",
	"day_not_countable":        ": 끝나지 않은 날이거나 보관 기간이 지난 날",
	"too_large":                "",
	"daily_counts_unavailable": ": 온톨로지가 세지 못함. 다시 불러도 됨",
}

// OntologyAPI는 온톨로지의 GET /v1/daily-counts에 그날의 객체 수를 묻는다.
type OntologyAPI struct {
	url    *url.URL
	key    reqauth.Key
	client *http.Client
}

// NewOntologyAPI는 주소와 키를 요청 없이 검사한다. 평문 http는 루프백 주소에만 허용한다.
func NewOntologyAPI(base string, key reqauth.Key) (*OntologyAPI, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("주소는 사용자 정보와 질의가 없는 절대 URL이어야 함")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback.Is(u.Hostname())) {
		return nil, errors.New("주소는 https여야 함(평문 http는 루프백만)")
	}
	if key == (reqauth.Key{}) {
		return nil, errors.New("요청 서명 키가 없음")
	}
	return &OntologyAPI{url: u.JoinPath(dailyCountsPath), key: key, client: &http.Client{
		Timeout: ontologyTimeout,
		// 다른 서버가 준 수로 대사하지 않게 리다이렉트를 따라가지 않는다.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// CountOntology는 그날의 BotRun 수와 Proposal 수를 돌려준다. 모두 센 200이 아니면 오류다.
func (o *OntologyAPI) CountOntology(ctx context.Context, d Day) (OntologyCounts, error) {
	u := *o.url
	u.RawQuery = url.Values{"day": {d.Label}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return OntologyCounts{}, err
	}
	reqauth.Sign(req, nil, ontologyCaller, o.key, time.Now())
	resp, err := o.client.Do(req)
	if err != nil {
		return OntologyCounts{}, fmt.Errorf("온톨로지 요청 실패: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxOntologyAnswer+1))
	if err != nil {
		return OntologyCounts{}, fmt.Errorf("온톨로지 응답 읽기: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return OntologyCounts{}, refusal(resp.StatusCode, raw)
	}
	if len(raw) > maxOntologyAnswer {
		return OntologyCounts{}, fmt.Errorf("온톨로지 응답이 %d바이트를 넘음", maxOntologyAnswer)
	}
	return parseOntology("온톨로지 응답", dailyCountsPath, raw, d)
}

// refusal은 상태와 문서에 있는 코드만 적는다. 그 밖의 본문은 옮기지 않는다.
func refusal(status int, raw []byte) error {
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(raw, &body) == nil {
		if hint, ok := ontologyRefusals[body.Code]; ok {
			return fmt.Errorf("온톨로지 응답 %d %s%s", status, body.Code, hint)
		}
	}
	return fmt.Errorf("온톨로지 응답 %d", status)
}
