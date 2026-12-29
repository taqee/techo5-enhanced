"""Constants for Recorded Replies."""

DOMAIN = "recorded_replies"

CONF_ENGINE = "engine"
CONF_LANGUAGE = "language"
CONF_VOICE = "voice"
CONF_TERMS = "terms"

SERVICE_TEST_STT = "test_stt"

# Words speech-to-text should expect, on top of the names of rooms and devices.
# Single words, not whole commands: a list of whole commands is easier to
# mistake for something that was said.
DEFAULT_TERMS = [
    "طفي", "شغل", "ولع", "الإنارة", "الضوة", "الإنارات", "التبريد", "السبلت",
    "المروحة", "سبوت", "تعليق", "مؤقت", "دقايق", "شلون الطقس", "شكد الحرارة",
    "شنو الأخبار", "شلونك",
]

# Folder inside the first media directory (/media/replies on Home Assistant OS).
FOLDER = "replies"
# A recording with this name plays when there is no recording for the reply and
# the fallback voice fails, for example when its daily quota has run out.
FALLBACK_NAMES = ("احتياط", "fallback")

AUDIO_EXTENSIONS = {
    ".aac", ".amr", ".flac", ".m4a", ".mp3", ".mp4", ".oga", ".ogg", ".opus",
    ".wav", ".webm",
}
