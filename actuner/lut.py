"""Assetto Corsa ``.lut`` / ``.rto`` tables: one ``x|y`` pair per line."""
from __future__ import annotations


def parse_lut(text: str) -> list[tuple[float, float]]:
    points = []
    for line in text.splitlines():
        line = line.split(";")[0].strip()
        if "|" not in line:
            continue
        x, y = line.split("|", 1)
        try:
            points.append((float(x), float(y)))
        except ValueError:
            continue
    return points


def _num(v: float) -> str:
    if float(v).is_integer():
        return str(int(v))
    return f"{v:.4f}".rstrip("0").rstrip(".")


def format_lut(points: list[tuple[float, float]]) -> str:
    return "".join(f"{_num(x)}|{_num(y)}\n" for x, y in points)
