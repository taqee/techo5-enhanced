"""The folder of recordings."""

from __future__ import annotations

import asyncio
from datetime import timedelta
import hashlib
import io
import json
import logging
from pathlib import Path
import re
import unicodedata
import wave

from homeassistant.components.ffmpeg import get_ffmpeg_manager
from homeassistant.core import CALLBACK_TYPE, HomeAssistant
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.event import async_track_time_interval

from .const import AUDIO_EXTENSIONS, FALLBACK_NAMES, FOLDER, SAVED_FOLDER

_LOGGER = logging.getLogger(__name__)

SCAN_INTERVAL = timedelta(seconds=20)
SAMPLE_RATE = 48000
CONVERT_TIMEOUT = 30
NAME_LENGTH = 80
SAVE_FILES = 5000
# In the folder of saved speech: the exact reply each file speaks, by file name.
INDEX = "index.json"

_LETTERS = str.maketrans({"أ": "ا", "إ": "ا", "آ": "ا", "ٱ": "ا", "ة": "ه", "ى": "ي"})


def normalize(text: str) -> str:
    """Reduce text to what has to match between a reply and a file name."""
    text = unicodedata.normalize("NFKC", text)
    # Drop tashkeel and tatweel, then unify letters that are often swapped.
    text = "".join(c for c in text if not unicodedata.combining(c) and c != "ـ")
    text = text.translate(_LETTERS).casefold()
    return " ".join(re.sub(r"[^\w]+|_", " ", text).split())


def exact(text: str) -> str:
    """Return the text with only its spacing tidied."""
    return " ".join(text.split())


def _write(path: Path, data: bytes) -> None:
    """Write a file so that it is never seen half-written."""
    part = path.with_name(".part")
    part.write_bytes(data)
    part.replace(path)


class ReplyLibrary:
    """Recordings by the reply they speak."""

    def __init__(self, hass: HomeAssistant, media_dir: str) -> None:
        """Initialize."""
        self._hass = hass
        self.folder = Path(media_dir) / FOLDER
        self._files: dict[str, Path] = {}
        self._saved: dict[str, Path] = {}
        self._saving = asyncio.Lock()
        # Changes whenever a file does, so that old audio is not served from cache.
        self.revision = ""
        self.entity_id: str | None = None

    def find(self, text: str) -> Path | None:
        """Return the recording for a reply."""
        if not text:
            return None
        # Saved speech needs the exact text: "-5" must not play as "5".
        return self._files.get(normalize(text)) or self._saved.get(exact(text))

    def find_fallback(self) -> Path | None:
        """Return the recording to play when speech fails."""
        return next((p for n in FALLBACK_NAMES if (p := self.find(n))), None)

    async def async_scan(self, _now=None) -> None:
        """Read the folder."""
        try:
            files, revision = await self._hass.async_add_executor_job(self._scan)
            saved = await self._hass.async_add_executor_job(self._scan_saved)
        except OSError as err:
            _LOGGER.warning("Cannot read %s: %s", self.folder, err)
            return
        if revision != self.revision:
            _LOGGER.info("%d recorded replies in %s", len(files), self.folder)
        self._files, self._saved, self.revision = files, saved, revision

    def _scan(self) -> tuple[dict[str, Path], str]:
        self.folder.mkdir(parents=True, exist_ok=True)
        files: dict[str, Path] = {}
        digest = hashlib.sha1(b"2")  # change it when old cached speech must be dropped
        for path in sorted(self.folder.iterdir()):
            if path.name.startswith(".") or path.suffix.lower() not in AUDIO_EXTENSIONS:
                continue
            if not path.is_file() or not (key := normalize(path.stem)):
                continue
            stat = path.stat()
            digest.update(f"{path.name}|{stat.st_mtime_ns}|{stat.st_size}\n".encode())
            files.setdefault(key, path)
        return files, digest.hexdigest()[:12]

    def _read_index(self) -> dict[str, str]:
        try:
            index = json.loads((self.folder / SAVED_FOLDER / INDEX).read_text("utf-8"))
        except FileNotFoundError:
            return {}
        except (OSError, ValueError) as err:
            _LOGGER.warning("Cannot read the index of saved replies: %s", err)
            return {}
        return index if isinstance(index, dict) else {}

    def _scan_saved(self) -> dict[str, Path]:
        folder = self.folder / SAVED_FOLDER
        if not folder.is_dir():
            return {}
        index = self._read_index()
        # Without the index, a short reply is still found by its file name.
        return {
            exact(str(index.get(path.name, path.stem))): path
            for path in sorted(folder.iterdir())
            if not path.name.startswith(".")
            and path.suffix.lower() in AUDIO_EXTENSIONS
            and path.is_file()
        }

    async def async_save(self, text: str, extension: str, data: bytes) -> None:
        """Keep what the other voice said, so it is never asked for it again."""
        key = exact(text)
        if (
            not key
            or key in self._saved
            or len(self._saved) >= SAVE_FILES
            or f".{extension}" not in AUDIO_EXTENSIONS
        ):
            return
        async with self._saving:
            try:
                path = await self._hass.async_add_executor_job(
                    self._save, key, extension, data
                )
            except OSError as err:
                _LOGGER.warning("Cannot save a reply: %s", err)
                return
            self._saved = {**self._saved, key: path}

    def _save(self, key: str, extension: str, data: bytes) -> Path:
        folder = self.folder / SAVED_FOLDER
        folder.mkdir(parents=True, exist_ok=True)
        name = " ".join(re.sub(r"[^\w\s]|_", " ", key).split())
        path = folder / f"{name}.{extension}"
        # The text itself is the name where it fits. Where it is too long, or
        # holds signs a file name can't, a short code keeps the names apart.
        if name != key or len(name) > NAME_LENGTH:
            code = hashlib.sha1(key.encode()).hexdigest()[:8]
            path = folder / f"{name[:NAME_LENGTH].strip()} {code}.{extension}".strip()
        _write(path, data)
        index = self._read_index()
        index[path.name] = key
        _write(
            folder / INDEX,
            json.dumps(index, ensure_ascii=False, indent=1).encode(),
        )
        return path

    def async_start_polling(self) -> CALLBACK_TYPE:
        """Look for new recordings regularly."""
        return async_track_time_interval(
            self._hass, self.async_scan, SCAN_INTERVAL, cancel_on_shutdown=True
        )

    async def async_read(self, path: Path) -> bytes:
        """Return a recording as WAV, without leading silence and at an even volume."""
        process = await asyncio.create_subprocess_exec(
            get_ffmpeg_manager(self._hass).binary,
            "-hide_banner", "-loglevel", "error", "-nostdin",
            "-i", str(path), "-vn",
            "-af", "silenceremove=start_periods=1:start_threshold=-45dB,"
            "loudnorm=I=-16:TP=-1.5:LRA=11",
            "-ar", str(SAMPLE_RATE), "-ac", "1", "-f", "s16le", "pipe:1",
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE,
        )
        try:
            async with asyncio.timeout(CONVERT_TIMEOUT):
                pcm, stderr = await process.communicate()
        except TimeoutError as err:
            process.kill()
            await process.wait()
            raise HomeAssistantError(f"Timeout converting {path.name}") from err
        if process.returncode or not pcm:
            raise HomeAssistantError(
                f"Cannot play {path.name}: {stderr.decode(errors='replace').strip()}"
            )
        buffer = io.BytesIO()
        with wave.open(buffer, "wb") as wav:
            wav.setnchannels(1)
            wav.setsampwidth(2)
            wav.setframerate(SAMPLE_RATE)
            wav.writeframes(pcm)
        return buffer.getvalue()
