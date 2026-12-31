// botrecord-score는 봇이 남긴 평가 기록이나 온톨로지가 내보낸 판정(JSON Lines)을 Langfuse Score로 보낸다.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ai-workkit/bot-record/langfuse"
	"github.com/ai-workkit/bot-record/otelrecord"
	"github.com/ai-workkit/bot-record/record"
	"github.com/ai-workkit/bot-record/schema"
)

const requestTimeout = 30 * time.Second

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func main() {
	client := &langfuse.Client{
		BaseURL:   os.Getenv("LANGFUSE_BASE_URL"),
		PublicKey: os.Getenv("LANGFUSE_PUBLIC_KEY"),
		SecretKey: os.Getenv("LANGFUSE_SECRET_KEY"),
		HTTP:      &http.Client{Timeout: requestTimeout},
	}
	os.Exit(run(context.Background(), os.Args[1:], client, os.Stdin, os.Stdout, os.Stderr))
}

// input은 평가 기록 한 줄이다. 모르는 필드가 있으면 그 줄을 거부한다.
type input struct {
	TraceID string    `json:"trace_id"`
	RunID   string    `json:"run_id"` // bot.event_id. trace_id 대신 쓰고 -runs가 필요함
	Name    string    `json:"name"`
	Value   any       `json:"value"`
	Subject string    `json:"subject"` // 한 trace에 같은 이름이 여럿일 때 구분하는 값. 보내지 않음
	At      time.Time `json:"at"`      // 같은 대상의 판정이 여럿이면 가장 늦은 것만 보냄

	Evidence json.RawMessage `json:"evidence"` // 받기만 하고 보내지 않음
}

// line은 검사를 마친 한 줄이다.
type line struct {
	n     int
	at    time.Time
	score langfuse.Score
}

// run은 종료 코드를 돌려준다. 0: 모두 보냄, 1: 보내지 못한 줄이 있음, 2: 옵션·환경 변수·-runs 오류.
func run(ctx context.Context, args []string, client *langfuse.Client, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("botrecord-score", flag.ContinueOnError)
	fs.SetOutput(stderr)
	runsPath := fs.String("runs", "", "실행 기록 JSON Lines 파일. run_id를 trace id로 바꿀 때 씀")
	botID := fs.String("bot", "", "-runs에서 이 bot.id의 실행만 봄. 여러 봇의 실행이 한 파일에 있을 때 씀")
	outcomes := fs.Bool("outcomes", false, "표준 입력이 온톨로지의 collector outcome export가 쓴 판정임")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		say(stderr, "평가 기록은 표준 입력으로 받음: %q\n", fs.Args())
		return 2
	}
	if *outcomes && *runsPath != "" {
		say(stderr, "-outcomes의 판정에는 run_id가 없어 -runs와 함께 쓸 수 없음\n")
		return 2
	}
	if *botID != "" && *runsPath == "" {
		say(stderr, "-bot은 -runs와 함께 씀\n")
		return 2
	}
	if err := client.Check(); err != nil {
		say(stderr, "LANGFUSE_BASE_URL, LANGFUSE_PUBLIC_KEY, LANGFUSE_SECRET_KEY: %v\n", err)
		return 2
	}
	names, err := schema.Scores()
	if err != nil {
		say(stderr, "%v\n", err)
		return 2
	}
	var traces map[string]runTrace
	if *runsPath != "" {
		if traces, err = readRuns(*runsPath, *botID); err != nil {
			say(stderr, "%v\n", err)
			return 2
		}
	}

	var left []int // 보내지 못한 줄
	fail := func(n int, err error) {
		left = append(left, n)
		say(stderr, "%d번째 줄: %s\n", n, strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	var lines []line
	latest := map[string]int{}  // Score id → lines의 자리
	skipped := map[string]int{} // Score로 남기지 않는 판정의 종류 → 수
	err = eachLine(stdin, func(n int, data []byte) error {
		var l line
		var skip string
		var err error
		if *outcomes {
			l, skip, err = parseOutcome(data, names)
		} else {
			l, err = parseLine(data, names, traces)
		}
		if err != nil {
			fail(n, err)
			return nil
		}
		if skip != "" {
			skipped[skip]++
			return nil
		}
		l.n = n
		i, ok := latest[l.score.ID]
		switch {
		case !ok:
			latest[l.score.ID] = len(lines)
			lines = append(lines, l)
		case l.at.Before(lines[i].at):
			say(stdout, "line=%d superseded_by=%d\n", n, lines[i].n)
		default:
			say(stdout, "line=%d superseded_by=%d\n", lines[i].n, n)
			lines[i] = l
		}
		return nil
	})
	if err != nil {
		say(stderr, "표준 입력 읽기 실패, 보낸 것 없음: %v\n", err)
		return 1
	}
	slices.SortFunc(lines, func(a, b line) int { return a.n - b.n })

	found := map[string]langfuse.Trace{}
	for i, l := range lines {
		err := send(ctx, client, l.score, found)
		if err == nil {
			say(stdout, "line=%d trace_id=%s score_id=%s\n", l.n, l.score.TraceID, l.score.ID)
			continue
		}
		fail(l.n, err)
		if errors.Is(err, langfuse.ErrTraceNotFound) || errors.Is(err, langfuse.ErrRejected) {
			continue
		}
		// 인증, 연결, 서버 오류는 다음 줄도 같으므로 멈춘다.
		say(stderr, "송신을 멈춤\n")
		for _, rest := range lines[i+1:] {
			left = append(left, rest.n)
		}
		break
	}
	for _, kind := range slices.Sorted(maps.Keys(skipped)) {
		say(stdout, "건너뜀 %s %d건\n", kind, skipped[kind])
	}
	if len(left) > 0 {
		slices.Sort(left)
		text := make([]string, len(left))
		for i, n := range left {
			text[i] = strconv.Itoa(n)
		}
		say(stderr, "보내지 못한 줄: %s\n", strings.Join(text, ", "))
		return 1
	}
	return 0
}

// send는 Score의 시각과 환경을 대상 trace에 맞춰 보낸다. 시각을 판정한 때나 보낸 때로 하면
// 날짜가 달라진 뒤 다시 보낼 때 Langfuse가 새 Score로 저장한다.
func send(ctx context.Context, client *langfuse.Client, s langfuse.Score, found map[string]langfuse.Trace) error {
	t, ok := found[s.TraceID]
	if !ok {
		var err error
		if t, err = client.FindTrace(ctx, s.TraceID); err != nil {
			return err
		}
		found[s.TraceID] = t
	}
	s.Timestamp, s.Environment = t.Start, t.Environment
	return client.CreateScore(ctx, s)
}

func parseLine(data []byte, names map[string]schema.Score, traces map[string]runTrace) (line, error) {
	var in input
	if err := decodeLine(data, &in); err != nil {
		return line{}, err
	}
	if (in.TraceID == "") == (in.RunID == "") {
		return line{}, errors.New("trace_id나 run_id 하나가 필요함")
	}
	id := in.TraceID
	if in.RunID != "" {
		t, ok := traces[in.RunID]
		if !ok {
			return line{}, fmt.Errorf("-runs에 없는 run_id %q", in.RunID)
		}
		if t.ambiguous {
			return line{}, fmt.Errorf("run_id %q에 여러 봇의 실행이 있음. -bot으로 고름", in.RunID)
		}
		id = t.id
	}
	value, err := scoreValue(names, in.Name, in.Value)
	if err != nil {
		return line{}, err
	}
	return newLine(id, in.Name, in.Subject, value, in.At)
}

// decodeLine은 JSON 하나만 든 줄을 v로 읽는다. 모르는 필드는 오류다.
func decodeLine(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("JSON 해석 실패: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("한 줄에 JSON 하나만 적어야 함")
	}
	return nil
}

// scoreValue는 이름이 스키마에 있고 값이 그 종류에 맞는지 본다.
func scoreValue(names map[string]schema.Score, name string, v any) (any, error) {
	def, ok := names[name]
	if !ok {
		return nil, fmt.Errorf("모르는 Score 이름 %q", name)
	}
	value, err := def.Value(v)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return value, nil
}

// newLine은 scoreValue를 거친 값으로 보낼 한 줄을 만든다.
func newLine(traceID, name, subject string, value any, at time.Time) (line, error) {
	if !traceIDPattern.MatchString(traceID) {
		return line{}, errors.New("trace_id 형식은 소문자 16진수 32자")
	}
	return line{at: at, score: langfuse.Score{ID: scoreID(traceID, name, subject), TraceID: traceID, Name: name, Value: value}}, nil
}

// scoreID는 같은 trace, 이름, 대상이면 늘 같은 id다. 값을 넣지 않아 판정이 바뀌면 새로 만들지 않고 바꾼다.
func scoreID(traceID, name, subject string) string {
	sum := sha256.Sum256([]byte(traceID + "\x00" + name + "\x00" + subject))
	return hex.EncodeToString(sum[:16])
}

// runTrace는 bot.event_id 하나가 가리키는 trace다.
type runTrace struct {
	id, bot   string
	end       time.Time
	ambiguous bool // 다른 봇도 같은 이벤트로 돌았음
}

// readRuns는 실행 기록에서 bot.event_id별 trace를 구한다. botrecord-emit -batch로 보낸 trace와 같다.
// botID가 있으면 그 봇의 실행만 본다. 같은 봇이 같은 이벤트를 여러 번 처리했으면 가장 늦게 끝난 실행이다.
func readRuns(path, botID string) (traces map[string]runTrace, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	traces = map[string]runTrace{}
	return traces, eachLine(f, func(n int, data []byte) error {
		r, err := record.DecodeRun(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s %d번째 줄: %w", path, n, err)
		}
		event, _ := r.Attrs[record.EventID].(string)
		bot, _ := r.Attrs[record.BotID].(string)
		if event == "" || (botID != "" && bot != botID) {
			return nil
		}
		next := runTrace{id: otelrecord.StableTraceID(r).String(), bot: bot, end: r.End}
		if old, ok := traces[event]; ok {
			if old.bot != bot || old.ambiguous {
				next.ambiguous = true
			} else if r.End.Before(old.end) {
				return nil
			}
		}
		traces[event] = next
		return nil
	})
}

// eachLine은 빈 줄을 뺀 줄마다 fn을 부른다. 줄 번호는 빈 줄도 센다.
func eachLine(r io.Reader, fn func(n int, data []byte) error) error {
	in := bufio.NewReader(r)
	for n := 1; ; n++ {
		data, err := in.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if data = bytes.TrimSpace(data); len(data) > 0 {
			if err := fn(n, data); err != nil {
				return err
			}
		}
		if err != nil {
			return nil
		}
	}
}

// say는 터미널에 쓴다. 쓰기 실패는 알릴 곳이 없어 종료 코드로만 드러난다.
func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
