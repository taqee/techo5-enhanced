"""Config flow for Recorded Replies."""

from __future__ import annotations

from typing import Any

import voluptuous as vol

from homeassistant.components.assist_pipeline import async_get_pipeline
from homeassistant.config_entries import ConfigFlow, ConfigFlowResult
from homeassistant.helpers.selector import EntitySelector, EntitySelectorConfig

from .const import CONF_ENGINE, CONF_LANGUAGE, CONF_VOICE, DOMAIN


class RecordedRepliesConfigFlow(ConfigFlow, domain=DOMAIN):
    """Ask which voice speaks the replies that have no recording."""

    async def async_step_user(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Handle the only step, filled in from the preferred assistant."""
        if user_input is not None:
            return self.async_create_entry(title="Recorded Replies", data=user_input)

        current: dict[str, Any] = {}
        try:
            pipeline = async_get_pipeline(self.hass)
        except Exception:  # noqa: BLE001 - only used to fill in the form
            pipeline = None
        if pipeline and pipeline.tts_engine:
            current = {
                CONF_ENGINE: pipeline.tts_engine,
                CONF_LANGUAGE: pipeline.tts_language,
                CONF_VOICE: pipeline.tts_voice,
            }
        schema = vol.Schema(
            {
                vol.Optional(CONF_ENGINE): EntitySelector(
                    EntitySelectorConfig(domain="tts")
                ),
                vol.Optional(CONF_LANGUAGE): str,
                vol.Optional(CONF_VOICE): str,
            }
        )
        return self.async_show_form(
            step_id="user",
            data_schema=self.add_suggested_values_to_schema(schema, current),
        )
