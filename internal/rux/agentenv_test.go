package rux

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// shellFor prefers dash, the guests' sh: bash as sh hides the missing-file exit.
func shellFor(t *testing.T) string {
	if p, err := exec.LookPath("dash"); err == nil {
		return p
	}
	p, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	return p
}

func runAgentEnv(t *testing.T, fragment, home, rest string) (string, error) {
	t.Helper()
	cmd := exec.Command(shellFor(t), "-c", fragment+rest)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestLoadAgentEnvMissingFile(t *testing.T) {
	home := t.TempDir()
	for _, pre := range []string{"", "set -e; "} {
		out, err := runAgentEnv(t, pre+loadAgentEnv, home, "echo reached")
		if err != nil || strings.TrimSpace(out) != "reached" {
			t.Fatalf("pre=%q: shell stopped at the fragment: err=%v out=%q", pre, err, out)
		}
	}
}

func TestLoadAgentEnvExports(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".rox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".rox", "agents.env"), []byte("FOO=bar\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runAgentEnv(t, loadAgentEnv, home, `sh -c 'echo "FOO=$FOO"'; echo "after=${FOO}"`)
	if err != nil || out != "FOO=bar\nafter=bar\n" {
		t.Fatalf("err=%v out=%q", err, out)
	}
}
