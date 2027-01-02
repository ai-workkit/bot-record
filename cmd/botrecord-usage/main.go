// botrecord-usage는 봇 실행 기록(JSON Lines)에서 기간과 봇별 실행 수, 토큰, 비용을 더해 표로 낸다. 네트워크를 쓰지 않는다.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ai-workkit/bot-record/internal/jsonl"
	"github.com/ai-workkit/bot-record/record"
	"github.com/ai-workkit/bot-record/usage"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// output은 -json의 출력이다.
type output struct {
	By           string `json:"by"`
	InvalidLines int    `json:"invalid_lines"` // 읽지 못해 합에서 빠진 줄
	usage.Report
}

// run은 종료 코드를 돌려준다. 0: 모두 더함, 1: 합에서 빠진 줄이 있음, 2: 옵션 오류, 파일을 읽지 못함, 출력 실패.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("botrecord-usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	by := fs.String("by", "week", "기간. day(UTC 하루)나 week(ISO 주)")
	sinceDay := fs.String("since", "", "이 날(UTC, YYYY-MM-DD)부터 시작한 실행만 셈")
	untilDay := fs.String("until", "", "이 날(UTC, YYYY-MM-DD)까지 시작한 실행만 셈")
	asJSON := fs.Bool("json", false, "JSON으로 출력")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	period, ok := map[string]func(time.Time) string{"day": usage.Day, "week": usage.Week}[*by]
	if !ok {
		say(stderr, "-by는 day나 week: %q\n", *by)
		return 2
	}
	since, err1 := parseDay("-since", *sinceDay)
	until, err2 := parseDay("-until", *untilDay)
	if err := errors.Join(err1, err2); err != nil {
		say(stderr, "%v\n", err)
		return 2
	}
	if !until.IsZero() {
		if until.Before(since) {
			say(stderr, "-until이 -since보다 앞임\n")
			return 2
		}
		until = until.AddDate(0, 0, 1)
	}

	var set usage.Set
	invalid := 0
	read := func(name string, r io.Reader) error {
		return jsonl.Each(r, func(n int, data []byte) error {
			rec, err := record.DecodeRun(bytes.NewReader(data))
			if err == nil {
				err = set.Add(rec)
			}
			if err != nil {
				invalid++
				say(stderr, "%s %d번째 줄: %s\n", name, n, strings.ReplaceAll(err.Error(), "\n", "; "))
			}
			return nil
		})
	}
	if err := readAll(fs.Args(), stdin, read); err != nil {
		say(stderr, "읽기 실패: %v\n", err)
		return 2
	}

	report := set.Report(period, since, until)
	write := writeTable
	if *asJSON {
		write = func(w io.Writer, r usage.Report) error {
			return json.NewEncoder(w).Encode(output{*by, invalid, r})
		}
	}
	if err := write(stdout, report); err != nil {
		say(stderr, "출력 실패: %v\n", err)
		return 2
	}
	if invalid > 0 {
		say(stderr, "합에서 빠진 줄 %d개\n", invalid)
		return 1
	}
	return 0
}

// parseDay는 빈 값이면 0인 시각을 준다.
func parseDay(name, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s 형식은 YYYY-MM-DD: %q", name, s)
	}
	return t, nil
}

// readAll은 파일을 차례로 읽는다. 파일을 주지 않으면 표준 입력을 읽는다.
func readAll(paths []string, stdin io.Reader, read func(string, io.Reader) error) error {
	if len(paths) == 0 {
		return read("표준 입력", stdin)
	}
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		if err := errors.Join(read(path, f), f.Close()); err != nil {
			return err
		}
	}
	return nil
}

func writeTable(w io.Writer, r usage.Report) error {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	say(tw, "period\tbot\truns\tnot_success\tinput_tokens\toutput_tokens\ttokens_unknown\tcost_usd\tcost_unknown\n")
	for _, row := range r.Rows {
		say(tw, "%s\t%s\t%s\n", row.Period, row.Bot, cells(row.Counts))
	}
	say(tw, "total\t\t%s\n", cells(r.Total))
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := buf.WriteTo(w)
	return err
}

// cells는 모두 모르는 값을 0이 아니라 -로 적는다.
func cells(c usage.Counts) string {
	input, output, cost := fmt.Sprint(c.InputTokens), fmt.Sprint(c.OutputTokens), fmt.Sprintf("%.4f", c.CostUSD)
	if c.TokensUnknown > 0 && c.InputTokens+c.OutputTokens == 0 {
		input, output = "-", "-"
	}
	if c.CostUnknown > 0 && c.CostUSD == 0 {
		cost = "-"
	}
	return fmt.Sprintf("%d\t%d\t%s\t%s\t%d\t%s\t%d", c.Runs, c.NotSuccess, input, output, c.TokensUnknown, cost, c.CostUnknown)
}

// say는 터미널이나 메모리에 쓴다. 터미널에 쓰는 실패는 달리 알릴 곳이 없어 버린다.
func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
