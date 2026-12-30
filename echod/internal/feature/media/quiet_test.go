package media

import (
	"path/filepath"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// Ten at night to ten in the morning is offered, saved and shown as itself.
func TestQuietHoursTenToTen(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	sel := newQuiet()
	sel.OnCommand("10 PM – 10 AM")
	if got := config.Get().Speaker.QuietHours; got != "22-10" {
		t.Fatalf("saved %q, want 22-10", got)
	}
	if got := sel.Get(); got != "10 PM – 10 AM" {
		t.Errorf("shows %q", got)
	}
}
