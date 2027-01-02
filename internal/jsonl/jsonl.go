// Package jsonl은 JSON Lines를 한 줄씩 읽는다.
package jsonl

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// Each는 빈 줄을 뺀 줄마다 fn을 부른다. 줄 번호는 빈 줄도 센다.
func Each(r io.Reader, fn func(n int, data []byte) error) error {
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
