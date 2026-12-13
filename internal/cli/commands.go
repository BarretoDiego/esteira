package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/selfstream-hub/esteira/internal/admin"
	"github.com/selfstream-hub/esteira/internal/controller"
	"github.com/selfstream-hub/esteira/internal/store"
)

// Runs lists recent runs.
func Runs(args []string) error {
	fs := flag.NewFlagSet("runs", flag.ContinueOnError)
	repo := fs.String("repo", "", "filter by repo")
	limit := fs.Int("n", 20, "how many")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cl, err := newClient()
	if err != nil {
		return err
	}
	var out struct{ Runs []store.Run }
	q := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *repo != "" {
		q.Set("repo", *repo)
	}
	if err := cl.getJSON("/v1/runs?"+q.Encode(), &out); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tREPO\tKIND\tNAME\tSTATUS\tTREE\tREF\tRUNNER\tCREATED")
	for _, r := range out.Runs {
		status := r.Status
		if r.ReusedFrom != "" {
			status += " (reuso)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%.12s\t%s\t%s\t%s\n", r.ID, r.Repo, r.Kind, r.Name, status, r.Tree,
			strings.TrimPrefix(strings.TrimPrefix(r.Ref, "refs/heads/"), "refs/"), r.Runner, r.CreatedAt)
	}
	return tw.Flush()
}

// Logs prints (and with -f follows) a run log.
func Logs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	follow := fs.Bool("f", false, "follow until the run finishes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: esteira logs [-f] <run-id>")
	}
	cl, err := newClient()
	if err != nil {
		return err
	}
	offset := "0"
	for {
		resp, err := cl.do(http.MethodGet, "/v1/runs/"+url.PathEscape(fs.Arg(0))+"/log?offset="+offset, nil, nil)
		if err != nil {
			return err
		}
		_, _ = io.Copy(os.Stdout, resp.Body)
		resp.Body.Close()
		offset = resp.Header.Get("X-Esteira-Offset")
		st := resp.Header.Get("X-Esteira-Status")
		if !*follow || (st != store.StatusQueued && st != store.StatusRunning) {
			return nil
		}
		time.Sleep(time.Second)
	}
}

// Admin runs host-side administration through the unix socket.
func Admin(dataDir string, args []string) error {
	if len(args) == 0 {
		return errors.New(adminUsage)
	}
	c := admin.Dial(admin.SocketPath(dataDir))
	print := func(v any) error {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	var out any
	switch args[0] {
	case "repo-add":
		if len(args) != 2 {
			return errors.New("usage: esteira admin repo-add <name>")
		}
		if err := c.Do("POST", "/repos", map[string]string{"name": args[1]}, &out); err != nil {
			return err
		}
	case "repos":
		if err := c.Do("GET", "/repos", nil, &out); err != nil {
			return err
		}
	case "mirror-set":
		fs := flag.NewFlagSet("mirror-set", flag.ContinueOnError)
		u := fs.String("url", "", "ssh remote, e.g. git@github.com:owner/repo.git")
		kind := fs.String("kind", "github", "github | bitbucket | git")
		key := fs.String("ssh-key", "", "secret name holding the SSH deploy key")
		tok := fs.String("status-token", "", "secret name holding the commit-status token")
		if len(args) < 3 {
			return errors.New("usage: esteira admin mirror-set <repo> <name> --url ... --ssh-key ... [--status-token ...]")
		}
		if err := fs.Parse(args[3:]); err != nil {
			return err
		}
		m := store.Mirror{URL: *u, Kind: *kind, SSHKeySecret: *key, StatusTokenSecret: *tok}
		if err := c.Do("PUT", "/repos/"+args[1]+"/mirrors/"+args[2], m, &out); err != nil {
			return err
		}
	case "mirror-rm":
		if len(args) != 3 {
			return errors.New("usage: esteira admin mirror-rm <repo> <name>")
		}
		if err := c.Do("DELETE", "/repos/"+args[1]+"/mirrors/"+args[2], nil, &out); err != nil {
			return err
		}
	case "secret-set":
		if len(args) != 3 {
			return errors.New("usage: esteira admin secret-set <repo|_global> <name> < value-file")
		}
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		if err := c.Do("PUT", "/secrets/"+args[1]+"/"+args[2], data, &out); err != nil {
			return err
		}
	case "known-hosts":
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		if err := c.Do("PUT", "/known-hosts", data, &out); err != nil {
			return err
		}
	case "rerun":
		if len(args) != 3 {
			return errors.New("usage: esteira admin rerun <repo> <refs/heads/main>")
		}
		if err := c.Do("POST", "/repos/"+args[1]+"/rerun", map[string]string{"ref": args[2]}, &out); err != nil {
			return err
		}
	case "gc":
		var res controller.GCResult
		if err := c.Do("POST", "/gc", nil, &res); err != nil {
			return err
		}
		fmt.Printf("liberado %s: %d artefatos, %d releases, %d logs, %d pastas de trabalho, %d volumes de cache",
			humanBytes(res.BytesFreed), res.Blobs, res.Releases, res.Logs, res.WorkDirs, res.Volumes)
		if res.Images != "" {
			fmt.Printf(", imagens docker: %s", res.Images)
		}
		fmt.Println()
		for _, e := range res.Errors {
			fmt.Println("  erro:", e)
		}
		return nil
	case "pair":
		var sec struct{ URI string }
		if err := c.Do("POST", "/pair", nil, &sec); err != nil {
			return err
		}
		fmt.Printf("No Mac (vale por poucos minutos, uso único):\n  esteira login '%s'\n", sec.URI)
		return nil
	case "pending":
		if err := c.Do("GET", "/pair/pending", nil, &out); err != nil {
			return err
		}
	case "approve", "deny":
		if len(args) != 2 {
			return fmt.Errorf("usage: esteira admin %s <request-id>", args[0])
		}
		if err := c.Do("POST", "/pair/"+args[1]+"/"+args[0], nil, &out); err != nil {
			return err
		}
	case "devices":
		if err := c.Do("GET", "/devices", nil, &out); err != nil {
			return err
		}
	case "revoke":
		if len(args) != 2 {
			return errors.New("usage: esteira admin revoke <device-id>")
		}
		if err := c.Do("DELETE", "/devices/"+args[1], nil, &out); err != nil {
			return err
		}
	default:
		return errors.New(adminUsage)
	}
	return print(out)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

const adminUsage = `usage: esteira admin <command>
  repo-add <name>                         create a push target
  repos                                   list repos and mirrors
  mirror-set <repo> <name> --url git@... --kind github|bitbucket|git --ssh-key <secret> [--status-token <secret>]
  mirror-rm <repo> <name>
  secret-set <repo|_global> <name> < file store a secret (0600, never sent to build jobs)
  known-hosts < file                      pin SSH host keys for mirror pushes
  rerun <repo> <ref>                      re-run the pipeline for a ref
  gc                                      delete old artifacts, releases, logs and work dirs now
  pair | pending | approve <id> | deny <id> | devices | revoke <id>`
