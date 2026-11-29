package rux

import (
	"os"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// The harness's lead goes by the name the user gave their authority, and draws that authority's
// mascot. Both are read from the authority's data directory (authority.json and mascot.json), so
// a rename shows in the next session.

// loadPersona reads the authority's name ("" when it has none) and mascot (nil for the T-rex).
func loadPersona(dir string) (name string, mascot *authapi.Mascot) {
	return loadAuthorityConfig(dir).Name, loadMascot(dir)
}

// authorityLine tells a thread whose authority it works for.
func authorityLine(name string) string {
	return "You work for " + name + ", this user's rux authority. If asked who runs you, say so."
}

// needsSetup says whether to show the first-run screen: the authority has no name yet, and a
// person is at the keyboard. A run without a terminal (a script, a guest's runner, rux headless)
// never waits on it.
func needsSetup(dir string, interactive bool) bool {
	name, _ := loadPersona(dir)
	return name == "" && interactive && os.Getenv("RUX_NO_SETUP") == ""
}
