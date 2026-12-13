package runner

import (
	"bytes"
	"strings"
	"testing"
)

func TestDockerArgsHardening(t *testing.T) {
	args := strings.Join(DockerArgs(Spec{
		RunID: "abc", Repo: "demo", Platform: "linux/amd64", Image: "golang:1.24",
		Script: "go test ./...", Workspace: "/w", Caches: []string{"/go/pkg/mod"}, Network: true,
		Env: map[string]string{"CI": "true"},
	}, Limits{CPUs: 8, Memory: "8g"}), " ")
	for _, want := range []string{
		"--cap-drop ALL", "no-new-privileges=true", "--pids-limit 4096", "--network bridge",
		"--cpus 8", "--memory 8g", "-v /w:/workspace", "dst=/go/pkg/mod", "-e CI=true",
		"--entrypoint /bin/sh golang:1.24 -ec go test ./...",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	for _, bad := range []string{"--privileged", "docker.sock", "SYS_ADMIN", "NET_RAW", "/run/secrets"} {
		if strings.Contains(args, bad) {
			t.Errorf("unexpected %q", bad)
		}
	}
}

func TestDockerArgsNoNetworkAndSecrets(t *testing.T) {
	args := strings.Join(DockerArgs(Spec{RunID: "x", Repo: "r", Platform: "linux/arm64", Image: "i", Script: "s",
		Workspace: "/w", SecretsDir: "/s"}, Limits{}), " ")
	if !strings.Contains(args, "--network none") || !strings.Contains(args, "src=/s,dst=/run/secrets,readonly") {
		t.Fatal(args)
	}
}

func TestCacheVolumeScoped(t *testing.T) {
	a := CacheVolume("a", "linux/amd64", "/go/pkg/mod")
	if a == CacheVolume("b", "linux/amd64", "/go/pkg/mod") || a == CacheVolume("a", "linux/arm64", "/go/pkg/mod") {
		t.Fatal("cache volumes must differ per repo and platform")
	}
}

func TestCappedWriter(t *testing.T) {
	var b bytes.Buffer
	w := &CappedWriter{W: &b, Max: 5}
	n, err := w.Write([]byte("hello world"))
	if err != nil || n != 11 {
		t.Fatal(n, err)
	}
	_, _ = w.Write([]byte("more"))
	if !strings.HasPrefix(b.String(), "hello") || !strings.Contains(b.String(), "truncated") {
		t.Fatal(b.String())
	}
}
