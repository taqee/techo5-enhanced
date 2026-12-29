"""Config flow for Recorded Replies."""

from __future__ import annotations

from typing import Any

import voluptuous as vol

from homeassistant.components.assist_pipeline import async_get_pipeline
from homeassistant.config_entries import (
    ConfigEntry,
    ConfigFlow,
    ConfigFlowResult,
    OptionsFlow,
)
from homeassistant.core import callback
from homeassistant.helpers.selector import (
    EntitySelector,
    EntitySelectorConfig,
    TextSelector,
    TextSelectorConfig,
)

from .const import (
    CONF_ENGINE,
    CONF_LANGUAGE,
    CONF_TERMS,
    CONF_VOICE,
    DEFAULT_TERMS,
    DOMAIN,
)


class RecordedRepliesConfigFlow(ConfigFlow, domain=DOMAIN):
    """Ask which voice speaks the replies that have no recording."""

    @staticmethod
    @callback
    def async_get_options_flow(config_entry: ConfigEntry) -> OptionsFlow:
        """Return the flow for the words."""
        return TermsOptionsFlow()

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


class TermsOptionsFlow(OptionsFlow):
    """Edit the words speech-to-text should expect."""

    async def async_step_init(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Handle the only step. No words means no key terms at all."""
        if user_input is not None:
            return self.async_create_entry(
                data={CONF_TERMS: user_input.get(CONF_TERMS, [])}
            )
        schema = vol.Schema(
            {vol.Optional(CONF_TERMS): TextSelector(TextSelectorConfig(multiple=True))}
        )
        current = {CONF_TERMS: self.config_entry.options.get(CONF_TERMS, DEFAULT_TERMS)}
        return self.async_show_form(
            step_id="init",
            data_schema=self.add_suggested_values_to_schema(schema, current),
        )
