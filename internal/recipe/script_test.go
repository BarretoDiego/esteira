package recipe

import (
	"os/exec"
	"strings"
	"testing"
)

func TestScriptMarkersAndFailFast(t *testing.T) {
	sc := Script("", []Step{{Name: "a", Run: "echo one"}, {Name: "b", Run: "false\necho never"}, {Name: "c", Run: "echo three"}})
	out, err := exec.Command("/bin/sh", "-ec", sc).CombinedOutput()
	if err == nil {
		t.Fatal("expected failure")
	}
	s := string(out)
	for _, want := range []string{"##[esteira-step 0 start 0 ", "one", "##[esteira-step 0 end 0 ", "##[esteira-step 1 end 1 "} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "never") || strings.Contains(s, "three") {
		t.Fatalf("ran past failing step:\n%s", s)
	}
}

func TestScriptGroupHelpers(t *testing.T) {
	sc := Script("", []Step{{Name: "a", Run: "esteira_group Instalar dependências\necho dentro\nesteira_endgroup"}})
	out, err := exec.Command("/bin/sh", "-ec", sc).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s := string(out)
	for _, want := range []string{"\n##[esteira-group ", " Instalar dependências]\n", "dentro\n", "\n##[esteira-endgroup "} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
}

func TestStepsXorRun(t *testing.T) {
	if _, err := Parse([]byte("version: 1\njobs:\n  ci:\n    image: a\n    run: x\n    steps: [{name: s, run: y}]\n")); err == nil {
		t.Fatal("run and steps together must fail")
	}
	r, err := Parse([]byte("version: 1\njobs:\n  ci:\n    image: a\n    steps: [{name: Testes, run: y}, {name: Build, run: z}]\n    reports: [out/junit.xml]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(StepNames(r.Jobs["ci"].Run, r.Jobs["ci"].Steps), ","); got != "Testes,Build" {
		t.Fatal(got)
	}
}

func TestHomebrewValidation(t *testing.T) {
	base := "version: 1\njobs:\n  mac: {platform: darwin/arm64, run: x, artifacts: [dist]}\n"
	ok := base + "homebrew:\n  - name: tool\n    bin: tool\n    on: {tags: ['v*']}\n    assets:\n      darwin/arm64: {job: mac, path: dist/tool}\n"
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"no tags":       base + "homebrew:\n  - {name: tool, assets: {darwin/arm64: {job: mac, path: dist/t}}, on: {branches: [main]}}\n",
		"wrong plat":    base + "homebrew:\n  - {name: tool, assets: {linux/amd64: {job: mac, path: dist/t}}, on: {tags: ['v*']}}\n",
		"ruby inject":   base + "homebrew:\n  - {name: tool, desc: 'x\" ; system \"rm', assets: {darwin/arm64: {job: mac, path: dist/t}}, on: {tags: ['v*']}}\n",
		"escaping path": base + "homebrew:\n  - {name: tool, assets: {darwin/arm64: {job: mac, path: ../t}}, on: {tags: ['v*']}}\n",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
