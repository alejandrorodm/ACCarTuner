# AC Car Tuner

Decrypts an Assetto Corsa car's `data.acd` and lets you tune it interactively
in a desktop window or the browser (interface in Spanish): engine power curve, rev limiter, turbo, gear count and ratios,
final drive, traction layout, differential, clutch, mass and fuel. Any file
inside the archive can also be edited as raw text.

No dependencies beyond Python 3.10+.

## Windows app (.exe)

`ACCarTuner.exe` is a single 7 MB file with no installer and nothing else to
download: it opens the tuner in its own window using Edge WebView2, which
Windows 10 and 11 already include. On first start it looks for Assetto Corsa in
every Steam library; if it can't find it, it asks for the `content\cars`
folder with an "Examinar…" (browse) button. The folder is remembered in
`%APPDATA%\ACCarTuner\config.json` and can be changed from the sidebar.

The app is written in Go and builds from any OS, no C compiler needed:

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=0.1.0" -o dist/ACCarTuner.exe .
```

The icon lives in `winres/` (`icon.svg` and its PNG sizes) and is compiled
into `rsrc_windows_amd64.syso`, which `go build` picks up automatically for
Windows. After changing the PNGs, regenerate it with:

```bash
go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64 --out rsrc
```

The "Windows exe" GitHub workflow does the same and attaches the exe to the
run. On Linux or macOS, `go run . -cars <folder>` serves the same UI to the
browser (`-browser` does that on Windows too).

| Flag | Meaning |
| --- | --- |
| `-cars PATH` | Cars folder to open (otherwise the remembered or detected one) |
| `-browser` | Use the default browser instead of a window |
| `-port N` | Port (default 8765 in browser mode, any free port in a window) |
| `-no-browser` | In browser mode, don't open a tab |

The original Python version in `actuner/` still runs from source
(`python3 -m actuner`) and produces byte-identical results; the web UI in
`actuner/web` is shared by both.

## Updates

Download the latest `ACCarTuner.exe` from the
[Releases page](https://github.com/alejandrorodm/ACCarTuner/releases/latest).
After that, the app updates itself: at start-up it asks GitHub for the latest
release and, when there is a newer one, shows "Nueva versión … disponible" in
the sidebar with its notes and an "Actualizar y reiniciar" button. "Buscar
actualizaciones" checks again by hand.

Updating downloads `ACCarTuner.exe` from this repository's release, checks it
against the `ACCarTuner.exe.sha256` published in the same release, replaces
the running exe (the old one is kept as `ACCarTuner.exe.old` until the next
start) and restarts. If the exe sits in a folder without write access, such as
Program Files, the app says so and the update has to be downloaded by hand.

To publish a version, push a tag: the workflow tests, builds the exe with that
version number inside and creates the release with both files.

```bash
git tag v0.2.0 && git push origin v0.2.0
```

Local builds without `-X main.version=…` report "Versión de desarrollo" and
never update themselves.

## Run from source

```bash
python3 -m actuner --cars "/path/to/assettocorsa/content/cars"
```

The Steam install folder is detected automatically on Linux and Windows, so
`--cars` is usually optional. A browser tab opens at `http://127.0.0.1:8765/`.

| Option | Meaning |
| --- | --- |
| `--cars PATH` | Folder that holds the car folders |
| `--port N` | Port to listen on (default 8765) |
| `--no-browser` | Do not open a browser tab |

## What it does

- **Garage**: pick a brand from its logo, like in Content Manager, then a car.
  Logos are each car's own `ui/badge.png` and brands come from
  `ui/ui_car.json`, so they always match your installed cars; the repository
  ships no logos.

- **Engine**: live dyno chart of torque and power (original curve shown dashed),
  a power multiplier, a "target peak hp" that scales the whole curve, editable
  curve points, limiter, idle, inertia, damage thresholds and turbo settings.
  Turbo boost is included in the chart using the `MAX_BOOST`, `WASTEGATE`,
  `REFERENCE_RPM` and `GAMMA` values, so the figures are an estimate.
- **Gearbox**: add or remove gears, ratio sliders, final drive, traction type
  (RWD, FWD, AWD, AWD2), shift times, differential, clutch and auto shifter.
  A gear chart shows road speed in each gear up to the limiter.
- **Chassis**: total mass and fuel.
- **Files**: edit any file in the archive, unpack the archive to a `data`
  folder, or restore the original.

## Saving and backups

Saving re-encrypts and rewrites `data.acd`. The first save copies the original
to `data.acd.bak`; later saves never overwrite that backup, and "Restaurar el
data.acd original" copies it back. Only values you changed are rewritten;
comments and formatting in the INI files are kept.

Cars that only have a `data` folder are edited in place.

## Versions

The "Versiones" tab saves named versions of a car, with optional notes, so you
can keep several setups (street, 250 hp, rain…) and switch between them.

- Each version is a **full snapshot**, not a list of changes: a copy of the
  saved `data.acd` and `ui/ui_car.json` plus `version.json` (name, notes, date,
  peak power, torque and mass). Any version restores on its own, even after
  others are deleted. They live in `<car>/tuner_versions/<date-time>/` and take
  roughly the size of the car's `data.acd` each.
- "Ver cambios" compares a version with the car as currently saved and lists
  every value that differs.
- Restoring a version, or the "Original del juego", first saves the current
  state as an automatic version, so nothing is lost.
- Unsaved edits are not part of a version: save them first.

## In-game specs

With "Actualizar datos del menú del juego" ticked (the default), saving also rewrites
`ui/ui_car.json`, which is what the game menus show:

- `bhp`, `torque`, `pwratio`, `torqueCurve` and `powerCurve` come from the
  tuned curve, including the estimated turbo boost, up to the limiter.
- `weight` is `TOTALMASS` minus 75 kg for the driver.
- `topspeed` and `acceleration` are left untouched, because they depend on
  aero and grip that this tool does not simulate.

Each value keeps its original style (`160bhp` or `218 bhp`), and curves keep
their text or number format. The first update keeps `ui_car.json.bak`, and
"Restaurar el data.acd original" puts back both files. If `ui_car.json` is missing or
unreadable, the tuning is still saved and a warning says why.

Modified cars fail the checksum on servers that enforce it, so use them offline
or on servers where you control the car files.

## How data.acd works

The archive is a list of entries: name length, name, data length, then one
32-bit word per byte. Each byte is shifted by a key derived from the car
folder name, so the folder must keep its original name. See `actuner/acd.py`.

## Tests

```bash
go test ./...
python3 -m unittest
```

Tests use `tests/fixtures/testcar`, a made-up car generated by
`tests/fixtures/make_testcar.py`, so the repository contains no game files.
To also check against a real archive, copy a car's `data.acd` to
`tests/fixtures/real/abarth500/` (ignored by git); those tests are skipped
otherwise.
