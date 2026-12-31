package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
)

// seenRun은 이미 읽은 실행의 줄 번호와 내용이다.
type seenRun struct {
	line int
	data string
}

// sendLines는 JSON Lines를 from번째 줄부터 하나씩 보낸다. 한 줄을 받는 쪽이 받은 것을 확인한 뒤 stdout에 적고 다음 줄로 간다.
// 틀린 줄은 알리고 넘어간다. 송신에 실패하면 다음 줄도 같을 것이므로 멈추고 이어서 보낼 줄 번호를 알린다.
func sendLines(ctx context.Context, tp *sdktrace.TracerProvider, opt otelrecord.Options, from int,
	sendErrs *sendErrors, stdin io.Reader, stdout, stderr io.Writer) int {
	var failed []string
	fail := func(n int, err error) {
		failed = append(failed, strconv.Itoa(n))
		say(stderr, "%d번째 줄: %s\n", n, strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	seen := map[trace.TraceID]seenRun{}
	in := bufio.NewReader(stdin)
	n, stopped := 0, false
	for {
		data, readErr := in.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			say(stderr, "%d번째 줄 읽기 실패: %v\n이어서 보내려면 -from %d\n", n+1, readErr, n+1)
			stopped = true
			break
		}
		if len(data) > 0 {
			n++
		}
		if data = bytes.TrimSpace(data); len(data) > 0 {
			r, err := decodeLine(data, n, seen)
			switch {
			case n < from:
			case err != nil:
				fail(n, err)
			default:
				sc, err := otelrecord.Emit(ctx, tp.Tracer(tracerName), r, opt)
				if err != nil && !errors.Is(err, otelrecord.ErrEmitTimeout) {
					fail(n, err)
					break
				}
				if err = errors.Join(err, flush(ctx, tp, opt), sendErrs.take()); err != nil {
					say(stderr, "%d번째 줄 송신 실패: %v\n이 줄부터 이어서 보내려면 -from %d, 건너뛰려면 -from %d\n", n, err, n, n+1)
					stopped = true
					break
				}
				say(stdout, "line=%d trace_id=%s span_id=%s\n", n, sc.TraceID(), sc.SpanID())
			}
		}
		if stopped || readErr != nil {
			break
		}
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opt.Timeout)
	defer cancel()
	// 보낸 줄은 모두 확인했고, 송신 실패로 멈췄으면 이미 알렸다. 정상으로 끝났을 때의 종료 오류만 새로운 사실이다.
	if err := errors.Join(tp.Shutdown(sctx), sendErrs.take()); err != nil && !stopped {
		say(stderr, "송신 종료 실패: %v\n", err)
		stopped = true
	}
	if len(failed) > 0 {
		say(stderr, "보내지 못한 줄: %s\n", strings.Join(failed, ", "))
	}
	if stopped || len(failed) > 0 {
		return 1
	}
	if from > 1 && from > n {
		say(stderr, "-from %d이 입력의 줄 수 %d보다 큼\n", from, n)
		return 2
	}
	return 0
}

// decodeLine은 한 줄을 읽고, 앞줄과 같은 실행인데 내용이 다르면 거부한다. 보내면 두 실행이 한 trace에 섞인다.
func decodeLine(data []byte, n int, seen map[trace.TraceID]seenRun) (record.Run, error) {
	r, err := record.DecodeRun(bytes.NewReader(data))
	if err != nil {
		return record.Run{}, err
	}
	id := otelrecord.StableTraceID(r)
	first, ok := seen[id]
	if !ok {
		seen[id] = seenRun{n, string(data)}
		return r, nil
	}
	if first.data != string(data) {
		return record.Run{}, fmt.Errorf("%d번째 줄과 같은 실행인데 내용이 다름(봇, 저장소, 일, 이벤트, 시작 시각이 같음)", first.line)
	}
	return r, nil
}

func flush(ctx context.Context, tp *sdktrace.TracerProvider, opt otelrecord.Options) error {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opt.Timeout)
	defer cancel()
	return tp.ForceFlush(fctx)
}
