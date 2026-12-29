"""Recorded Replies: play your own recordings as voice assistant replies."""

from __future__ import annotations

import logging

from homeassistant.config_entries import ConfigEntry
from homeassistant.const import Platform
from homeassistant.core import HomeAssistant
from homeassistant.helpers import intent

from .intents import INTENT_COOLING, CoolingIntent
from .library import ReplyLibrary

_LOGGER = logging.getLogger(__name__)

PLATFORMS = [Platform.STT, Platform.TTS]

type RecordedRepliesConfigEntry = ConfigEntry[ReplyLibrary]


async def async_setup_entry(
    hass: HomeAssistant, entry: RecordedRepliesConfigEntry
) -> bool:
    """Set up from a config entry."""
    media_dirs = hass.config.media_dirs
    base = media_dirs.get("local") or next(iter(media_dirs.values()))
    library = ReplyLibrary(hass, base)
    await library.async_scan()
    entry.runtime_data = library
    entry.async_on_unload(library.async_start_polling())
    entry.async_on_unload(_prefer_recording_over_beep(library))
    intent.async_register(hass, CoolingIntent())
    entry.async_on_unload(lambda: intent.async_remove(hass, INTENT_COOLING))
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    return True


async def async_unload_entry(
    hass: HomeAssistant, entry: RecordedRepliesConfigEntry
) -> bool:
    """Unload a config entry."""
    return await hass.config_entries.async_unload_platforms(entry, PLATFORMS)


def _prefer_recording_over_beep(library: ReplyLibrary):
    """Play a recording where Assist would only beep.

    When everything a command changed is in the same area as the speaker, Assist
    plays a short beep and never asks for speech. There is no setting for it, so
    the check is wrapped: it answers "no" when the reply has a recording. If Home
    Assistant changes that internal method, the beep simply stays.
    """
    name = "_get_all_targets_in_satellite_area"
    try:
        from homeassistant.components.assist_pipeline import default_pipeline

        owner = next(
            cls
            for cls in vars(default_pipeline).values()
            if isinstance(cls, type) and name in vars(cls)
        )
    except (ImportError, StopIteration):
        _LOGGER.warning("Assist beep cannot be replaced on this version")
        return lambda: None

    original = getattr(owner, name)

    def wrapped(self, intent_response, *args, **kwargs):
        try:
            speech = intent_response.speech.get("plain", {}).get("speech", "")
            engine = self.host.pipeline.tts_engine
            if library.entity_id == engine and library.find(speech):
                return False
        except AttributeError:
            pass
        return original(self, intent_response, *args, **kwargs)

    setattr(owner, name, wrapped)

    def restore() -> None:
        if getattr(owner, name) is wrapped:
            setattr(owner, name, original)

    return restore
