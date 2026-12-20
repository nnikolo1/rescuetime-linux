package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"
)

// activationURL is the native client's device activation endpoint. The form
// encoding and the YAML-like reply ("c:\n- 0\n- RT:ok\naccount_key: …\nkey: …")
// follow the original author's tested implementation; a JSON reply
// ({"account_key", "data_key"}, as described in the reverse-engineering
// report) is accepted too.
const activationURL = "https://api.rescuetime.com/activate"

// ActivationKeys are the native client credentials returned by /activate.
type ActivationKeys struct {
	AccountKey string `json:"account_key"`
	DataKey    string `json:"data_key"`
}

// parseActivationResponse extracts the keys from either reply format.
func parseActivationResponse(body string) (ActivationKeys, error) {
	var k ActivationKeys
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &k); err != nil {
			return k, fmt.Errorf("unreadable JSON reply: %v", err)
		}
	} else {
		if strings.Contains(trimmed, "RT:error") {
			return k, fmt.Errorf("RescueTime refused the activation (wrong email/password, or 2FA needed)")
		}
		for _, line := range strings.Split(trimmed, "\n") {
			key, val, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			val = strings.TrimSpace(val)
			switch strings.TrimSpace(key) {
			case "account_key":
				k.AccountKey = val
			case "data_key", "key":
				k.DataKey = val
			}
		}
	}
	if k.AccountKey == "" {
		return k, fmt.Errorf("reply has no account_key")
	}
	return k, nil
}

func activate(email, password, computerName, twoFactor string) (ActivationKeys, error) {
	form := url.Values{}
	form.Set("username", email)
	form.Set("password", password)
	form.Set("computer_name", computerName)
	if twoFactor != "" {
		form.Set("two_factor_auth_code", twoFactor)
	}
	req, err := http.NewRequest("POST", activationURL, strings.NewReader(form.Encode()))
	if err != nil {
		return ActivationKeys{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RescueTime/2.16.5.1 (Linux)")

	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return ActivationKeys{}, fmt.Errorf("request failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ActivationKeys{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, firstLine(string(body)))
	}
	return parseActivationResponse(string(body))
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// updateEnvFile sets keys in a .env file, keeping all other lines, and
// leaves the file readable by the owner only.
func updateEnvFile(path string, values map[string]string) error {
	var lines []string
	if data, err := os.ReadFile(path); err == nil {
		lines = strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	} else if !os.IsNotExist(err) {
		return err
	}
	seen := map[string]bool{}
	for i, line := range lines {
		key, _, ok := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(key)
		if v, want := values[key]; ok && want && !strings.HasPrefix(key, "#") {
			lines[i] = key + "=" + v
			seen[key] = true
		}
	}
	for _, key := range []string{"RESCUE_TIME_ACCOUNT_KEY", "RESCUE_TIME_DATA_KEY"} {
		if v, ok := values[key]; ok && !seen[key] {
			lines = append(lines, key+"="+v)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// runActivate asks for RescueTime credentials on the terminal, activates
// this computer and stores the keys in envPath. Keys are never printed.
func runActivate(envPath string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("-activate must be run in an interactive terminal")
	}
	in := bufio.NewReader(os.Stdin)
	fmt.Print("RescueTime email: ")
	email, _ := in.ReadString('\n')
	email = strings.TrimSpace(email)
	fmt.Print("RescueTime password (hidden): ")
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return err
	}
	fmt.Print("2FA code (Enter if none): ")
	tfa, _ := in.ReadString('\n')
	tfa = strings.TrimSpace(tfa)

	host, _ := os.Hostname()
	name := host + " (rescuetime-linux)"
	fmt.Printf("Activating this computer as %q...\n", name)
	keys, err := activate(email, string(pw), name, tfa)
	if err != nil {
		return err
	}
	vals := map[string]string{"RESCUE_TIME_ACCOUNT_KEY": keys.AccountKey}
	if keys.DataKey != "" {
		vals["RESCUE_TIME_DATA_KEY"] = keys.DataKey
	}
	if err := updateEnvFile(envPath, vals); err != nil {
		return fmt.Errorf("activated, but could not save keys: %v", err)
	}
	fmt.Printf("Activated. Saved account key (%d chars) and data key (%d chars) to %s\n",
		len(keys.AccountKey), len(keys.DataKey), envPath)
	return nil
}
