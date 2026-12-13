package forge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseRemote(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:BarretoDiego/homelab.git":   "github.com BarretoDiego homelab",
		"https://github.com/o/r":                    "github.com o r",
		"ssh://git@bitbucket.org/ws/repo.git":       "bitbucket.org ws repo",
		"https://user@bitbucket.org/ws/my.repo.git": "bitbucket.org ws my.repo",
	} {
		h, o, r, err := ParseRemote(url)
		if err != nil || h+" "+o+" "+r != want {
			t.Errorf("%s: %s %s %s %v", url, h, o, r, err)
		}
	}
	if _, _, _, err := ParseRemote("https://evil.example/o/r"); err == nil {
		t.Error("expected unsupported host")
	}
}

func TestPostGitHubAndBitbucket(t *testing.T) {
	var got []map[string]any
	var paths, auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		got = append(got, b)
		paths = append(paths, r.URL.Path)
		auths = append(auths, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), GitHubAPI: srv.URL, BitbucketAPI: srv.URL}
	ctx := context.Background()
	st := Status{Job: "ci", State: Success, Description: "built on homelab"}
	if err := c.Post(ctx, "github", "git@github.com:o/r.git", "tok", "abc", st); err != nil {
		t.Fatal(err)
	}
	if err := c.Post(ctx, "bitbucket", "git@bitbucket.org:ws/r.git", "me:apitok", "abc", st); err != nil {
		t.Fatal(err)
	}
	if paths[0] != "/repos/o/r/statuses/abc" || got[0]["context"] != "esteira/ci" || auths[0] != "Bearer tok" {
		t.Fatalf("github: %v %v %v", paths[0], got[0], auths[0])
	}
	if paths[1] != "/repositories/ws/r/commit/abc/statuses/build" || got[1]["state"] != "SUCCESSFUL" || got[1]["key"] != "esteira-ci" {
		t.Fatalf("bitbucket: %v %v", paths[1], got[1])
	}
	if auths[1][:6] != "Basic " {
		t.Fatalf("bitbucket auth %s", auths[1])
	}
	if err := c.Post(ctx, "github", "git@bitbucket.org:ws/r.git", "t", "abc", st); err == nil {
		t.Fatal("kind/host mismatch must fail")
	}
}
