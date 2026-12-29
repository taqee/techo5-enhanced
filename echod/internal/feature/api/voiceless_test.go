package api

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	esphome "github.com/ygelfand/go-esphome-device"
	"github.com/ygelfand/go-esphome-device/api"
)

// serveVoice serves a satellite behind the watch, as the device does.
func serveVoice(t *testing.T) (addr string, v *voiceless) {
	t.Helper()
	saved := voicelessWait
	voicelessWait = 200 * time.Millisecond
	t.Cleanup(func() { voicelessWait = saved })

	v = newVoiceless()
	srv := &esphome.Server{Info: esphome.Info{Name: "test"}, Handler: esphome.Chain(v, esphome.NewEntities())}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = srv.Serve(ctx, ln); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return ln.Addr().String(), v
}

func (v *voiceless) dropped() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.tries
}

// closed is whether the connection ends within the time given.
func (h *haClient) closed(within time.Duration) bool {
	h.t.Helper()
	for end := time.Now().Add(within); ; {
		_, err := h.read(time.Until(end))
		if err == nil {
			continue
		}
		var ne net.Error
		return !(errors.As(err, &ne) && ne.Timeout())
	}
}

func (h *haClient) alive() {
	h.t.Helper()
	h.send(&api.PingRequest{})
	until[*api.PingResponse](h)
}

// good is a connect whose satellite was set up.
func (h *haClient) good() {
	h.t.Helper()
	h.connect()
	h.send(&api.SubscribeVoiceAssistantRequest{Subscribe: true}, &api.SubscribeStatesRequest{})
	h.alive()
}

// A connect whose satellite failed to add, whether it took the subscription back or never made one, is
// dropped once voice was held before, and one that then gets through starts the count over.
func TestAConnectLeftWithoutVoiceIsDropped(t *testing.T) {
	for name, voice := range map[string][]proto.Message{
		"taken back": {&api.SubscribeVoiceAssistantRequest{Subscribe: true}, &api.SubscribeVoiceAssistantRequest{}},
		"never made": nil,
	} {
		t.Run(name, func(t *testing.T) {
			addr, v := serveVoice(t)
			first := dialHA(t, addr)
			first.good()
			first.nc.Close()

			failed := dialHA(t, addr)
			failed.connect()
			failed.send(append(voice, &api.SubscribeStatesRequest{})...)
			if !failed.closed(5 * time.Second) {
				t.Fatal("a connection left without voice is still open")
			}
			if got := v.dropped(); got != 1 {
				t.Errorf("%d drops counted, want 1", got)
			}

			again := dialHA(t, addr)
			again.good()
			if got := v.dropped(); got != 0 {
				t.Errorf("%d drops counted after a good connect, want 0", got)
			}
			time.Sleep(3 * voicelessWait)
			again.alive()
		})
	}
}

// One that subscribes again in time is left alone, and so is a second client beside the one with voice.
func TestAConnectionIsKeptWhileVoiceIsHeld(t *testing.T) {
	addr, _ := serveVoice(t)

	h := dialHA(t, addr)
	h.good()
	h.send(&api.SubscribeVoiceAssistantRequest{}, &api.SubscribeVoiceAssistantRequest{Subscribe: true})
	other := dialHA(t, addr)
	other.connect()
	other.send(&api.SubscribeStatesRequest{})
	time.Sleep(3 * voicelessWait)
	h.alive()
	other.alive()
}

// A device whose satellite was never set up is left alone.
func TestAConnectionIsKeptWhereVoiceNeverWas(t *testing.T) {
	addr, _ := serveVoice(t)

	h := dialHA(t, addr)
	h.connect()
	h.send(&api.SubscribeStatesRequest{})
	time.Sleep(3 * voicelessWait)
	h.alive()
}

// A satellite disabled in Home Assistant costs voicelessTries drops, and the connect after is kept.
func TestTheDropsAreGivenUp(t *testing.T) {
	addr, _ := serveVoice(t)
	voicelessWait = 20 * time.Millisecond
	first := dialHA(t, addr)
	first.good()
	first.nc.Close()

	for i := range voicelessTries {
		h := dialHA(t, addr)
		h.connect()
		h.send(&api.SubscribeStatesRequest{})
		if !h.closed(5 * time.Second) {
			t.Fatalf("connection %d is still open", i+1)
		}
	}
	h := dialHA(t, addr)
	h.connect()
	h.send(&api.SubscribeStatesRequest{})
	time.Sleep(voicelessWait << (voicelessTries + 1))
	h.alive()
}
