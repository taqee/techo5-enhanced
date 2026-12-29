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

Assist normally beeps instead of speaking when everything a command changed is
in the speaker's own area. With this integration it plays the recording when
there is one. That relies on a Home Assistant internal (checked on 2026.12.3);
if it changes, the beep comes back and everything else keeps working.

The integration also adds a cooling command (`RecordedRepliesCooling`), used by
`homeassistant/custom_sentences/ar/iraqi.yaml`: it sets cool mode, where Home
Assistant's own "turn on" may pick heating. `homeassistant/examples/announcements.yaml`
has draft automations for spoken announcements.
