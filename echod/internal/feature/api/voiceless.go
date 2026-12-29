package api

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	esphome "github.com/ygelfand/go-esphome-device"
	"github.com/ygelfand/go-esphome-device/api"
)

// Home Assistant sets its satellite up once per connection: it subscribes to voice and gives the device
// five seconds to answer with its wake words. On a link that stalled for those seconds the satellite
// failed to add ("Error adding entity") while the connect went on, and the device was left connected,
// every other entity working, with nobody subscribed to voice: each wake was refused, "no voice pipeline
// ready", until the integration was reloaded by hand. Meanwhile feature/wifiwatch, which goes by the
// voice subscription, took Home Assistant for gone and reassociated a Wi-Fi that worked.
//
// voiceless drops such a connection, so Home Assistant connects again and sets the satellite up afresh:
// one that asked for the states, which Home Assistant does last, while nobody holds voice, though
// somebody did since the daemon started. A device whose satellite was never set up is left alone, and
// one whose satellite was disabled in Home Assistant is dropped voicelessTries times and then left
// alone, until voice is held again. Each wait is twice the last, so a link too poor for the satellite
// does not take the other entities down in a tight loop.
type voiceless struct {
	mu     sync.Mutex
	had    bool // somebody subscribed to voice since the start
	tries  int  // drops since a connection last asked for the states holding voice
	held   map[*esphome.Conn]bool
	timers map[*esphome.Conn]*time.Timer
}

// voicelessWait is the first wait, a variable for the tests: longer than Home Assistant's own for the
// configuration, and than the moment between a satellite's removal and its return.
var voicelessWait = 15 * time.Second

// voicelessTries is how many drops in a row are tried.
const voicelessTries = 4

func newVoiceless() *voiceless {
	return &voiceless{held: map[*esphome.Conn]bool{}, timers: map[*esphome.Conn]*time.Timer{}}
}

func (v *voiceless) Handle(ctx context.Context, c *esphome.Conn, msg proto.Message) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch m := msg.(type) {
	case *api.SubscribeVoiceAssistantRequest:
		if m.GetSubscribe() {
			v.had, v.held[c] = true, true
			v.stop(c)
			return nil
		}
		if v.held[c] {
			delete(v.held, c)
			if c.StatesSubscribed() {
				v.watch(c)
			}
		}
	case *api.SubscribeStatesRequest:
		if v.held[c] {
			v.tries = 0
			return nil
		}
		v.watch(c)
	}
	return nil
}

// watch starts the wait for c to subscribe to voice. With mu held.
func (v *voiceless) watch(c *esphome.Conn) {
	if _, ok := v.timers[c]; ok || !v.had || v.tries >= voicelessTries {
		return
	}
	wait := voicelessWait << v.tries
	v.timers[c] = time.AfterFunc(wait, func() { v.drop(c, wait) })
}

// drop closes c, unless voice is held by now or c went as the timer ran out.
func (v *voiceless) drop(c *esphome.Conn, after time.Duration) {
	v.mu.Lock()
	_, waiting := v.timers[c]
	delete(v.timers, c)
	if !waiting || len(v.held) > 0 {
		v.mu.Unlock()
		return
	}
	v.tries++
	v.mu.Unlock()
	slog.Warn("api: connected with nobody subscribed to voice; dropping the connection so home assistant sets its satellite up again",
		"client", c.ClientInfo(), "after", after)
	_ = c.Close()
}

// ConnClosed forgets a connection that has gone.
func (v *voiceless) ConnClosed(c *esphome.Conn) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.held, c)
	v.stop(c)
}

// stop ends the wait for c. With mu held.
func (v *voiceless) stop(c *esphome.Conn) {
	if t, ok := v.timers[c]; ok {
		t.Stop()
		delete(v.timers, c)
	}
}
