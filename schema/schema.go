// Package schema는 bot-record.yaml에서 Score의 이름과 값 종류를 읽는다.
package schema

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

//go:embed bot-record.yaml
var source []byte

// Kind는 Score 값의 종류다.
type Kind string

// Score 값의 종류.
const (
	Bool     Kind = "bool"
	Number   Kind = "number"
	Category Kind = "category"
)

// Score는 Score 이름 하나의 정의다.
type Score struct {
	Kind       Kind
	Categories []string // Category일 때 받는 값
}

// Scores는 스키마의 Score 이름과 정의를 돌려준다.
func Scores() (map[string]Score, error) { return parseScores(source) }

func parseScores(data []byte) (map[string]Score, error) {
	var doc struct {
		Score map[string]any `yaml:"score"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("스키마 해석 실패: %w", err)
	}
	if len(doc.Score) == 0 {
		return nil, errors.New("스키마에 score가 없음")
	}
	out := make(map[string]Score, len(doc.Score))
	for name, def := range doc.Score {
		s, err := parseScore(def)
		if err != nil {
			return nil, fmt.Errorf("스키마의 %s: %w", name, err)
		}
		out[name] = s
	}
	return out, nil
}

func parseScore(def any) (Score, error) {
	switch d := def.(type) {
	case string:
		if k := Kind(d); k == Bool || k == Number {
			return Score{Kind: k}, nil
		}
	case []any:
		s := Score{Kind: Category}
		for _, v := range d {
			c, ok := v.(string)
			if !ok {
				return Score{}, fmt.Errorf("목록의 값은 문자열이어야 함: %v", v)
			}
			s.Categories = append(s.Categories, c)
		}
		if len(s.Categories) > 0 {
			return s, nil
		}
	}
	return Score{}, fmt.Errorf("모르는 값 종류: %v", def)
}

// Value는 JSON에서 읽은 값을 bool, float64, string 중 하나로 돌려준다. 종류가 다르면 거부한다.
// "true"와 "false"는 참과 거짓으로 읽는다. 오류에는 받은 값을 적지 않는다(원문일 수 있음).
func (s Score) Value(v any) (any, error) {
	if v == nil {
		return nil, errors.New("값이 없음")
	}
	switch s.Kind {
	case Bool:
		switch v {
		case true, "true":
			return true, nil
		case false, "false":
			return false, nil
		}
		return nil, errors.New("값은 true나 false")
	case Number:
		if f, ok := v.(float64); ok {
			return f, nil
		}
		return nil, errors.New("값은 수")
	default:
		if c, ok := v.(string); ok && slices.Contains(s.Categories, c) {
			return c, nil
		}
		return nil, fmt.Errorf("값은 %s 중 하나", strings.Join(s.Categories, ", "))
	}
}
