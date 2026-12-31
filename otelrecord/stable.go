package otelrecord

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/trace"

	"github.com/ai-workkit/bot-record/record"
)

// ErrStableIDs는 Options.StableIDs를 켰지만 tracer가 정한 id를 쓰지 않았다는 오류다.
var ErrStableIDs = errors.New("StableIDs에는 NewProvider로 만든 tracer가 필요함")

// StableTraceID는 같은 실행이면 늘 같은 trace id다. Options.StableIDs가 이 값을 쓴다.
// 같은 실행은 봇, 저장소, 일, 이벤트, 시작 시각이 모두 같은 것이다. 끝 시각, 버전, 결과, 단계와
// 나중에 붙는 값(머지 커밋 등)은 보지 않으므로 고친 기록을 다시 보내도 같은 trace가 된다.
func StableTraceID(r record.Run) trace.TraceID {
	sum := runHash(r)
	return trace.TraceID(sum[:16])
}

func runHash(r record.Run) [sha256.Size]byte {
	var parts []string
	for _, k := range []string{record.BotID, record.Repository, record.TaskKey, record.EventID} {
		v, _ := r.Attrs[k].(string)
		parts = append(parts, v)
	}
	parts = append(parts, strconv.FormatInt(r.Start.UnixNano(), 10))
	return sha256.Sum256([]byte(strings.Join(parts, "\x00")))
}

// stableSpanID는 실행 안의 n번째 span id다. 0은 루트이고 단계는 1부터 센다.
func stableSpanID(run [sha256.Size]byte, n int) trace.SpanID {
	sum := sha256.Sum256(binary.BigEndian.AppendUint64(run[:], uint64(n)))
	return trace.SpanID(sum[:8])
}

type plannedIDsKey struct{}

type plannedIDs struct {
	trace trace.TraceID
	span  trace.SpanID
}

// idGenerator는 ctx에 정해 둔 id가 있으면 그것을, 없으면 SDK 기본값처럼 무작위 id를 준다.
type idGenerator struct{}

func (idGenerator) NewIDs(ctx context.Context) (trace.TraceID, trace.SpanID) {
	if ids, ok := ctx.Value(plannedIDsKey{}).(plannedIDs); ok {
		return ids.trace, ids.span
	}
	var id trace.TraceID
	for !id.IsValid() {
		binary.BigEndian.PutUint64(id[:8], rand.Uint64())
		binary.BigEndian.PutUint64(id[8:], rand.Uint64())
	}
	return id, randomSpanID()
}

func (idGenerator) NewSpanID(ctx context.Context, _ trace.TraceID) trace.SpanID {
	if ids, ok := ctx.Value(plannedIDsKey{}).(plannedIDs); ok {
		return ids.span
	}
	return randomSpanID()
}

func randomSpanID() trace.SpanID {
	var id trace.SpanID
	for !id.IsValid() {
		binary.BigEndian.PutUint64(id[:], rand.Uint64())
	}
	return id
}
