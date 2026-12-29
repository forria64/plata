package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forria64/plata/internal/config"
)

func TestLoadOrCreateHostKeyCreatesOwnerOnlyKeyAndReloads(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ssh_host_ed25519")
	first, err := loadOrCreateHostKey(path)
	if err != nil {
		t.Fatalf("loadOrCreateHostKey: %v", err)
	}
	if len(first) == 0 {
		t.Fatal("host key is empty")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("host key mode = %o, want 600", info.Mode().Perm())
	}
	if _, err := os.Stat(path + ".pub"); err != nil {
		t.Fatalf("public key missing: %v", err)
	}
	second, err := loadOrCreateHostKey(path)
	if err != nil {
		t.Fatalf("second loadOrCreateHostKey: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("reloading the host key changed its bytes")
	}
}

func TestLoadOrCreateHostKeyRefusesUnsafeDirectory(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	_, err := loadOrCreateHostKey(filepath.Join(parent, "key"))
	if err == nil || !strings.Contains(err.Error(), "group or world writable") {
		t.Fatalf("writable host key directory must fail: %v", err)
	}
}

func TestLoadOrCreateHostKeyRefusesSymlinkAndLooseFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "key-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateHostKey(link); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink host key must fail: %v", err)
	}

	loose := filepath.Join(dir, "loose-key")
	if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateHostKey(loose); err == nil || !strings.Contains(err.Error(), "owner-only") {
		t.Fatalf("loose host key permissions must fail: %v", err)
	}
}

func TestPlainModeFromEnviron(t *testing.T) {
	cases := []struct {
		name    string
		environ []string
		want    bool
	}{
		{name: "no color", environ: []string{"NO_COLOR=1"}, want: true},
		{name: "empty no color", environ: []string{"NO_COLOR="}, want: false},
		{name: "term dumb", environ: []string{"TERM=dumb"}, want: true},
		{name: "malformed entry", environ: []string{"BROKEN"}, want: false},
		{name: "color terminal", environ: []string{"TERM=xterm-256color", "NO_COLOR="}, want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := plainModeFromEnviron(testCase.environ); got != testCase.want {
				t.Fatalf("plainModeFromEnviron(%v) = %v, want %v",
					testCase.environ, got, testCase.want)
			}
		})
	}
}

type stubListener struct {
	net.Listener
	addr net.Addr
}

func (s stubListener) Addr() net.Addr {
	return s.addr
}

func TestValidateLoopbackListener(t *testing.T) {
	public := stubListener{addr: &net.TCPAddr{IP: net.IPv4(0, 0, 0, 0), Port: 23235}}
	if err := validateLoopbackListener(public); err == nil ||
		!strings.Contains(err.Error(), "not loopback") {
		t.Fatalf("public listener must fail: %v", err)
	}
	loopback := stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 23235}}
	if err := validateLoopbackListener(loopback); err != nil {
		t.Fatalf("loopback listener must pass: %v", err)
	}
}

func TestPlanServices(t *testing.T) {
	cases := []struct {
		name    string
		mcp     bool
		tui     bool
		ssh     bool
		wantMCP bool
		wantSSH bool
		wantErr bool
	}{
		{name: "none", wantErr: true},
		{name: "mcp only", mcp: true, wantMCP: true},
		{name: "ssh only", tui: true, ssh: true, wantSSH: true},
		{name: "both", mcp: true, tui: true, ssh: true, wantMCP: true, wantSSH: true},
		{name: "tui without ssh", tui: true, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &config.Config{
				MCP: config.MCPConfig{Enabled: testCase.mcp},
				TUI: config.TUIConfig{Enabled: testCase.tui, SSHEnabled: testCase.ssh},
			}
			mcpEnabled, sshEnabled, err := planServices(cfg)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("planServices error = %v, wantErr %v", err, testCase.wantErr)
			}
			if mcpEnabled != testCase.wantMCP || sshEnabled != testCase.wantSSH {
				t.Fatalf("planServices = (%v, %v), want (%v, %v)",
					mcpEnabled, sshEnabled, testCase.wantMCP, testCase.wantSSH)
			}
		})
	}
}

func TestRunDispatchesHelpAndRejectsBadArgs(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"help"}, &out); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(out.String(), "usage: plata") {
		t.Fatalf("help output wrong: %q", out.String())
	}
	for _, args := range [][]string{{"nope"}, {"tui", "extra"}, {"help", "extra"}} {
		err := run(args, &out)
		if err == nil {
			t.Fatalf("run(%v) must fail", args)
		}
		var usageErr usageError
		if !errors.As(err, &usageErr) {
			t.Fatalf("run(%v) error = %v, want usageError", args, err)
		}
	}
}

func TestLoadSecretsForConfigOptionalWhenDisabled(t *testing.T) {
	disabled := &config.Config{H1: config.H1Config{Enabled: false}}
	missing := filepath.Join(t.TempDir(), "secrets.toml")
	secrets, err := loadSecretsForConfig(disabled, missing)
	if err != nil {
		t.Fatalf("disabled platform must allow missing secrets: %v", err)
	}
	if secrets.H1.Identifier != "" || secrets.H1.Token != "" {
		t.Fatalf("missing secrets must load empty: %+v", secrets.H1)
	}
	if err := os.WriteFile(missing, []byte("[h1]\nidentifier = \"u\"\ntoken = \"t\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSecretsForConfig(disabled, missing); err == nil {
		t.Fatal("loose existing secrets file must still fail validation")
	}

	enabled := &config.Config{H1: config.H1Config{Enabled: true}}
	if _, err := loadSecretsForConfig(enabled, filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Fatal("enabled platform must require secrets")
	}
}
