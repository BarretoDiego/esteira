package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/selfstream-hub/kit-go/pairing"
)

// Login pairs this machine with a server using Pairing v2: claim with the
// ephemeral secret from the URI, show the 6-digit code, wait for approval on the host.
func Login(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: esteira login '<esteira://pair?...>'")
	}
	payload, err := pairing.ParsePairingURI(args[0])
	if err != nil {
		return err
	}
	if len(payload.URLs) == 0 {
		return errors.New("pairing URI has no server URL")
	}
	base := strings.TrimRight(payload.URLs[0], "/")
	if u, err := url.Parse(base); err != nil || u.Scheme != "https" {
		return errors.New("server URL must be https (tailnet TLS)")
	}
	host, _ := os.Hostname()
	nonce, err := pairing.GenerateNonce()
	if err != nil {
		return err
	}
	httpc := &http.Client{Timeout: 20 * time.Second}
	body, _ := json.Marshal(pairing.ClaimInput{Secret: payload.Pair, Device: host, Platform: "esteira-cli", Nonce: nonce})
	resp, err := httpc.Post(base+"/v1/pair/claim", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	var claim pairing.ClaimResponse
	err = json.NewDecoder(resp.Body).Decode(&claim)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || err != nil {
		return fmt.Errorf("claim rejected: HTTP %d", resp.StatusCode)
	}
	expected, err := pairing.ComputeVerificationCode(payload.Pair, nonce)
	if err != nil {
		return err
	}
	if !pairing.ConstantTimeHexEquals(expected, claim.Code) {
		return errors.New("server verification code mismatch: refusing to pair (possible MITM)")
	}
	fmt.Printf("Código de confirmação: %s\nNo homelab, confira e aprove:\n  sudo -u esteira esteira admin pending\n  sudo -u esteira esteira admin approve %s\n",
		pairing.FormatVerificationCode(claim.Code), claim.RequestID)
	deadline := time.Now().Add(time.Duration(claim.ExpiresInSec) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		req, _ := http.NewRequest(http.MethodGet, base+"/v1/pair/claim/"+url.PathEscape(claim.RequestID), nil)
		req.Header.Set("X-Pair-Secret", payload.Pair)
		resp, err := httpc.Do(req)
		if err != nil {
			continue
		}
		var poll pairing.PollResponse
		_ = json.NewDecoder(resp.Body).Decode(&poll)
		resp.Body.Close()
		switch poll.Status {
		case pairing.ClaimPending:
			continue
		case pairing.ClaimApproved:
			if !pairing.IsValidDeviceTokenHex(poll.Token) {
				return errors.New("approved but token missing")
			}
			if err := saveConfig(&Config{Server: base, DeviceID: poll.DeviceID, DeviceName: host}); err != nil {
				return err
			}
			if err := saveToken(base, poll.Token); err != nil {
				return fmt.Errorf("store token: %w", err)
			}
			ack, _ := http.NewRequest(http.MethodPost, base+"/v1/pair/claim/"+url.PathEscape(claim.RequestID)+"/ack", nil)
			ack.Header.Set("X-Pair-Secret", payload.Pair)
			if r, err := httpc.Do(ack); err == nil {
				r.Body.Close()
			}
			fmt.Printf("Pareado com %s como %s.\n", payload.Name, poll.DeviceID)
			return nil
		default:
			return fmt.Errorf("pairing %s", poll.Status)
		}
	}
	return errors.New("pairing timed out")
}

var remoteRe = regexp.MustCompile(`/git/([a-z0-9][a-z0-9._-]{0,63})\.git$`)

// RemoteAdd points a git remote named "esteira" at the server and installs this
// binary as its credential helper, so the token never lands in .git/config.
func RemoteAdd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: esteira remote add <repo-name>")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	name := args[0]
	if !remoteRe.MatchString("/git/" + name + ".git") {
		return errors.New("invalid repo name")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	remote := cfg.Server + "/git/" + name + ".git"
	g := gitIn(".")
	if _, err := g.Output(ctx(), "remote", "get-url", "esteira"); err == nil {
		if _, err := g.Output(ctx(), "remote", "set-url", "esteira", remote); err != nil {
			return err
		}
	} else if _, err := g.Output(ctx(), "remote", "add", "esteira", remote); err != nil {
		return err
	}
	key := "credential." + cfg.Server + ".helper"
	_, _ = g.Output(ctx(), "config", "--local", "--unset-all", key)
	if _, err := g.Output(ctx(), "config", "--local", "--add", key, ""); err != nil {
		return err
	}
	if _, err := g.Output(ctx(), "config", "--local", "--add", key, "!"+shellQuote(self)+" credential"); err != nil {
		return err
	}
	fmt.Printf("remote esteira → %s\n  git push esteira main\n", remote)
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Credential implements the git credential helper protocol ("get" only).
func Credential(args []string) error {
	if len(args) == 0 || args[0] != "get" {
		return nil
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	want, _ := url.Parse(cfg.Server)
	in := map[string]string{}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			in[k] = v
		}
	}
	if in["protocol"] != "https" || in["host"] != want.Host {
		return nil
	}
	tok, err := loadToken(cfg.Server)
	if err != nil {
		return err
	}
	fmt.Printf("username=esteira\npassword=%s\n", tok)
	return nil
}
