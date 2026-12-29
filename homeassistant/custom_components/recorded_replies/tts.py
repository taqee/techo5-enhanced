"""Text-to-speech that plays recordings, and another voice for everything else."""

from __future__ import annotations

import logging
from typing import Any

from homeassistant.components.tts import (
    TextToSpeechEntity,
    TtsAudioType,
    async_create_stream,
)
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback

from . import RecordedRepliesConfigEntry
from .const import CONF_ENGINE, CONF_LANGUAGE, CONF_VOICE
from .library import ReplyLibrary

_LOGGER = logging.getLogger(__name__)

OPTION_REVISION = "recordings"


async def async_setup_entry(
    hass: HomeAssistant,
    entry: RecordedRepliesConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
) -> None:
    """Set up the entity."""
    async_add_entities([RecordedRepliesEntity(entry)])


class RecordedRepliesEntity(TextToSpeechEntity):
    """Speak with recordings."""

    _attr_name = "ردود مسجلة"
    _attr_supported_languages = ["ar"]
    _attr_default_language = "ar"
    _attr_supported_options = [OPTION_REVISION]

    def __init__(self, entry: RecordedRepliesConfigEntry) -> None:
        """Initialize."""
        self._library: ReplyLibrary = entry.runtime_data
        self._fallback = entry.data
        self._attr_unique_id = entry.entry_id

    @property
    def default_options(self) -> dict[str, Any]:
        """Return options that are part of the cache key."""
        return {OPTION_REVISION: self._library.revision}

    async def async_added_to_hass(self) -> None:
        """Tell the library which engine to look for in a pipeline."""
        self._library.entity_id = self.entity_id

    async def async_get_tts_audio(
        self, message: str, language: str, options: dict[str, Any]
    ) -> TtsAudioType:
        """Return the recording for a message, or speech from the fallback voice."""
        if path := self._library.find(message):
            return "wav", await self._library.async_read(path)
        try:
            extension, data = await self._async_fallback_speech(message)
        except Exception as err:
            if not (path := self._library.find_fallback()):
                raise
            _LOGGER.warning("Voice failed, playing %s instead: %s", path.name, err)
            return "wav", await self._library.async_read(path)
        await self._library.async_save(message, extension, data)
        return extension, data

    async def _async_fallback_speech(self, message: str) -> TtsAudioType:
        """Speak with the other engine, through its own cache."""
        if not (engine := self._fallback.get(CONF_ENGINE)):
            raise HomeAssistantError(f"No recording for: {message}")
        voice = self._fallback.get(CONF_VOICE)
        stream = async_create_stream(
            self.hass,
            engine,
            self._fallback.get(CONF_LANGUAGE) or None,
            {"voice": voice} if voice else None,
        )
        stream.async_set_message(message)
        data = b"".join([chunk async for chunk in stream.async_stream_result()])
        if not data:
            raise HomeAssistantError(f"{engine} returned no audio")
        return stream.extension, data
