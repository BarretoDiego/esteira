// Package report turns run output into structure: step timings from the log markers
// written by recipe.Script, and test summaries from JUnit XML files.
package report

import (
	"bufio"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Step statuses.
const (
	StepPending = "pending"
	StepRunning = "running"
	StepSuccess = "success"
	StepFailed  = "failed"
)

// Step is one step of a run as observed in its log.
type Step struct {
	Index      int    `json:"index"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exitCode"`
	StartedAt  int64  `json:"startedAt,omitempty"`  // unix seconds
	FinishedAt int64  `json:"finishedAt,omitempty"` // unix seconds
	Offset     int64  `json:"offset"`               // log byte range of the step output
	Length     int64  `json:"length"`
	// Groups are the subtasks a step printed (`esteira_group`, `::group::`).
	Groups []Group `json:"groups,omitempty"`
}

// Group is a named, possibly nested section of a step's output, opened with
// `##[esteira-group <unix> <name>]` (or GitHub's `::group::<name>`) and closed with
// `##[esteira-endgroup <unix>]` (or `::endgroup::`).
type Group struct {
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	StartedAt  int64   `json:"startedAt,omitempty"`
	FinishedAt int64   `json:"finishedAt,omitempty"`
	Offset     int64   `json:"offset"`
	Length     int64   `json:"length"`
	Groups     []Group `json:"groups,omitempty"`
}

// MaxGroupDepth bounds group nesting; deeper groups are folded into their parent.
const MaxGroupDepth = 3

var (
	markerRe     = regexp.MustCompile(`^##\[esteira-step (\d+) (start|end) (-?\d+) (\d+)\]$`)
	groupRe      = regexp.MustCompile(`^##\[esteira-group (\d+) (.+)\]$`)
	endGroupRe   = regexp.MustCompile(`^##\[esteira-endgroup (\d+)\]$`)
	ghGroupRe    = regexp.MustCompile(`^::group::(.*)$`)
	ghEndGroupRe = regexp.MustCompile(`^::endgroup::$`)
)

type groupNode struct {
	g    Group
	kids []*groupNode
}

func (n *groupNode) tree() Group {
	g := n.g
	for _, k := range n.kids {
		g.Groups = append(g.Groups, k.tree())
	}
	return g
}

// groupState tracks the groups of the step being read.
type groupState struct {
	roots   []*groupNode
	stack   []*groupNode
	ignored int // opens past MaxGroupDepth, so their ends are ignored too
}

func (gs *groupState) open(name string, ts, offset int64) {
	if len(gs.stack) >= MaxGroupDepth {
		gs.ignored++
		return
	}
	name = strings.TrimSpace(name)
	if len(name) > 120 {
		name = name[:120]
	}
	if name == "" {
		name = "(sem nome)"
	}
	n := &groupNode{g: Group{Name: name, Status: StepRunning, StartedAt: ts, Offset: offset}}
	if len(gs.stack) == 0 {
		gs.roots = append(gs.roots, n)
	} else {
		p := gs.stack[len(gs.stack)-1]
		p.kids = append(p.kids, n)
	}
	gs.stack = append(gs.stack, n)
}

func (gs *groupState) close(ts, end int64) {
	if gs.ignored > 0 {
		gs.ignored--
		return
	}
	if len(gs.stack) == 0 {
		return
	}
	n := gs.stack[len(gs.stack)-1]
	gs.stack = gs.stack[:len(gs.stack)-1]
	n.g.Status, n.g.FinishedAt, n.g.Length = StepSuccess, ts, max(end-n.g.Offset, 0)
}

// finish auto-closes the groups still open when the step ended, with the step's
// status. When a step fails after closing all its groups, its last group is the
// one marked failed.
func (gs *groupState) finish(ts, end int64, status string) {
	auto := len(gs.stack) > 0
	for i := len(gs.stack) - 1; i >= 0; i-- {
		n := gs.stack[i]
		n.g.Status, n.g.FinishedAt, n.g.Length = status, ts, max(end-n.g.Offset, 0)
	}
	gs.stack, gs.ignored = nil, 0
	if status == StepFailed && !auto && len(gs.roots) > 0 {
		gs.roots[len(gs.roots)-1].g.Status = StepFailed
	}
}

func (gs *groupState) groups(end int64) []Group {
	for _, n := range gs.stack { // still running: grow to the end of the log
		n.g.Length = max(end-n.g.Offset, 0)
	}
	var out []Group
	for _, n := range gs.roots {
		out = append(out, n.tree())
	}
	return out
}

// Steps scans a log for step markers. names are the declared steps, so steps
// that never started are reported as pending. Output before the first marker
// (the runner preamble) belongs to no step.
func Steps(r io.Reader, names []string) []Step {
	steps := make([]Step, len(names))
	for i, n := range names {
		steps[i] = Step{Index: i, Name: n, Status: StepPending}
	}
	br := bufio.NewReaderSize(r, 64<<10)
	var off, lastTS int64
	cur := -1 // step being read
	var gs groupState
	for {
		line, err := br.ReadString('\n')
		lineLen := int64(len(line))
		text := strings.TrimRight(line, "\r\n")
		if m := markerRe.FindStringSubmatch(text); m != nil {
			i, _ := strconv.Atoi(m[1])
			ts, _ := strconv.ParseInt(m[4], 10, 64)
			lastTS = ts
			if i >= 0 && i < len(steps) {
				s := &steps[i]
				if m[2] == "start" {
					s.Status, s.StartedAt, s.Offset = StepRunning, ts, off+lineLen
					cur, gs = i, groupState{}
				} else {
					s.ExitCode, _ = strconv.Atoi(m[3])
					s.FinishedAt = ts
					s.Length = max(off-s.Offset, 0)
					s.Status = StepSuccess
					if s.ExitCode != 0 {
						s.Status = StepFailed
					}
					if cur == i {
						gs.finish(ts, off, s.Status)
						s.Groups = gs.groups(off)
						cur, gs = -1, groupState{}
					}
				}
			}
		} else if cur >= 0 {
			if m := groupRe.FindStringSubmatch(text); m != nil {
				lastTS, _ = strconv.ParseInt(m[1], 10, 64)
				gs.open(m[2], lastTS, off+lineLen)
			} else if m := endGroupRe.FindStringSubmatch(text); m != nil {
				lastTS, _ = strconv.ParseInt(m[1], 10, 64)
				gs.close(lastTS, off)
			} else if m := ghGroupRe.FindStringSubmatch(text); m != nil {
				gs.open(m[1], lastTS, off+lineLen)
			} else if ghEndGroupRe.MatchString(text) {
				gs.close(lastTS, off)
			}
		}
		off += lineLen
		if err != nil {
			break
		}
	}
	if cur >= 0 {
		steps[cur].Groups = gs.groups(off)
	}
	for i := range steps {
		if steps[i].Status == StepRunning {
			steps[i].Length = off - steps[i].Offset
		}
	}
	return steps
}

// CurrentGroup is the innermost running group of the running step, if any.
func CurrentGroup(steps []Step) string {
	for _, s := range steps {
		if s.Status != StepRunning {
			continue
		}
		name := ""
		gs := s.Groups
		for len(gs) > 0 {
			last := gs[len(gs)-1]
			if last.Status != StepRunning {
				break
			}
			name, gs = last.Name, last.Groups
		}
		return name
	}
	return ""
}

// MarkInterrupted turns running steps and groups into failed ones for a run that has ended.
func MarkInterrupted(steps []Step) {
	for i := range steps {
		if steps[i].Status == StepRunning {
			steps[i].Status = StepFailed
		}
		markGroups(steps[i].Groups)
	}
}

func markGroups(gs []Group) {
	for i := range gs {
		if gs[i].Status == StepRunning {
			gs[i].Status = StepFailed
		}
		markGroups(gs[i].Groups)
	}
}

// TestCase is a failed test kept for display.
type TestCase struct {
	Suite   string `json:"suite"`
	Name    string `json:"name"`
	Message string `json:"message,omitempty"`
}

// Summary aggregates every JUnit file of a run.
type Summary struct {
	Files    int        `json:"files"`
	Tests    int        `json:"tests"`
	Failures int        `json:"failures"`
	Errors   int        `json:"errors"`
	Skipped  int        `json:"skipped"`
	TimeMs   int64      `json:"timeMs"`
	Failed   []TestCase `json:"failed,omitempty"`
}

type junitCase struct {
	Name      string    `xml:"name,attr"`
	Classname string    `xml:"classname,attr"`
	Time      string    `xml:"time,attr"`
	Failure   *junitMsg `xml:"failure"`
	Error     *junitMsg `xml:"error"`
	Skipped   *junitMsg `xml:"skipped"`
}

type junitMsg struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

type junitSuite struct {
	Name   string       `xml:"name,attr"`
	Cases  []junitCase  `xml:"testcase"`
	Suites []junitSuite `xml:"testsuite"`
}

const maxFailed = 50

// Find returns files under root whose slash-relative path matches one of the
// patterns (path.Match; a "**/" prefix matches any directory depth).
func Find(root string, patterns []string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		for _, pat := range patterns {
			if match(pat, rel) {
				out = append(out, p)
				break
			}
		}
		return nil
	})
	return out, err
}

func match(pat, rel string) bool {
	if rest, ok := strings.CutPrefix(pat, "**/"); ok {
		parts := strings.Split(rel, "/")
		for i := range parts {
			if ok, _ := path.Match(rest, strings.Join(parts[i:], "/")); ok {
				return true
			}
		}
		return false
	}
	ok, _ := path.Match(pat, rel)
	return ok
}

// ParseJUnit reads JUnit XML files (testsuites or testsuite roots) into one summary.
func ParseJUnit(files []string) (*Summary, error) {
	if len(files) == 0 {
		return nil, nil
	}
	sum := &Summary{}
	var errs []error
	for _, f := range files {
		data, err := readLimited(f, 32<<20)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var root struct {
			XMLName xml.Name
			junitSuite
		}
		if err := xml.Unmarshal(data, &root); err != nil {
			errs = append(errs, err)
			continue
		}
		sum.Files++
		if root.XMLName.Local == "testsuite" {
			addSuite(sum, root.junitSuite)
		} else {
			for _, s := range root.Suites {
				addSuite(sum, s)
			}
		}
	}
	if sum.Files == 0 {
		return nil, errors.Join(errs...)
	}
	return sum, nil
}

func addSuite(sum *Summary, s junitSuite) {
	for _, c := range s.Cases {
		sum.Tests++
		if t, err := strconv.ParseFloat(c.Time, 64); err == nil {
			sum.TimeMs += int64(t * 1000)
		}
		var msg *junitMsg
		switch {
		case c.Failure != nil:
			sum.Failures++
			msg = c.Failure
		case c.Error != nil:
			sum.Errors++
			msg = c.Error
		case c.Skipped != nil:
			sum.Skipped++
		}
		if msg != nil && len(sum.Failed) < maxFailed {
			text := strings.TrimSpace(msg.Message)
			if text == "" {
				text = strings.TrimSpace(msg.Body)
			}
			if len(text) > 500 {
				text = text[:500]
			}
			suite := s.Name
			if suite == "" {
				suite = c.Classname
			}
			sum.Failed = append(sum.Failed, TestCase{Suite: suite, Name: c.Name, Message: text})
		}
	}
	for _, sub := range s.Suites {
		addSuite(sum, sub)
	}
}

func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max))
}
