# Recorded Replies

A Home Assistant voice (text-to-speech engine) that plays your own recordings.
When the reply of a command has a recording, that recording plays on the
speaker. Any other reply goes to the voice you pick when you add the
integration, for example Google AI TTS.

1. Copy this folder to `/config/custom_components/recorded_replies`, restart
   Home Assistant, and add **Recorded Replies** under Devices & services.
2. Pick **ردود مسجلة** as the text-to-speech engine in the voice assistant.
3. Put recordings in `/media/replies`, named after the reply: `صار.m4a` plays
   for the reply "صار". Common audio formats work. Tashkeel, punctuation and
   أ/ا, ة/ه, ى/ي differences are ignored. New files are picked up in 20 seconds.

A recording named `احتياط` (or `fallback`) plays when the other voice fails, for
example when its daily quota has run out.

Replies spoken by the other voice are saved in `/media/replies/saved` and play from
there afterwards, so each one is generated once. `index.json` there lists the exact
text of every file. A recording of your own
with the same name wins. Delete the files there after changing the other voice.

Assist normally beeps instead of speaking when everything a command changed is
in the speaker's own area. With this integration it plays the recording when
there is one. That relies on a Home Assistant internal (checked on 2026.12.3);
if it changes, the beep comes back and everything else keeps working.

The integration also adds a cooling command (`RecordedRepliesCooling`), used by
`homeassistant/custom_sentences/ar/iraqi.yaml`: it sets cool mode, where Home
Assistant's own "turn on" may pick heating. `homeassistant/examples/announcements.yaml`
has draft automations for spoken announcements.

## Speech-to-text with your own words

With Home Assistant's ElevenLabs integration set up, this integration also adds a
speech-to-text entity, "تحويل صوت بكلمات البيت". It uses that integration's
connection and sends the words your home uses as key terms: the list in the
options, your rooms, and the lights, climate devices and fans exposed to Assist.
Switches are never sent, and neither are names with Latin letters or digits. A
name used in several rooms is also sent with each room. At most 100 are sent. ElevenLabs charges 20% more for requests with key terms.

Pick it under Settings > Voice assistants > Speech-to-text. Leave the word list in
the options empty to send no words.

`recorded_replies.test_stt` sends made-up noises, or a recording, to ElevenLabs and
returns what it heard. Run it with and without `terms` to see whether the words
make it hear commands that nobody said.

`recorded_replies.expose` shows entities to Assist or hides them, many at a time, and
returns what Assist sees. Without entities it only returns the list.
