"""Speech-to-text through ElevenLabs with the words this home uses.

Home Assistant's own ElevenLabs integration cannot send key terms. This entity
borrows its connection (and so its API key) and adds them to every request.
"""

from __future__ import annotations

import array
import base64
import binascii
from collections.abc import AsyncIterable
import io
import logging
import math
import random
import re
import sys
import time
from typing import Any
import wave

import voluptuous as vol

from homeassistant.components import stt
from homeassistant.components.homeassistant.exposed_entities import (
    async_expose_entity,
    async_should_expose,
)
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import (
    HomeAssistant,
    ServiceCall,
    ServiceResponse,
    SupportsResponse,
)
from homeassistant.exceptions import ServiceValidationError
from homeassistant.helpers import (
    area_registry as ar,
    config_validation as cv,
    device_registry as dr,
    entity_registry as er,
)
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback
from homeassistant.helpers.service import async_register_admin_service

from .const import CONF_TERMS, DEFAULT_TERMS, DOMAIN, SERVICE_EXPOSE, SERVICE_TEST_STT
from .library import normalize

_LOGGER = logging.getLogger(__name__)

RATE = 16000
# Over 100 terms, ElevenLabs bills every request as at least 20 seconds.
MAX_TERMS = 100
# Names of these are sent as terms. Switches are left out on purpose: a pump or
# a heater should not become a word the engine is waiting to hear.
NAME_DOMAINS = {"light", "climate", "fan"}
# Quieter than this from start to end, and there is nothing to transcribe.
SILENCE_DBFS = -55
MAX_PAGES = 100
# Names nobody says in an Arabic command: Latin letters, digits, wiring labels.
NOT_SPOKEN = re.compile(r"[A-Za-z0-9٠-٩]|كونترولر")
# Two ways to say one word: sending both would only use up places.
SAME = {"اثنين": "ثنين"}
HAMZA = re.compile("[أإآ]")
SAMPLES = ("silence", "hiss", "noise", "bursts", "mumble")


async def async_setup_entry(
    hass: HomeAssistant,
    entry: ConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
) -> None:
    """Add the entity and the test action."""
    entity = KeytermSTT(entry)
    async_add_entities([entity])

    async def test_stt(call: ServiceCall) -> ServiceResponse:
        return {
            "results": await entity.async_test(call.data),
            "saved_terms": entity.terms(),
        }

    hass.services.async_register(
        DOMAIN,
        SERVICE_TEST_STT,
        test_stt,
        schema=vol.Schema(
            {
                vol.Optional("samples"): vol.All(cv.ensure_list, [vol.In(SAMPLES)]),
                vol.Optional("audio"): cv.string,
                vol.Inclusive("speaker", "kept"): cv.slug,
                vol.Inclusive("recordings", "kept"): vol.All(
                    cv.ensure_list, [cv.string]
                ),
                vol.Optional("compare", default=False): cv.boolean,
                vol.Optional("terms"): vol.All(cv.ensure_list, [cv.string]),
                vol.Optional("language", default="ar"): cv.string,
            }
        ),
        supports_response=SupportsResponse.ONLY,
    )
    entry.async_on_unload(
        lambda: hass.services.async_remove(DOMAIN, SERVICE_TEST_STT)
    )

    async def expose(call: ServiceCall) -> ServiceResponse:
        """Choose what Assist can see, and list what it sees now."""
        ids = call.data["entity_id"]
        known = er.async_get(hass)
        if unknown := [
            i for i in ids if not hass.states.get(i) and not known.async_get(i)
        ]:
            raise ServiceValidationError(f"Unknown entities: {', '.join(unknown)}")
        for entity_id in ids:
            async_expose_entity(hass, "conversation", entity_id, call.data["expose"])
        return {
            "exposed": {
                state.entity_id: state.name
                for state in hass.states.async_all()
                if async_should_expose(hass, "conversation", state.entity_id)
            }
        }

    async_register_admin_service(
        hass,
        DOMAIN,
        SERVICE_EXPOSE,
        expose,
        schema=vol.Schema(
            {
                vol.Optional("entity_id", default=[]): cv.entity_ids,
                vol.Optional("expose", default=False): cv.boolean,
            }
        ),
        supports_response=SupportsResponse.ONLY,
    )
    entry.async_on_unload(lambda: hass.services.async_remove(DOMAIN, SERVICE_EXPOSE))


def _bare(word: str) -> str:
    """Return a word without its article."""
    return word.removeprefix("ال")


def unique_spoken(words: list[str]) -> list[str]:
    """Keep one spelling of names that sound the same, the one with a hamza."""
    out: dict[str, str] = {}
    for word in words:
        key = " ".join(SAME.get(w, w) for w in map(_bare, normalize(word).split()))
        if key not in out:
            out[key] = word
        elif len(HAMZA.findall(word)) > len(HAMZA.findall(out[key])):
            out[key] = word
    return list(out.values())


def clean_terms(terms: list[str]) -> list[str]:
    """Drop what ElevenLabs refuses, and repeats, keeping the order."""
    out: dict[str, None] = {}
    for term in terms:
        term = " ".join(re.sub(r"[<>{}\[\]\\]", " ", term).split())
        if term and len(term) < 50 and len(term.split()) <= 5:
            out[term] = None
    return list(out)[:MAX_TERMS]


def loudest_dbfs(pcm: bytes) -> float:
    """Return the level of the loudest 30 ms of 16-bit audio."""
    samples = array.array("h", pcm[: len(pcm) // 2 * 2])
    if sys.byteorder == "big":
        samples.byteswap()
    step = RATE * 30 // 1000
    best = 0.0
    for i in range(0, len(samples), step):
        part = samples[i : i + step]
        best = max(best, sum(s * s for s in part) / len(part))
    return 10 * math.log10(best / 32768**2) if best else -120.0


def measure(pcm: bytes) -> dict[str, Any]:
    """Describe a sample: how loud, how clipped, and where the sound sits."""
    samples = array.array("h", pcm[: len(pcm) // 2 * 2])
    if sys.byteorder == "big":
        samples.byteswap()
    if not samples:
        return {"length": 0}

    def dbfs(value: float) -> float:
        return round(20 * math.log10(value / 32768), 1) if value else -120.0

    step = RATE * 30 // 1000
    frames = [
        math.sqrt(sum(s * s for s in part) / len(part))
        for part in (samples[i : i + step] for i in range(0, len(samples), step))
    ]
    # Sound within 25 dB of the loudest frame counts as speech. When it starts at
    # 0 or stops at the very end, the recording was probably cut.
    loud = [i for i, level in enumerate(frames) if level > max(frames) / 17.8]
    return {
        "length": round(len(samples) / RATE, 2),
        "peak_dbfs": dbfs(max(abs(s) for s in samples)),
        "rms_dbfs": dbfs(math.sqrt(sum(s * s for s in samples) / len(samples))),
        "quietest_dbfs": dbfs(sorted(frames)[len(frames) // 10]),
        "clipped_samples": sum(abs(s) >= 32700 for s in samples),
        "sound_from": round(loud[0] * 0.03, 2) if loud else None,
        "sound_to": round((loud[-1] + 1) * 0.03, 2) if loud else None,
    }


class KeytermSTT(stt.SpeechToTextEntity):
    """ElevenLabs speech-to-text with key terms."""

    _attr_name = "تحويل صوت بكلمات البيت"

    def __init__(self, entry: ConfigEntry) -> None:
        """Remember the entry that holds the terms."""
        self._entry = entry
        self._attr_unique_id = f"{entry.entry_id}_stt"

    @property
    def supported_languages(self) -> list[str]:
        """Return the languages."""
        return ["ar", "ar-IQ"]

    @property
    def supported_formats(self) -> list[stt.AudioFormats]:
        """Return the formats."""
        return [stt.AudioFormats.WAV]

    @property
    def supported_codecs(self) -> list[stt.AudioCodecs]:
        """Return the codecs."""
        return [stt.AudioCodecs.PCM]

    @property
    def supported_bit_rates(self) -> list[stt.AudioBitRates]:
        """Return the bit rates."""
        return [stt.AudioBitRates.BITRATE_16]

    @property
    def supported_sample_rates(self) -> list[stt.AudioSampleRates]:
        """Return the sample rates."""
        return [stt.AudioSampleRates.SAMPLERATE_16000]

    @property
    def supported_channels(self) -> list[stt.AudioChannels]:
        """Return the channels."""
        return [stt.AudioChannels.CHANNEL_MONO]

    def terms(self) -> list[str]:
        """Return the words from the options, then rooms and exposed devices."""
        words = list(self._entry.options.get(CONF_TERMS, DEFAULT_TERMS))
        if not words:
            return []  # an empty list in the options turns key terms off
        areas = ar.async_get(self.hass)
        words.extend(area.name for area in areas.async_list_areas())
        entities = er.async_get(self.hass)
        devices = dr.async_get(self.hass)
        spoken: list[str] = []
        rooms: dict[str, dict[str, None]] = {}
        for state in self.hass.states.async_all(NAME_DOMAINS):
            if not async_should_expose(self.hass, "conversation", state.entity_id):
                continue
            names, area_id = [state.name], None
            if known := entities.async_get(state.entity_id):
                names.extend(a for a in known.aliases if isinstance(a, str))
                area_id = known.area_id
                if not area_id and known.device_id:
                    if device := devices.async_get(known.device_id):
                        area_id = device.area_id
            names = [name for name in names if NOT_SPOKEN.search(name) is None]
            spoken.extend(names)
            if area_id and (area := areas.async_get_area(area_id)):
                for name in names:
                    rooms.setdefault(name, {})[area.name] = None
        # A name used in several rooms needs its room said, and the engine tends
        # to lose one of the two unless it knows the whole phrase.
        shared = sorted(
            (item for item in rooms.items() if len(item[1]) > 1),
            key=lambda item: -len(item[1]),
        )
        phrases = [f"{name} ب{room}" for name, where in shared for room in where]
        return clean_terms(unique_spoken(words + spoken + phrases))

    async def async_process_audio_stream(
        self, metadata: stt.SpeechMetadata, stream: AsyncIterable[bytes]
    ) -> stt.SpeechResult:
        """Transcribe one request."""
        audio = b"".join([chunk async for chunk in stream])
        failed = stt.SpeechResult(None, stt.SpeechResultState.ERROR)
        level = await self.hass.async_add_executor_job(loudest_dbfs, audio)
        if level < SILENCE_DBFS:
            _LOGGER.debug("Nothing but silence (%.0f dBFS), not sent", level)
            return failed
        try:
            answer = await self._transcribe(audio, metadata.language, self.terms())
        except Exception as err:  # noqa: BLE001 - the SDK's errors are not ours
            _LOGGER.error("ElevenLabs request failed: %s", describe(err))
            return failed
        _LOGGER.debug("Heard %s", answer)
        if not re.search(r"\w", answer["text"]):
            return failed
        return stt.SpeechResult(answer["text"], stt.SpeechResultState.SUCCESS)

    async def _transcribe(
        self, audio: bytes, language: str, terms: list[str]
    ) -> dict[str, Any]:
        """Send audio, once more without the terms if they are the problem."""
        entries = self.hass.config_entries.async_loaded_entries("elevenlabs")
        if not entries:
            raise ServiceValidationError("The ElevenLabs integration is not set up")
        data = entries[0].runtime_data
        request: dict[str, Any] = {
            "model_id": data.stt_model,
            "file_format": "pcm_s16le_16",
            "language_code": language.split("-")[0],
            "tag_audio_events": False,
            "num_speakers": 1,
            "diarize": False,
        }
        start = time.monotonic()
        extra = {"keyterms": terms} if terms else {}
        try:
            result = await data.client.speech_to_text.convert(
                file=io.BytesIO(audio), **request, **extra
            )
        except Exception as err:  # noqa: BLE001
            if not terms or getattr(err, "status_code", None) not in (400, 422):
                raise
            _LOGGER.warning("Key terms refused, sent without: %s", describe(err))
            terms = []
            result = await data.client.speech_to_text.convert(
                file=io.BytesIO(audio), **request
            )
        scores = [w.logprob for w in result.words or [] if w.type == "word"]
        return {
            "text": (result.text or "").strip(),
            "lowest_logprob": round(min(scores), 2) if scores else None,
            "seconds": round(time.monotonic() - start, 2),
            "terms": len(terms),
        }

    async def async_test(self, data: dict[str, Any]) -> list[dict[str, Any]]:
        """Transcribe made-up noises, or a given recording."""
        terms = clean_terms(data["terms"]) if "terms" in data else self.terms()
        rounds = [[], terms] if data["compare"] else [terms]
        clips: dict[str, bytes] = {}
        if "audio" in data:
            clips["audio"] = read_wav(data["audio"])
        for recording in data.get("recordings", []):
            clips[recording] = await self._fetch(data["speaker"], recording)
        for name in data.get("samples", [] if clips else SAMPLES):
            clips[name] = await self.hass.async_add_executor_job(make_sample, name)
        results = []
        for name, pcm in clips.items():
            level = await self.hass.async_add_executor_job(measure, pcm)
            for words in rounds:
                row: dict[str, Any] = {"sample": name, **level}
                try:
                    row |= await self._transcribe(pcm, data["language"], words)
                except ServiceValidationError:
                    raise
                except Exception as err:  # noqa: BLE001
                    row["error"] = describe(err)
                results.append(row)
        return results

    async def _fetch(self, speaker: str, recording: str) -> bytes:
        """Get a request that a TECHO5 speaker kept, page by page."""
        parts: list[bytes] = []
        pages = 1
        while len(parts) < min(pages, MAX_PAGES):
            answer = await self.hass.services.async_call(
                "esphome",
                f"{speaker}_turn_audio",
                {"id": recording, "page": len(parts)},
                blocking=True,
                return_response=True,
            )
            if not answer or not answer.get("data"):
                raise ServiceValidationError(f"{speaker} has no recording {recording}")
            pages = answer["pages"]
            parts.append(base64.b64decode(answer["data"]))
        return read_wav(base64.b64encode(b"".join(parts)).decode())


def describe(err: Exception) -> str:
    """Name an error without printing its request or headers."""
    status = getattr(err, "status_code", None)
    return f"{type(err).__name__} {status}" if status else type(err).__name__


def read_wav(encoded: str) -> bytes:
    """Return the samples of a base64 WAV file (16 kHz, 16-bit, mono)."""
    try:
        with wave.open(io.BytesIO(base64.b64decode(encoded, validate=True))) as wav:
            if (wav.getframerate(), wav.getsampwidth(), wav.getnchannels()) == (
                RATE,
                2,
                1,
            ):
                return wav.readframes(wav.getnframes())
    except (binascii.Error, wave.Error, EOFError) as err:
        raise ServiceValidationError("audio is not a base64 WAV file") from err
    raise ServiceValidationError("audio must be 16 kHz, 16-bit, mono")


def make_sample(name: str) -> bytes:
    """Make 2.5 seconds that hold no words."""
    rng = random.Random(name)

    def beat(t: float) -> float:
        return math.sin(math.pi * ((t - 0.5) * 4 % 1)) if 0.5 < t < 1.7 else 0.0

    def buzz(t: float) -> float:
        return sum(
            math.exp(-(((130 * k - 600) / 250) ** 2)) * math.sin(math.tau * 130 * k * t)
            for k in range(1, 12)
        )

    def value(t: float) -> float:
        rnd = rng.uniform(-1, 1)
        return {
            "silence": lambda: 0.0,
            "hiss": lambda: rnd * 0.015,
            "noise": lambda: rnd * 0.15,
            "bursts": lambda: rnd * (0.2 * beat(t) + 0.005),
            "mumble": lambda: 0.12 * beat(t) * buzz(t) + rnd * 0.005,
        }[name]()

    pcm = array.array(
        "h",
        (
            int(max(-1.0, min(1.0, value(i / RATE))) * 32767)
            for i in range(int(RATE * 2.5))
        ),
    )
    if sys.byteorder == "big":
        pcm.byteswap()
    return pcm.tobytes()
