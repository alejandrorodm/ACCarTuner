"""Read and write Assetto Corsa ``data.acd`` archives.

The archive is a flat list of entries: ``int32 name_len, name, int32 size``
followed by ``size`` 32-bit little-endian words, each holding one encrypted
byte. The key is derived from the car folder name.
"""
from __future__ import annotations

import struct
from pathlib import Path

_V2_MARKER = -1111


def _i32(value: int) -> int:
    """Wrap a Python int to C# ``int`` (two's complement 32-bit)."""
    value &= 0xFFFFFFFF
    return value - 0x1_0000_0000 if value & 0x8000_0000 else value


def _cdiv(a: int, b: int) -> int:
    """C# integer division (truncates toward zero)."""
    q = abs(a) // abs(b)
    return q if (a >= 0) == (b >= 0) else -q


def _cmod(a: int, b: int) -> int:
    """C# remainder (sign follows the dividend)."""
    return a - _cdiv(a, b) * b


def create_key(car_folder_name: str) -> str:
    s = [ord(c) for c in car_folder_name.lower()]
    n = len(s)

    k0 = _i32(sum(s))

    k1 = 0
    for i in range(0, n - 1, 2):
        k1 = _i32(k1 * s[i])
        k1 = _i32(k1 - s[i + 1])

    k2 = 0
    for i in range(1, n - 3, 3):
        k2 = _i32(k2 * s[i])
        k2 = _cdiv(k2, s[i + 1] + 27)
        k2 = _i32(k2 + (-27 - s[i - 1]))

    k3 = 5763
    for i in range(1, n):
        k3 = _i32(k3 - s[i])

    k4 = 66
    for i in range(1, n - 4, 4):
        k4 = _i32(_i32(_i32((s[i] + 15) * k4) * (s[i - 1] + 15)) + 22)

    k5 = 101
    for i in range(0, n - 2, 2):
        k5 = _i32(k5 - s[i])

    k6 = 171
    for i in range(0, n - 2, 2):
        k6 = _cmod(k6, s[i])

    k7 = 171
    for i in range(0, n - 1):
        k7 = _cdiv(k7, s[i])
        k7 = _i32(k7 + s[i + 1])

    return "-".join(str(k & 0xFF) for k in (k0, k1, k2, k3, k4, k5, k6, k7))


def _crypt(data: bytes, key: str, sign: int) -> bytes:
    kb = key.encode("ascii")
    kl = len(kb)
    return bytes((b + sign * kb[i % kl]) & 0xFF for i, b in enumerate(data))


class AcdError(ValueError):
    pass


def unpack(raw: bytes, car_folder_name: str) -> tuple[dict[str, bytes], bytes]:
    """Decode an archive. Returns (files in archive order, header bytes)."""
    key = create_key(car_folder_name)
    pos = 0
    header = b""
    if len(raw) >= 8 and struct.unpack_from("<i", raw, 0)[0] == _V2_MARKER:
        header = raw[:8]
        pos = 8

    files: dict[str, bytes] = {}
    end = len(raw)
    while pos < end:
        try:
            (name_len,) = struct.unpack_from("<i", raw, pos)
            pos += 4
            if not 0 < name_len < 1024 or pos + name_len > end:
                raise AcdError(f"longitud de nombre no válida ({name_len}) en la posición {pos - 4}")
            name = raw[pos : pos + name_len].decode("ascii")
            pos += name_len
            (size,) = struct.unpack_from("<i", raw, pos)
            pos += 4
            if size < 0 or pos + size * 4 > end:
                raise AcdError(f"tamaño no válido ({size}) para {name!r}")
        except struct.error as exc:
            raise AcdError(f"archivo truncado en la posición {pos}") from exc
        encrypted = raw[pos : pos + size * 4 : 4]
        pos += size * 4
        files[name] = _crypt(encrypted, key, -1)
    return files, header


def pack(files: dict[str, bytes], car_folder_name: str, header: bytes = b"") -> bytes:
    key = create_key(car_folder_name)
    out = bytearray(header)
    for name, data in files.items():
        encoded_name = name.encode("ascii")
        out += struct.pack("<i", len(encoded_name)) + encoded_name
        out += struct.pack("<i", len(data))
        enc = _crypt(data, key, +1)
        words = bytearray(len(enc) * 4)
        words[::4] = enc
        out += words
    return bytes(out)


def read_acd(path: Path) -> tuple[dict[str, bytes], bytes]:
    path = Path(path)
    return unpack(path.read_bytes(), path.parent.name)


def write_acd(path: Path, files: dict[str, bytes], header: bytes = b"") -> None:
    path = Path(path)
    path.write_bytes(pack(files, path.parent.name, header))
