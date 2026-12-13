package recipe

import (
	"strings"
	"testing"
)

const valid = `
version: 1
jobs:
  ci:
    platform: linux/amd64
    image: golang:1.24-bookworm
    run: go test ./...
    caches: [/go/pkg/mod, /root/.cache/go-build]
    artifacts: [dist]
  mac:
    platform: darwin/arm64
    run: make app
deploy:
  prod:
    needs: ci
    image: alpine:3.20
    run: ./deploy.sh
    secrets: [ssh_key]
    on: {branches: [main]}
`

func TestParseValid(t *testing.T) {
	r, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.JobNames(), ","); got != "ci,mac" {
		t.Fatalf("jobs = %s", got)
	}
	if got := strings.Join(r.Deploy["prod"].Needs, ","); got != "ci" {
		t.Fatalf("needs = %s", got)
	}
}

func TestParseNeedsList(t *testing.T) {
	src := strings.Replace(valid, "needs: ci", "needs: [ci, mac]", 1)
	r, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.Deploy["prod"].Needs, ","); got != "ci,mac" {
		t.Fatalf("needs = %s", got)
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]string{
		"unknown key":       "version: 1\njobs:\n  ci: {image: a, run: b, imagee: c}\n",
		"no image":          "version: 1\njobs:\n  ci: {run: b}\n",
		"darwin image":      "version: 1\njobs:\n  ci: {platform: darwin/arm64, image: a, run: b}\n",
		"escape artifact":   "version: 1\njobs:\n  ci: {image: a, run: b, artifacts: [../x]}\n",
		"relative cache":    "version: 1\njobs:\n  ci: {image: a, run: b, caches: [tmp]}\n",
		"deploy no on":      "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {needs: ci, image: a, run: b}\n",
		"deploy bad needs":  "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {needs: x, image: a, run: b, on: {branches: [main]}}\n",
		"needs empty list":  "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {needs: [], image: a, run: b, on: {branches: [main]}}\n",
		"needs missing":     "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {image: a, run: b, on: {branches: [main]}}\n",
		"needs bad in list": "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {needs: [ci, x], image: a, run: b, on: {branches: [main]}}\n",
		"needs duplicate":   "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {needs: [ci, ci], image: a, run: b, on: {branches: [main]}}\n",
		"needs map":         "version: 1\njobs:\n  ci: {image: a, run: b}\ndeploy:\n  p: {needs: {a: b}, image: a, run: b, on: {branches: [main]}}\n",
		"bad version":       "version: 2\njobs:\n  ci: {image: a, run: b}\n",
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestMatches(t *testing.T) {
	tr := &Trigger{Branches: []string{"main", "feat/*"}, Tags: []string{"v*"}}
	for ref, want := range map[string]bool{
		"refs/heads/main":     true,
		"refs/heads/feat/x":   true,
		"refs/heads/feat/x/y": false,
		"refs/heads/dev":      false,
		"refs/tags/v1.2.0":    true,
		"refs/tags/nightly":   false,
		"refs/notes/commits":  false,
	} {
		if got := Matches(tr, ref); got != want {
			t.Errorf("%s: got %v", ref, got)
		}
	}
	if !Matches(nil, "refs/heads/anything") || Matches(nil, "refs/notes/x") {
		t.Error("nil trigger semantics")
	}
}
