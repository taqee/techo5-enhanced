"""Cooling by voice.

Home Assistant can turn a climate device on by voice, but not into a given mode:
it goes back to whatever the device picks, which can be heating.
"""

from __future__ import annotations

from typing import override

import voluptuous as vol

from homeassistant.components.climate import (
    ATTR_HVAC_MODES,
    DOMAIN as CLIMATE_DOMAIN,
    SERVICE_SET_HVAC_MODE,
    HVACMode,
)
from homeassistant.const import ATTR_ENTITY_ID, STATE_UNAVAILABLE
from homeassistant.core import State
from homeassistant.helpers import area_registry as ar, config_validation as cv, intent

INTENT_COOLING = "RecordedRepliesCooling"


class CoolingIntent(intent.IntentHandler):
    """Start or stop cooling in an area."""

    intent_type = INTENT_COOLING
    description = "Starts cooling (turn is 'on') or stops the AC (turn is 'off')"
    platforms = {CLIMATE_DOMAIN}

    @property
    @override
    def slot_schema(self) -> dict:
        """Return a slot schema."""
        return {
            vol.Required("turn"): vol.In(["on", "off"]),
            vol.Optional("name"): cv.string,
            vol.Optional("area"): cv.string,
            vol.Optional("everywhere"): cv.string,
            vol.Optional("preferred_area_id"): cv.string,
        }

    @override
    async def async_handle(self, intent_obj: intent.Intent) -> intent.IntentResponse:
        """Handle the intent."""
        hass = intent_obj.hass
        slots = self.async_validate_slots(intent_obj.slots)
        turn_on = slots["turn"]["value"] == "on"
        area = slots.get("area", {}).get("value")
        name = slots.get("name", {}).get("value")
        if not name and not area and "everywhere" not in slots:
            area = slots.get("preferred_area_id", {}).get("value")
        # Without an area only stopping is allowed, and only when asked for.
        if not name and not area and (turn_on or "everywhere" not in slots):
            raise intent.IntentHandleError("No area to cool")

        constraints = intent.MatchTargetsConstraints(
            name=name,
            area_name=area,
            domains=[CLIMATE_DOMAIN],
            assistant=intent_obj.assistant,
        )
        result = intent.async_match_targets(hass, constraints)
        if not result.is_match:
            raise intent.MatchFailedError(result=result, constraints=constraints)

        states = [s for s in result.states if s.state != STATE_UNAVAILABLE]
        if turn_on:
            states = [
                s for s in states if HVACMode.COOL in s.attributes[ATTR_HVAC_MODES]
            ]
            if not name:
                states = _pick_one(states, _area_name(ar.async_get(hass), area))
        if not states:
            raise intent.IntentHandleError("No AC responds")

        await hass.services.async_call(
            CLIMATE_DOMAIN,
            SERVICE_SET_HVAC_MODE,
            {
                ATTR_ENTITY_ID: [s.entity_id for s in states],
                "hvac_mode": HVACMode.COOL if turn_on else HVACMode.OFF,
            },
            blocking=True,
            context=intent_obj.context,
        )
        response = intent_obj.create_response()
        response.async_set_results(
            success_results=[
                intent.IntentResponseTarget(
                    type=intent.IntentResponseTargetType.ENTITY,
                    name=s.name,
                    id=s.entity_id,
                )
                for s in states
            ]
        )
        response.async_set_states(states)
        return response


def _area_name(registry: ar.AreaRegistry, area: str) -> str:
    entry = registry.async_get_area(area) or registry.async_get_area_by_name(area)
    return entry.name if entry else area


def _pick_one(states: list[State], area_name: str) -> list[State]:
    """With several units in an area, take the one named after the area.

    Starting every unit at once could overload an inverter.
    """
    named = [s for s in states if area_name in s.name]
    return (named or states)[:1]
