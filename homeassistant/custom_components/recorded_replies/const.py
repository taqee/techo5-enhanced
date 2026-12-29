"""Constants for Recorded Replies."""

DOMAIN = "recorded_replies"

CONF_ENGINE = "engine"
CONF_LANGUAGE = "language"
CONF_VOICE = "voice"

# Folder inside the first media directory (/media/replies on Home Assistant OS).
FOLDER = "replies"
# A recording with this name plays when there is no recording for the reply and
# the fallback voice fails, for example when its daily quota has run out.
FALLBACK_NAMES = ("احتياط", "fallback")

AUDIO_EXTENSIONS = {
    ".aac", ".amr", ".flac", ".m4a", ".mp3", ".mp4", ".oga", ".ogg", ".opus",
    ".wav", ".webm",
}
