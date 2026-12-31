// botrecord-emit는 JSON 실행 기록 한 건이나 JSON Lines 여러 건(-batch)을 OTLP HTTP로 보낸다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"

	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
)

// sendTimeout은 Emit의 대기와 남은 span 내보내기에 각각 두는 상한이다.
const sendTimeout = 15 * time.Second

const tracerName = "botrecord-emit"

// sendErrors는 전역 오류 처리기로 들어온 송신 오류를 모은다.
type sendErrors struct {
	mu   sync.Mutex
	errs []error
}

// Handle은 otel.ErrorHandler를 구현한다.
func (s *sendErrors) Handle(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, err)
}

// take는 모은 오류를 돌려주고 비운다.
func (s *sendErrors) take() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := errors.Join(s.errs...)
	s.errs = nil
	return err
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:], sendTimeout, os.Stdin, os.Stdout, os.Stderr))
}

// run은 종료 코드를 돌려준다. 0: 송신 성공, 1: 송신 오류, 2: 옵션·입력·검사 오류.
// -batch에서는 보내지 못한 줄이 하나라도 있으면 1이다.
func run(ctx context.Context, args []string, timeout time.Duration, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("botrecord-emit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	endpoint := fs.String("endpoint", "", "OTLP HTTP traces 주소(경로 포함). 인증 헤더는 OTEL_EXPORTER_OTLP_TRACES_HEADERS로 넘김")
	service := fs.String("service", "", "service.name")
	environment := fs.String("environment", "", "Langfuse 환경 이름. 예: local. 비면 보내지 않음")
	traceparent := fs.String("traceparent", "", "W3C traceparent. 있으면 그 trace 아래에 붙음")
	external := fs.String("external", "", "사내 밖 모델 제공자 이름(쉼표로 구분)")
	batch := fs.Bool("batch", false, "표준 입력의 JSON Lines를 한 줄씩 보냄. 같은 실행은 다시 보내도 같은 trace가 됨")
	from := fs.Int("from", 1, "-batch에서 보내기 시작할 줄 번호")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *endpoint == "" || *service == "" {
		say(stderr, "-endpoint와 -service가 필요함\n")
		return 2
	}
	if (*batch && *traceparent != "") || (!*batch && *from != 1) || *from < 1 {
		say(stderr, "-batch는 -traceparent와 함께 쓸 수 없고, -from은 -batch와 함께 1 이상으로 줌\n")
		return 2
	}
	var r record.Run
	if !*batch {
		var err error
		if r, err = record.DecodeRun(stdin); err != nil {
			say(stderr, "%v\n", err)
			return 2
		}
	}
	var providers []string
	if *external != "" {
		providers = strings.Split(*external, ",")
	}
	ctx, err := otelrecord.ContextWithTraceParent(ctx, *traceparent)
	if err != nil {
		say(stderr, "%v\n", err)
		return 2
	}
	tp, err := otelrecord.NewProvider(ctx, otelrecord.ExportConfig{EndpointURL: *endpoint, ServiceName: *service, Environment: *environment})
	if err != nil {
		say(stderr, "%v\n", err)
		return 2
	}
	// otlptracehttp는 송신 실패를 Shutdown이 아니라 전역 오류 처리기로만 알린다.
	// 처리기로 모아 두지 않으면 실패를 성공으로 보고하게 된다.
	var sendErrs sendErrors
	prev := otel.GetErrorHandler()
	otel.SetErrorHandler(&sendErrs)
	defer otel.SetErrorHandler(prev)

	opt := otelrecord.Options{ExternalProviders: providers, Timeout: timeout, StableIDs: *batch}
	if *batch {
		return sendLines(ctx, tp, opt, *from, &sendErrs, stdin, stdout, stderr)
	}
	sc, emitErr := otelrecord.Emit(ctx, tp.Tracer(tracerName), r, opt)
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	shutErr := tp.Shutdown(sctx)
	if emitErr != nil && !errors.Is(emitErr, otelrecord.ErrEmitTimeout) {
		say(stderr, "%v\n", emitErr)
		return 2
	}
	if err := errors.Join(sendErrs.take(), emitErr, shutErr); err != nil {
		say(stderr, "송신 실패: %v\n", err)
		return 1
	}
	say(stdout, "trace_id=%s span_id=%s\n", sc.TraceID(), sc.SpanID())
	return 0
}

func say(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
