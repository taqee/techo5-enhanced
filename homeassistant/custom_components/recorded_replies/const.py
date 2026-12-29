"""Constants for Recorded Replies."""

DOMAIN = "recorded_replies"

CONF_ENGINE = "engine"
CONF_LANGUAGE = "language"
CONF_VOICE = "voice"
CONF_TERMS = "terms"

SERVICE_TEST_STT = "test_stt"
SERVICE_EXPOSE = "expose"

# What speech-to-text should expect, on top of the names of rooms and devices.
DEFAULT_TERMS = [
    "طفي", "شغل", "ولع", "الإنارة", "الضوة", "التبريد", "السبلت", "المروحة",
    "شغل المخفية", "طفي المخفية", "طفي كل الإنارات",
    "الجو", "شلون الجو اليوم", "شلون الطقس", "شكد الحرارة",
    "حط مؤقت", "مؤقت", "خمس دقايق", "عشر دقايق", "ربع ساعة", "نص ساعة",
    "شنو الأخبار", "شلونك", "شخبارك", "شكو ماكو", "منو انت", "شسمك", "شكراً",
    "صباح الخير", "مساء الخير", "تصبح على خير", "اليوم",
]

# Folder inside the first media directory (/media/replies on Home Assistant OS).
FOLDER = "replies"
# Inside it: speech from the other voice, kept for the next time.
SAVED_FOLDER = "saved"
# A recording with this name plays when there is no recording for the reply and
# the fallback voice fails, for example when its daily quota has run out.
FALLBACK_NAMES = ("احتياط", "fallback")

AUDIO_EXTENSIONS = {
    ".aac", ".amr", ".flac", ".m4a", ".mp3", ".mp4", ".oga", ".ogg", ".opus",
    ".wav", ".webm",
}
