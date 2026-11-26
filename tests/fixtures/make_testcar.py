"""Generate the synthetic ``testcar`` fixture used by the Python and Go tests.

Everything here is made up for testing, so the repository ships no game
files. Run from the repository root: ``python3 tests/fixtures/make_testcar.py``.
"""
import struct
import sys
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))

from actuner.acd import pack  # noqa: E402

CAR = "testcar"
OUT = Path(__file__).resolve().parent / CAR

TORQUE = [60, 60, 61, 62, 63, 64, 66, 68, 71, 74, 79, 84, 88, 91, 94, 94,
          93, 92, 91, 90, 88, 86, 83, 80, 76, 72, 67, 62, 56, 49, 40, 0]

FILES = {
    "aero.ini": "[HEADER]\nVERSION=3\n\n[WING_0]\nNAME=BODY\nCHORD=1.0\nSPAN=1.0\n",
    "ai.ini": "[GEARS]\nUP=6000\nDOWN=3500\n",
    "car.ini": (
        "[HEADER]\nVERSION=1\t; file format\n\n"
        "[INFO]\nSCREEN_NAME=Test Car SS\n\n"
        "[BASIC]\nTOTALMASS=1100\t\t\t; total vehicle mass in kg, driver included\n"
        "INERTIA=1.6,1.50,4.0\n\n"
        "[FUEL]\nFUEL=30\nMAX_FUEL=35\n"
    ),
    "drivetrain.ini": (
        "[HEADER]\nVERSION=3\n\n"
        "[TRACTION]\nTYPE=FWD\t\t\t; driven wheels\n\n"
        "[GEARS]\nCOUNT=5\t\t\t\t; forward gears\nGEAR_R=-3.818\n"
        "; ratios, one line per forward gear\n"
        "GEAR_1=3.909\nGEAR_2=2.238\nGEAR_3=1.52\nGEAR_4=1.156\nGEAR_5=0.872\n"
        "FINAL=3.353000\t\t; final drive\n\n"
        "[DIFFERENTIAL]\nPOWER=0.04\nCOAST=0.04\nPRELOAD=0\n\n"
        "[GEARBOX]\nCHANGE_UP_TIME=250\nCHANGE_DN_TIME=270\n\n"
        "[CLUTCH]\nMAX_TORQUE=300\n\n"
        "[AUTO_SHIFTER]\nUP=6250\nDOWN=3200\n"
    ),
    "engine.ini": (
        "[HEADER]\nVERSION=1\nPOWER_CURVE=power.lut\t\t; torque table\n"
        "COAST_CURVE=FROM_COAST_REF\n\n"
        "[ENGINE_DATA]\nINERTIA=0.165\nMINIMUM=850\nLIMITER=6500\nLIMITER_HZ=20\n\n"
        "[COAST_REF]\nRPM=7000\nTORQUE=50\nNON_LINEARITY=0\n\n"
        "[TURBO_0]\nLAG_DN=0.99\nLAG_UP=0.995\nMAX_BOOST=1.38\nWASTEGATE=1.18\n"
        "DISPLAY_MAX_BOOST=1.18\nREFERENCE_RPM=2000\nGAMMA=2.5\n\n"
        "[DAMAGE]\nTURBO_BOOST_THRESHOLD=1.40\nRPM_THRESHOLD=6700\n"
    ),
    "power.lut": "".join(f"{i * 250}|{nm}\n" for i, nm in enumerate(TORQUE)),
    "tyres.ini": "[HEADER]\nVERSION=10\n\n[FRONT]\nNAME=Test\nRADIUS=0.30815\n\n[REAR]\nNAME=Test\nRADIUS=0.30815\n",
}

UI_CAR = """{
\t"name": "Test Car",
\t"brand": "Testing",
\t"description": "A made-up car for the test suite.<br/><br/>
\tSmall, turbocharged and plenty of fun.",
\t"tags": ["test", "fwd", "turbo"],
\t"specs":
\t{
\t\t"bhp": "160bhp",
\t\t"torque": "230Nm",
\t\t"weight": "1025kg",
\t\t"topspeed": "211km/h",
\t\t"acceleration": "7.4s 0-100",
\t\t"pwratio": "6.40kg/hp",
\t\t"range": 68
\t},
\t"torqueCurve": [["0","0"], ["3000","230"], ["6500","172"]],
\t"powerCurve": [["0","0"], ["3000","97"], ["6500","157"]]
}
"""

def badge_png(size: int = 16) -> bytes:
    """A plain yellow square: a stand-in brand badge."""
    def chunk(kind: bytes, data: bytes) -> bytes:
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    row = b"\x00" + b"\xf2\xb7\x05\xff" * size
    return (b"\x89PNG\r\n\x1a\n"
            + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(row * size))
            + chunk(b"IEND", b""))


if __name__ == "__main__":
    (OUT / "ui").mkdir(parents=True, exist_ok=True)
    data = {name: text.encode("ascii") for name, text in FILES.items()}
    (OUT / "data.acd").write_bytes(pack(data, CAR))
    (OUT / "ui" / "ui_car.json").write_text(UI_CAR, encoding="utf-8")
    (OUT / "ui" / "badge.png").write_bytes(badge_png())
    print(f"wrote {OUT}")
