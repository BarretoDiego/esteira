package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSteps(t *testing.T) {
	log := "[esteira] build x\n" +
		"\n##[esteira-step 0 start 0 100]\n" +
		"hello\n" +
		"\n##[esteira-step 0 end 0 103]\n" +
		"\n##[esteira-step 1 start 0 103]\n" +
		"boom\n" +
		"\n##[esteira-step 1 end 2 110]\n"
	steps := Steps(strings.NewReader(log), []string{"Testes", "Build", "Publicar"})
	if steps[0].Status != StepSuccess || steps[0].FinishedAt-steps[0].StartedAt != 3 {
		t.Fatalf("%+v", steps[0])
	}
	if got := log[steps[0].Offset : steps[0].Offset+steps[0].Length]; !strings.Contains(got, "hello") || strings.Contains(got, "esteira-step 0 start") {
		t.Fatalf("step 0 slice %q", got)
	}
	if steps[1].Status != StepFailed || steps[1].ExitCode != 2 || steps[2].Status != StepPending {
		t.Fatalf("%+v", steps)
	}
}

func slice(log string, g Group) string { return log[g.Offset : g.Offset+g.Length] }

func TestStepGroupsNestedAndAutoClosed(t *testing.T) {
	log := "\n##[esteira-step 0 start 0 100]\n" +
		"pre\n" +
		"##[esteira-group 101 Dependências]\n" +
		"npm ci\n" +
		"##[esteira-group 102 Cache]\n" +
		"hit\n" +
		"##[esteira-endgroup 104]\n" +
		"##[esteira-endgroup 105]\n" +
		"##[esteira-group 106 Build]\n" +
		"compilando\n" +
		"\n##[esteira-step 0 end 0 110]\n" +
		"\n##[esteira-step 1 start 0 110]\n" +
		"##[esteira-group 111 Testes]\n" +
		"ok\n" +
		"##[esteira-endgroup 112]\n" +
		"falhou depois\n" +
		"\n##[esteira-step 1 end 1 113]\n"
	steps := Steps(strings.NewReader(log), []string{"Instalar", "Testar"})
	g := steps[0].Groups
	if len(g) != 2 || g[0].Name != "Dependências" || g[0].Status != StepSuccess || g[0].StartedAt != 101 || g[0].FinishedAt != 105 {
		t.Fatalf("step 0 groups: %+v", g)
	}
	if got := slice(log, g[0]); !strings.Contains(got, "npm ci") || !strings.Contains(got, "hit") || strings.Contains(got, "Dependências") || strings.Contains(got, "endgroup 105") {
		t.Fatalf("group slice %q", got)
	}
	if len(g[0].Groups) != 1 || g[0].Groups[0].Name != "Cache" || slice(log, g[0].Groups[0]) != "hit\n" {
		t.Fatalf("nested: %+v", g[0].Groups)
	}
	// Still open when the step ended: closed with the step's status.
	if g[1].Name != "Build" || g[1].Status != StepSuccess || g[1].FinishedAt != 110 || !strings.Contains(slice(log, g[1]), "compilando") {
		t.Fatalf("auto-closed: %+v", g[1])
	}
	// The step failed after its last group closed: that group is the failed one.
	if g := steps[1].Groups; len(g) != 1 || g[0].Status != StepFailed || slice(log, g[0]) != "ok\n" {
		t.Fatalf("failed step groups: %+v", g)
	}
}

func TestStepGroupsGitHubSyntaxDepthAndLive(t *testing.T) {
	log := "\n##[esteira-step 0 start 0 200]\n" +
		"::group::Um\n" +
		"::group::Dois\n" +
		"::group::Três\n" +
		"::group::Quatro\n" +
		"fundo\n" +
		"::endgroup::\n" +
		"::endgroup::\n" +
		"::endgroup::\n" +
		"::endgroup::\n" +
		"##[esteira-group 205 Rodando]\n" +
		"::group::Interno\n" +
		"meio\n"
	steps := Steps(strings.NewReader(log), []string{"Só"})
	g := steps[0].Groups
	if len(g) != 2 || g[0].Name != "Um" || g[0].StartedAt != 200 || g[0].Status != StepSuccess {
		t.Fatalf("groups: %+v", g)
	}
	two := g[0].Groups[0]
	three := two.Groups[0]
	if two.Name != "Dois" || three.Name != "Três" || len(three.Groups) != 0 || !strings.Contains(slice(log, three), "fundo") {
		t.Fatalf("depth limit: %+v", g[0])
	}
	// Live: the step and its groups are still running and grow to the end of the log.
	if steps[0].Status != StepRunning || g[1].Status != StepRunning || g[1].Groups[0].Status != StepRunning || g[1].Groups[0].StartedAt != 205 {
		t.Fatalf("live groups: %+v", g[1])
	}
	if got := slice(log, g[1].Groups[0]); got != "meio\n" {
		t.Fatalf("live slice %q", got)
	}
	if cur := CurrentGroup(steps); cur != "Interno" {
		t.Fatalf("current group %q", cur)
	}
	MarkInterrupted(steps)
	if steps[0].Groups[1].Status != StepFailed || steps[0].Groups[1].Groups[0].Status != StepFailed || CurrentGroup(steps) != "" {
		t.Fatalf("interrupted: %+v", steps[0].Groups[1])
	}
}

func TestParseJUnit(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "a", "b", "junit.xml"), []byte(`<?xml version="1.0"?>
<testsuites><testsuite name="pkg">
 <testcase name="ok" time="0.5"/>
 <testcase name="bad" time="1"><failure message="expected 1">trace</failure></testcase>
 <testcase name="skip"><skipped/></testcase>
</testsuite></testsuites>`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "single.xml"), []byte(`<testsuite name="s"><testcase name="e"><error>panic</error></testcase></testsuite>`), 0o644)
	files, err := Find(dir, []string{"**/junit.xml", "*.xml"})
	if err != nil || len(files) != 2 {
		t.Fatalf("%v %v", files, err)
	}
	sum, err := ParseJUnit(files)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Tests != 4 || sum.Failures != 1 || sum.Errors != 1 || sum.Skipped != 1 || sum.TimeMs != 1500 || len(sum.Failed) != 2 {
		t.Fatalf("%+v", sum)
	}
}
