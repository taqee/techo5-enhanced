package config

import "time"

// Quiet hours: the device makes no sound of its own between these hours.
//
// What it silences is what the device starts by itself — an announcement from another device in the
// house, the tone it makes when it hears its name, and the noises it makes about itself when
// something fails or a turn is dropped. What it does not silence is anything somebody asked for: an
// alarm, a timer, a phone ringing, a reply to a question, or anything Home Assistant was told to
// say. A quiet hour that swallowed an alarm would be a broken alarm clock, and one that swallowed a
// doorbell announcement would be worse.
//
// Nor does it silence an answer to somebody standing at the device — the mute button's tone, the
// volume beep, a pairing chime. That is a person being told what they just did, not the device
// talking to a room that is trying to sleep.
//
// The one part of that somebody can change is what Home Assistant announces: with QuietAnnouncements
// on, an announcement in quiet hours is dropped, for a bedroom where the house's news can wait for the
// morning. A question it asks, and words this device asked it to say (a reminder, an alarm's label),
// are still heard.
//
// Status animations on the LED ring dim during quiet hours so a bedroom Dot does not light the walls
// while listening or answering, without ever turning off; the ring's own light entity, timers/sunrise
// wake lights, and ringing alarms keep their full brightness (techo5-dot#83).

// QuietHours is the window, as "22-7" — from ten at night to seven in the morning — or "22:30-06:45",
// or empty for never. The same shape as the screen's night hours, and usually the same hours.
func (s Speaker) Quiet(now time.Time) bool { return InWindow(s.QuietHours, now) }

// HushesAnnouncements is whether an announcement from Home Assistant is dropped at now.
func (s Speaker) HushesAnnouncements(now time.Time) bool {
	return s.QuietAnnouncements && s.Quiet(now)
}

// Quiet is whether the device should keep to itself now.
func Quiet() bool { return Get().Speaker.Quiet(time.Now()) }
