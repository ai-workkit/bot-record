package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/ai-workkit/bot-record/schema"
)

// outcome은 온톨로지의 collector outcome export가 쓰는 판정 한 줄이다. 모르는 필드가 있으면 그 줄을 거부한다.
type outcome struct {
	ID        string    `json:"id"` // outcome:<kind>:<대상>. 판정마다 하나
	TraceID   string    `json:"trace_id"`
	Subject   string    `json:"subject"`
	Kind      string    `json:"kind"`
	Value     any       `json:"value"`
	DecidedBy string    `json:"decided_by"`
	DecidedAt time.Time `json:"decided_at"`
}

// outcomeScores는 온톨로지의 kind를 Score 이름으로 바꾸는 표다. 원본은 온톨로지의 docs/design/outcomes.md다.
var outcomeScores = map[string]string{
	"applied_before_merge": "applied_before_merge",
	"assignee_accepted":    "assignee_accepted",
	"finding_label":        "finding_label",
	"outdated_7d":          "outdated_7d",
	"p50_delta_ms":         "p50_delta_ms",
	"reverted_within_14d":  "revert_or_fix_within_14d",
	"wrong_block":          "", // 맞는 Score 이름이 없음
}

// parseOutcome은 판정 한 줄을 Score로 바꾼다. Score로 남기지 않는 판정이면 skipped에 그 종류를 적는다.
func parseOutcome(data []byte, names map[string]schema.Score) (l line, skipped string, err error) {
	var o outcome
	if err := decodeLine(data, &o); err != nil {
		return line{}, "", err
	}
	name, ok := outcomeScores[o.Kind]
	switch {
	case !ok:
		return line{}, "", fmt.Errorf("모르는 kind %q", o.Kind)
	case o.Subject == "" || o.ID != "outcome:"+o.Kind+":"+o.Subject:
		return line{}, "", errors.New("id가 outcome:<kind>:<subject>가 아님")
	case o.DecidedAt.IsZero():
		return line{}, "", errors.New("decided_at이 없음")
	case o.Kind == "wrong_block":
		if o.Value != true {
			return line{}, "", errors.New("wrong_block의 값은 true뿐임")
		}
		return line{}, o.Kind, nil
	}
	value, err := scoreValue(names, name, o.Value)
	if err != nil {
		return line{}, "", err
	}
	// 온톨로지의 거짓은 되돌리지 않았다는 뜻뿐이고 Score의 거짓은 후속 수정도 없었다는 뜻이다.
	if o.Kind == "reverted_within_14d" && value == false {
		return line{}, o.Kind + "=false", nil
	}
	if o.TraceID == "" {
		return line{}, "", errors.New("trace_id가 비어 어느 실행의 판정인지 알 수 없음")
	}
	l, err = newLine(o.TraceID, name, o.ID, value, o.DecidedAt)
	return l, "", err
}
