// Package forge posts commit statuses to GitHub and Bitbucket Cloud so hosted
// pipelines (and PR pages) can see that Esteira already built a commit.
package forge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// State is the outcome reported to the forge.
type State string

const (
	Success State = "success"
	Failure State = "failure"
	Pending State = "pending"
)

// Status is one commit status.
type Status struct {
	Job         string
	State       State
	Description string
	TargetURL   string
}

// Context is the status name hosted pipelines look for: esteira/<job>.
func Context(job string) string { return "esteira/" + job }

var slugRe = regexp.MustCompile(`^(?:git@|ssh://git@|https://)(?:[^@/]+@)?(github\.com|bitbucket\.org)[:/]([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)

// ParseRemote extracts host, owner and repository from an SSH or HTTPS remote URL.
func ParseRemote(url string) (host, owner, repo string, err error) {
	m := slugRe.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return "", "", "", fmt.Errorf("unsupported remote %q (want github.com or bitbucket.org)", url)
	}
	return m[1], m[2], m[3], nil
}

// Client posts statuses. Base URLs are overridable for tests.
type Client struct {
	HTTP         *http.Client
	GitHubAPI    string
	BitbucketAPI string
}

// New returns a client with production endpoints.
func New() *Client {
	return &Client{
		HTTP:         &http.Client{Timeout: 20 * time.Second},
		GitHubAPI:    "https://api.github.com",
		BitbucketAPI: "https://api.bitbucket.org/2.0",
	}
}

// Post reports st for commit on the forge that hosts remoteURL. token is a GitHub
// token (Bearer), or for Bitbucket either an access token (Bearer) or "user:api_token" (Basic).
func (c *Client) Post(ctx context.Context, kind, remoteURL, token, commit string, st Status) error {
	if token == "" {
		return errors.New("no status token configured")
	}
	host, owner, repo, err := ParseRemote(remoteURL)
	if err != nil {
		return err
	}
	desc := st.Description
	if len(desc) > 130 {
		desc = desc[:130]
	}
	var url string
	var body any
	switch {
	case kind == "github" && host == "github.com":
		url = fmt.Sprintf("%s/repos/%s/%s/statuses/%s", c.GitHubAPI, owner, repo, commit)
		b := map[string]string{"state": string(st.State), "context": Context(st.Job), "description": desc}
		if st.TargetURL != "" {
			b["target_url"] = st.TargetURL
		}
		body = b
	case kind == "bitbucket" && host == "bitbucket.org":
		url = fmt.Sprintf("%s/repositories/%s/%s/commit/%s/statuses/build", c.BitbucketAPI, owner, repo, commit)
		state := map[State]string{Success: "SUCCESSFUL", Failure: "FAILED", Pending: "INPROGRESS"}[st.State]
		target := st.TargetURL
		if target == "" {
			target = "https://esteira.invalid/" + st.Job
		}
		body = map[string]string{"key": "esteira-" + st.Job, "name": Context(st.Job), "state": state, "description": desc, "url": target}
	default:
		return fmt.Errorf("mirror kind %q does not match host %s", kind, host)
	}
	buf, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "esteira")
	if kind == "github" {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Authorization", "Bearer "+token)
	} else if strings.Contains(token, ":") {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(token)))
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s status API: HTTP %d: %s", kind, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
