package cli

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

var stepMarkerRe = regexp.MustCompile(`^##\[esteira-step (\d+) (start|end) (-?\d+) (\d+)\]$`)

// stepWriter prints job output to a terminal, replacing step markers with
// readable headers. The raw stream (with markers) still goes to the report log.
type stepWriter struct {
	w      io.Writer
	names  []string
	buf    bytes.Buffer
	starts map[int]int64
}

func newStepWriter(w io.Writer, names []string) *stepWriter {
	return &stepWriter{w: w, names: names, starts: map[int]int64{}}
}

func (s *stepWriter) Write(p []byte) (int, error) {
	s.buf.Write(p)
	for {
		line, err := s.buf.ReadBytes('\n')
		if err != nil {
			s.buf.Write(line) // incomplete line: keep for later
			return len(p), nil
		}
		s.line(line)
	}
}

func (s *stepWriter) line(line []byte) {
	m := stepMarkerRe.FindSubmatch(bytes.TrimRight(line, "\r\n"))
	if m == nil {
		_, _ = s.w.Write(line)
		return
	}
	i, _ := strconv.Atoi(string(m[1]))
	ts, _ := strconv.ParseInt(string(m[4]), 10, 64)
	name := fmt.Sprintf("step %d", i+1)
	if i >= 0 && i < len(s.names) {
		name = s.names[i]
	}
	if string(m[2]) == "start" {
		s.starts[i] = ts
		fmt.Fprintf(s.w, "\033[1m▸ %s\033[0m\n", name)
		return
	}
	took := ts - s.starts[i]
	if code := string(m[3]); code != "0" {
		fmt.Fprintf(s.w, "\033[31m✗ %s falhou (saída %s, %ds)\033[0m\n", name, code, took)
	} else {
		fmt.Fprintf(s.w, "\033[32m✓ %s (%ds)\033[0m\n", name, took)
	}
}

// Flush writes any trailing partial line.
func (s *stepWriter) Flush() {
	if s.buf.Len() > 0 {
		_, _ = s.w.Write(s.buf.Bytes())
		s.buf.Reset()
	}
}
