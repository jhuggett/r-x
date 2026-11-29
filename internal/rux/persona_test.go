package rux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

func TestFirstRunSetupNeverBlocks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RUX_HOME", dir)
	// No name, but nobody at a terminal (or RUX_NO_SETUP): no setup.
	if needsSetup(dir, false) {
		t.Error("setup wanted without a terminal")
	}
	if !needsSetup(dir, true) {
		t.Error("a terminal and no name should show the setup")
	}
	t.Setenv("RUX_NO_SETUP", "1")
	if needsSetup(dir, true) {
		t.Error("RUX_NO_SETUP ignored")
	}
	t.Setenv("RUX_NO_SETUP", "")
	// A name: never again.
	os.WriteFile(filepath.Join(dir, "authority.json"), []byte(`{"name":"jarvis"}`), 0o600)
	if needsSetup(dir, true) {
		t.Error("setup wanted for a named authority")
	}
	// go test has no terminal: firstRunSetup returns at once and starts no authority.
	os.Remove(filepath.Join(dir, "authority.json"))
	firstRunSetup()
	if _, err := os.Stat(filepath.Join(dir, "authority.pid")); err == nil {
		t.Error("firstRunSetup started an authority without a terminal")
	}
}

func TestThreadsKnowTheirAuthority(t *testing.T) {
	if l := authorityLine("jarvis"); !strings.Contains(l, "jarvis") {
		t.Errorf("authority line = %q", l)
	}
	if p := leadPrompt("jarvis"); !strings.HasPrefix(p, "You are jarvis,") || !strings.Contains(p, "lead agent in rux") {
		t.Errorf("lead brief: %.120s", p)
	}
	if leadPrompt("") != leadBrief {
		t.Error("an unnamed lead's brief changed")
	}
}

func TestSavedMascotLoads(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RUX_HOME", dir)
	os.WriteFile(filepath.Join(dir, "authority.json"), []byte(`{"name":"jarvis"}`), 0o600)
	m := authapi.Mascot{Mask: goodMask(), Colors: []string{"#00ff00", "#00ff00", "#00ff00"}}
	if err := validateMascot(&m); err != nil {
		t.Fatal(err)
	}
	if err := saveMascot(dir, m); err != nil {
		t.Fatal(err)
	}
	name, mascot := loadPersona(authorityHome())
	if name != "jarvis" || mascot == nil || len(mascot.Mask) != 7 {
		t.Fatalf("persona = %q %+v", name, mascot)
	}
	if logo := mascotLogo(mascot, 0); lipgloss.Height(logo) != 7 || logo == trexLogo(0) {
		t.Errorf("rux agent would draw the T-rex (%d rows)", lipgloss.Height(logo))
	}
}
