// Package recipe parses and validates the .esteira.yml file committed in each repository.
//
// The recipe is read from the commit being built, never from a working tree, so the
// tree SHA alone identifies both the source and the pipeline definition.
package recipe

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// FileName is the recipe path at the repository root.
const FileName = ".esteira.yml"

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	secretRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	memRe     = regexp.MustCompile(`^[0-9]+[kmgKMG]?$`)
	platRe    = regexp.MustCompile(`^(linux|darwin)/(amd64|arm64)$`)
	formulaRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// Trigger selects the refs a job or deploy reacts to. Patterns use path.Match
// semantics, so "feat/*" matches "feat/x" but not "feat/x/y".
type Trigger struct {
	Branches []string `yaml:"branches"`
	Tags     []string `yaml:"tags"`
}

// Step is one named stage of a job, shown with its own status, duration and log.
type Step struct {
	Name string `yaml:"name"`
	Run  string `yaml:"run"`
}

// Job builds and tests the source. Jobs never receive secrets.
type Job struct {
	Platform  string   `yaml:"platform"`
	Image     string   `yaml:"image"`
	Run       string   `yaml:"run"`
	Steps     []Step   `yaml:"steps"`
	Reports   []string `yaml:"reports"`
	Caches    []string `yaml:"caches"`
	Artifacts []string `yaml:"artifacts"`
	Network   *bool    `yaml:"network"`
	CPUs      float64  `yaml:"cpus"`
	Memory    string   `yaml:"memory"`
	Timeout   string   `yaml:"timeout"`
	On        *Trigger `yaml:"on"`
}

// Needs lists the jobs a deploy depends on. In YAML it is a job name or a list of names.
type Needs []string

// UnmarshalYAML accepts `needs: ci` and `needs: [ci, mac]`.
func (n *Needs) UnmarshalYAML(v *yaml.Node) error {
	switch v.Kind {
	case yaml.ScalarNode:
		var s string
		if err := v.Decode(&s); err != nil {
			return err
		}
		*n = Needs{s}
		return nil
	case yaml.SequenceNode:
		var l []string
		if err := v.Decode(&l); err != nil {
			return err
		}
		*n = l
		return nil
	}
	return fmt.Errorf("line %d: needs must be a job name or a list of job names", v.Line)
}

// Deploy publishes the artifacts of successful jobs. It is the only stage that
// receives secrets, and it needs an explicit trigger.
type Deploy struct {
	Needs    Needs    `yaml:"needs"`
	Platform string   `yaml:"platform"`
	Image    string   `yaml:"image"`
	Run      string   `yaml:"run"`
	Steps    []Step   `yaml:"steps"`
	Secrets  []string `yaml:"secrets"`
	Network  *bool    `yaml:"network"`
	Timeout  string   `yaml:"timeout"`
	On       *Trigger `yaml:"on"`
}

// Asset is one platform binary of a Homebrew formula, taken from a job's artifacts.
type Asset struct {
	Job  string `yaml:"job"`
	Path string `yaml:"path"`
}

// Formula publishes a binary to the server's Homebrew tap when a matching tag is green.
type Formula struct {
	Name     string           `yaml:"name"`
	Desc     string           `yaml:"desc"`
	Homepage string           `yaml:"homepage"`
	License  string           `yaml:"license"`
	Bin      string           `yaml:"bin"`
	Assets   map[string]Asset `yaml:"assets"` // platform -> asset
	On       *Trigger         `yaml:"on"`
}

// Recipe is the parsed .esteira.yml.
type Recipe struct {
	Version  int               `yaml:"version"`
	Jobs     map[string]Job    `yaml:"jobs"`
	Deploy   map[string]Deploy `yaml:"deploy"`
	Homebrew []Formula         `yaml:"homebrew"`
}

// Parse decodes and validates a recipe. Unknown keys are rejected so typos fail loudly.
func Parse(data []byte) (*Recipe, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var r Recipe
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	return &r, nil
}

func (r *Recipe) validate() error {
	if r.Version != 1 {
		return errors.New("version must be 1")
	}
	if len(r.Jobs) == 0 {
		return errors.New("at least one job is required")
	}
	for name, j := range r.Jobs {
		if !nameRe.MatchString(name) {
			return fmt.Errorf("job %q: invalid name", name)
		}
		if err := validateExec(j.Platform, j.Image, j.Run, j.Steps, j.Timeout); err != nil {
			return fmt.Errorf("job %q: %w", name, err)
		}
		for _, rp := range j.Reports {
			if err := validateRelPath(rp); err != nil {
				return fmt.Errorf("job %q: report %q: %w", name, rp, err)
			}
		}
		if j.Memory != "" && !memRe.MatchString(j.Memory) {
			return fmt.Errorf("job %q: invalid memory %q", name, j.Memory)
		}
		if j.CPUs < 0 {
			return fmt.Errorf("job %q: cpus must be positive", name)
		}
		for _, c := range j.Caches {
			if !path.IsAbs(c) || path.Clean(c) != c || c == "/" {
				return fmt.Errorf("job %q: cache %q must be a clean absolute path", name, c)
			}
		}
		for _, a := range j.Artifacts {
			if err := validateRelPath(a); err != nil {
				return fmt.Errorf("job %q: artifact %q: %w", name, a, err)
			}
		}
	}
	for name, d := range r.Deploy {
		if !nameRe.MatchString(name) {
			return fmt.Errorf("deploy %q: invalid name", name)
		}
		if len(d.Needs) == 0 {
			return fmt.Errorf("deploy %q: needs at least one job", name)
		}
		seen := map[string]bool{}
		for _, n := range d.Needs {
			if _, ok := r.Jobs[n]; !ok {
				return fmt.Errorf("deploy %q: needs unknown job %q", name, n)
			}
			if seen[n] {
				return fmt.Errorf("deploy %q: job %q listed twice in needs", name, n)
			}
			seen[n] = true
		}
		if d.On == nil || (len(d.On.Branches) == 0 && len(d.On.Tags) == 0) {
			return fmt.Errorf("deploy %q: an explicit on.branches or on.tags is required", name)
		}
		if err := validateExec(d.Platform, d.Image, d.Run, d.Steps, d.Timeout); err != nil {
			return fmt.Errorf("deploy %q: %w", name, err)
		}
		for _, s := range d.Secrets {
			if !secretRe.MatchString(s) {
				return fmt.Errorf("deploy %q: invalid secret name %q", name, s)
			}
		}
	}
	seen := map[string]bool{}
	for _, f := range r.Homebrew {
		if !formulaRe.MatchString(f.Name) || seen[f.Name] {
			return fmt.Errorf("homebrew %q: invalid or duplicate name", f.Name)
		}
		seen[f.Name] = true
		if f.Bin != "" && !formulaRe.MatchString(f.Bin) {
			return fmt.Errorf("homebrew %q: invalid bin", f.Name)
		}
		if f.On == nil || len(f.On.Tags) == 0 {
			return fmt.Errorf("homebrew %q: on.tags is required (versions come from tags)", f.Name)
		}
		if len(f.Assets) == 0 {
			return fmt.Errorf("homebrew %q: at least one asset is required", f.Name)
		}
		for plat, a := range f.Assets {
			if !platRe.MatchString(plat) {
				return fmt.Errorf("homebrew %q: invalid platform %q", f.Name, plat)
			}
			j, ok := r.Jobs[a.Job]
			if !ok || PlatformOf(j.Platform) != plat {
				return fmt.Errorf("homebrew %q: asset %s needs a job with platform %s", f.Name, plat, plat)
			}
			if err := validateRelPath(a.Path); err != nil {
				return fmt.Errorf("homebrew %q: asset path: %w", f.Name, err)
			}
		}
		for _, s := range []string{f.Desc, f.Homepage, f.License} {
			if strings.ContainsAny(s, "\"\\#{}\n") || len(s) > 200 {
				return fmt.Errorf("homebrew %q: desc/homepage/license must be plain text", f.Name)
			}
		}
	}
	return nil
}

func validateExec(platform, image, run string, steps []Step, timeout string) error {
	if platform != "" && !platRe.MatchString(platform) {
		return fmt.Errorf("invalid platform %q (want linux|darwin/amd64|arm64)", platform)
	}
	switch {
	case strings.TrimSpace(run) == "" && len(steps) == 0:
		return errors.New("run or steps is required")
	case strings.TrimSpace(run) != "" && len(steps) > 0:
		return errors.New("use either run or steps, not both")
	}
	for i, st := range steps {
		if strings.TrimSpace(st.Name) == "" || len(st.Name) > 80 || strings.ContainsAny(st.Name, "\n\r") {
			return fmt.Errorf("step %d: name is required (one line, up to 80 chars)", i+1)
		}
		if strings.TrimSpace(st.Run) == "" {
			return fmt.Errorf("step %q: run is required", st.Name)
		}
	}
	if strings.HasPrefix(platform, "darwin/") {
		if image != "" {
			return errors.New("darwin jobs run natively and cannot set image")
		}
	} else if strings.TrimSpace(image) == "" {
		return errors.New("image is required for linux jobs")
	}
	if timeout != "" {
		if d, err := time.ParseDuration(timeout); err != nil || d <= 0 || d > 12*time.Hour {
			return fmt.Errorf("invalid timeout %q", timeout)
		}
	}
	return nil
}

func validateRelPath(p string) error {
	if p == "" || path.IsAbs(p) || strings.Contains(p, `\`) {
		return errors.New("must be a relative path")
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return errors.New("must stay inside the workspace")
	}
	return nil
}

// Matches reports whether a trigger accepts the full ref name (refs/heads/x, refs/tags/y).
// A nil trigger on a job accepts every branch and tag.
func Matches(t *Trigger, ref string) bool {
	if t == nil {
		return strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/")
	}
	if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return anyMatch(t.Branches, b)
	}
	if tag, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		return anyMatch(t.Tags, tag)
	}
	return false
}

func anyMatch(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, err := path.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}

// HostPlatform is the native platform of this binary.
func HostPlatform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// PlatformOf returns the effective platform: linux jobs default to linux/<host arch>.
func PlatformOf(p string) string {
	if p != "" {
		return p
	}
	return "linux/" + runtime.GOARCH
}

// Timeout returns the parsed timeout or the fallback.
func Timeout(s string, fallback time.Duration) time.Duration {
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d
	}
	return fallback
}

// NetworkEnabled defaults to true: most builds download dependencies.
func NetworkEnabled(n *bool) bool { return n == nil || *n }

// JobNames returns job names sorted for stable output.
func (r *Recipe) JobNames() []string {
	out := make([]string, 0, len(r.Jobs))
	for n := range r.Jobs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// DeployNames returns deploy names sorted for stable output.
func (r *Recipe) DeployNames() []string {
	out := make([]string, 0, len(r.Deploy))
	for n := range r.Deploy {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// StepsOf normalizes run/steps into a step list (a plain run is one step named "run").
func StepsOf(run string, steps []Step) []Step {
	if len(steps) > 0 {
		return steps
	}
	return []Step{{Name: "run", Run: run}}
}

// StepNames lists the step names of a run/steps pair.
func StepNames(run string, steps []Step) []string {
	out := []string{}
	for _, s := range StepsOf(run, steps) {
		out = append(out, s.Name)
	}
	return out
}

// Script wraps the steps in a POSIX sh script that prints a marker line before and
// after each step: "##[esteira-step <index> start|end <exit> <unix-seconds>]".
// Each step runs in its own subshell with errexit; the first failing step stops the job.
func Script(run string, steps []Step) string {
	var b strings.Builder
	// The runner starts sh with -e; turn it off so a failing step reports its exit code.
	b.WriteString("set +e\n")
	b.WriteString("__es() { printf '\\n##[esteira-step %s %s %s %s]\\n' \"$1\" \"$2\" \"$3\" \"$(date +%s)\"; }\n")
	// Subtasks inside a step: esteira_group "Nome" … esteira_endgroup (nesting up to 3).
	b.WriteString("esteira_group() { printf '\\n##[esteira-group %s %s]\\n' \"$(date +%s)\" \"$*\"; }\n")
	b.WriteString("esteira_endgroup() { printf '\\n##[esteira-endgroup %s]\\n' \"$(date +%s)\"; }\n")
	for i, st := range StepsOf(run, steps) {
		fmt.Fprintf(&b, "__es %d start 0\n(\nset -e\n%s\n)\n__rc=$?\n__es %d end $__rc\n[ $__rc -eq 0 ] || exit $__rc\n", i, strings.TrimRight(st.Run, "\n"), i)
	}
	return b.String()
}
