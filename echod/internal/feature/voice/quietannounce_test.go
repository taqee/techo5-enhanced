package voice

import (
	"testing"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/remind"
)

// What quiet hours do to an announcement, from 22 to 10 with their switch on and off: a silenced one
// is reported as not heard, and one that is said is reported as heard.
func TestQuietHoursAndAnnouncements(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 12, 30, h, 0, 0, 0, time.Local) }
	for _, tt := range []struct {
		name   string
		on     bool
		now    time.Time
		text   string
		own    bool
		heard  bool
		window string
	}{
		{name: "night", on: true, now: at(23), window: "22-10"},
		{name: "morning, before ten", on: true, now: at(9), window: "22-10"},
		{name: "ten", on: true, now: at(10), window: "22-10", heard: true},
		{name: "switch off", now: at(23), window: "22-10", heard: true},
		{name: "no quiet hours", on: true, now: at(23), heard: true},
		{name: "the device's own words", on: true, now: at(23), window: "22-10", text: "Take the pills", own: true, heard: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := thinkingTurn(t)
			c.now = func() time.Time { return tt.now }
			if err := config.Set().Speaker().QuietHours(tt.window); err != nil {
				t.Fatal(err)
			}
			if err := config.Set().Speaker().QuietAnnouncements(tt.on); err != nil {
				t.Fatal(err)
			}
			finished := make(chan bool, 4)
			c.ha.finished = func(ok bool) error { finished <- ok; return nil }
			if tt.own {
				remind.Say(tt.text)
			}
			url, release := heldSpeech(t)
			close(release)
			c.announce(esphome.Announce{MediaID: url, Text: tt.text})
			select {
			case ok := <-finished:
				if ok != tt.heard {
					t.Errorf("heard %v, want %v", ok, tt.heard)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Home Assistant was never told the announcement ended")
			}
		})
	}
}
