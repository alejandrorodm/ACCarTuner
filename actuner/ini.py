"""Minimal, format-preserving editor for Assetto Corsa INI files.

Edits touch only the value part of a line, so comments, ordering and
whitespace of untouched lines survive a round trip byte for byte.
"""
from __future__ import annotations

import re

_SECTION = re.compile(r"^\s*\[([^\]]+)\]")
_KEY = re.compile(r"^(\s*)([^=;\[\s][^=;]*?)(\s*=\s*)([^;\r\n]*?)(\s*(?:;.*)?)(\r?\n?)$")


class IniDoc:
    def __init__(self, text: str):
        self.lines = text.splitlines(keepends=True)

    def __str__(self) -> str:
        return "".join(self.lines)

    # -- reading -----------------------------------------------------------
    def _iter(self):
        section = None
        for idx, line in enumerate(self.lines):
            m = _SECTION.match(line)
            if m:
                section = m.group(1).strip().upper()
                yield idx, section, None, None
                continue
            k = _KEY.match(line)
            if k and section is not None:
                yield idx, section, k.group(2).strip().upper(), k

    def sections(self) -> list[str]:
        return [s for _, s, key, _ in self._iter() if key is None]

    def get(self, section: str, key: str, default: str | None = None) -> str | None:
        section, key = section.upper(), key.upper()
        for _, s, k, m in self._iter():
            if s == section and k == key:
                return m.group(4).strip()
        return default

    def get_float(self, section: str, key: str, default: float | None = None) -> float | None:
        raw = self.get(section, key)
        if raw is None:
            return default
        try:
            return float(raw.split(",")[0])
        except ValueError:
            return default

    def to_dict(self) -> dict[str, dict[str, str]]:
        out: dict[str, dict[str, str]] = {}
        for _, s, k, m in self._iter():
            out.setdefault(s, {})
            if k is not None:
                out[s][k] = m.group(4).strip()
        return out

    # -- writing -----------------------------------------------------------
    def set(self, section: str, key: str, value, after: str | None = None) -> None:
        """Set a value. A new key goes after ``after`` if given, else at section end."""
        section, key = section.upper(), key.upper()
        after = after.upper() if after else None
        value = format_value(value)
        last_in_section = None
        anchor = None
        for idx, s, k, m in self._iter():
            if s != section:
                continue
            last_in_section = idx
            if after is not None and k == after:
                anchor = idx
            if k == key:
                indent, name, eq, _, tail, eol = m.groups()
                self.lines[idx] = f"{indent}{name}{eq}{value}{tail}{eol or ''}"
                return
        newline = self._newline()
        if last_in_section is None:
            if self.lines and not self.lines[-1].endswith(("\n", "\r")):
                self.lines[-1] += newline
            self.lines += [newline, f"[{section}]{newline}", f"{key}={value}{newline}"]
            return
        target = anchor if anchor is not None else last_in_section
        if not self.lines[target].endswith(("\n", "\r")):
            self.lines[target] += newline
        self.lines.insert(target + 1, f"{key}={value}{newline}")

    def remove(self, section: str, key: str) -> None:
        section, key = section.upper(), key.upper()
        for idx, s, k, _ in self._iter():
            if s == section and k == key:
                del self.lines[idx]
                return

    def _newline(self) -> str:
        for line in self.lines:
            if line.endswith("\r\n"):
                return "\r\n"
        return "\n"


def format_value(value) -> str:
    if isinstance(value, bool):
        return "1" if value else "0"
    if isinstance(value, float):
        text = f"{value:.6f}".rstrip("0").rstrip(".")
        return text if text not in ("", "-0") else "0"
    return str(value)
