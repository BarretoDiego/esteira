package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ErrNotFound signals a 404 from the server.
var ErrNotFound = errors.New("not found")

// Config is the per-user client configuration. The token lives in the macOS
// Keychain when available, otherwise in a 0600 file next to this config.
type Config struct {
	Server     string `json:"server"`
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
}

func configDir() string {
	if d := os.Getenv("ESTEIRA_CONFIG_DIR"); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil || runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "esteira")
}

func loadConfig() (*Config, error) {
	data, err := os.ReadFile(filepath.Join(configDir(), "config.json"))
	if err != nil {
		return nil, errors.New("not paired: run `esteira login '<esteira://pair?...>'` first")
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func saveConfig(c *Config) error {
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(filepath.Join(configDir(), "config.json"), data, 0o600)
}

const keychainService = "org.selfstream.esteira"

func useKeychain() bool {
	if runtime.GOOS != "darwin" || os.Getenv("ESTEIRA_TOKEN_FILE") == "1" {
		return false
	}
	_, err := exec.LookPath("security")
	return err == nil
}

func saveToken(server, token string) error {
	if useKeychain() {
		// -U updates an existing item. The token is passed via argv to `security`,
		// which is the documented interface; it is never written to disk by us.
		return exec.Command("security", "add-generic-password", "-U", "-s", keychainService, "-a", server, "-w", token).Run()
	}
	return os.WriteFile(filepath.Join(configDir(), "token"), []byte(token), 0o600)
}

func loadToken(server string) (string, error) {
	if t := os.Getenv("ESTEIRA_TOKEN"); t != "" {
		return t, nil
	}
	if useKeychain() {
		out, err := exec.Command("security", "find-generic-password", "-s", keychainService, "-a", server, "-w").Output()
		if err != nil {
			return "", errors.New("token not found in Keychain: run `esteira login` again")
		}
		return strings.TrimSpace(string(out)), nil
	}
	data, err := os.ReadFile(filepath.Join(configDir(), "token"))
	if err != nil {
		return "", errors.New("token not found: run `esteira login` again")
	}
	return strings.TrimSpace(string(data)), nil
}

// Client is the authenticated HTTP client for the server API.
type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

func newClient() (*Client, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	tok, err := loadToken(cfg.Server)
	if err != nil {
		return nil, err
	}
	return &Client{Base: strings.TrimRight(cfg.Server, "/"), Token: tok, HTTP: &http.Client{Timeout: 10 * time.Minute}}, nil
}

func (c *Client) do(method, path string, body io.Reader, out any) (*http.Response, error) {
	req, err := http.NewRequest(method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrNotFound
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		defer resp.Body.Close()
		return resp, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp, nil
}

func (c *Client) getJSON(path string, out any) error {
	_, err := c.do(http.MethodGet, path, nil, out)
	return err
}

func (c *Client) postJSON(path string, in, out any) error {
	buf, _ := json.Marshal(in)
	_, err := c.do(http.MethodPost, path, bytes.NewReader(buf), out)
	return err
}

func (c *Client) putFile(path, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := http.NewRequest(http.MethodPut, c.Base+path, f)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/gzip")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("upload: HTTP %d: %s", resp.StatusCode, msg)
	}
	return nil
}

func (c *Client) download(path string, w io.Writer) error {
	resp, err := c.do(http.MethodGet, path, nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	return err
}
