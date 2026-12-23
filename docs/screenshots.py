#!/usr/bin/env python3
"""Regenerate docs/screenshots/*.png from the --demo data.

Needs go, tmux, Google Chrome and ImageMagick. Run from anywhere: python3 -I docs/screenshots.py
"""
import html
import json
import pathlib
import re
import shutil
import subprocess
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parent.parent
OUT = ROOT / "docs" / "screenshots"
COLS, ROWS, CELL_W, CELL_H = 110, 31, 10, 20
TAGS = "goffi_static,vtui_nogogpu,vtui_noebiten,vtui_nococoa"
SOCKET = "lvm-explorer-screenshots"


def down(n):
    return ["Home"] + ["Down"] * n


# Tree rows of the demo machine, counted from the top.
VG_DATA, MEDIA, POOL, SPARE = 15, 18, 19, 23

# name: (which binary, keys to send; a tuple is typed literally)
SHOTS = {
    "main": ("root", []),
    "volume-group": ("root", down(VG_DATA) + ["Tab"] + ["Down"] * 7),
    "thin-pool": ("root", down(POOL)),
    "extend": ("root", down(MEDIA) + ["F7", "Enter", ("1G",), "Enter"]),
    "remove": ("root", down(SPARE) + ["F7", ("r",)]),
    "refused": ("root", down(MEDIA) + ["F7", ("d",)]),
    "read-only": ("user", down(VG_DATA)),
}


def build(tmp):
    """Build the program, and a copy that shows the demo as a regular user."""
    main = ROOT / "cmd" / "lvm-explorer" / "main.go"
    source = main.read_text()
    demo = "opts.Source, opts.Runner = collect.New(demo.System(true), true), demo.Runner{}"
    if demo not in source:
        raise SystemExit("cmd/lvm-explorer/main.go changed: update this script")
    user = source.replace(demo, "opts.Source, opts.Demo = collect.New(demo.System(false), false), false")
    (tmp / "main.go").write_text(user)
    (tmp / "overlay.json").write_text(json.dumps({"Replace": {str(main): str(tmp / "main.go")}}))
    for name, extra in (("root", []), ("user", ["-overlay", str(tmp / "overlay.json")])):
        subprocess.run(["go", "build", "-tags", TAGS, *extra, "-o", str(tmp / name), "./cmd/lvm-explorer"],
                       cwd=ROOT, check=True)


def tmux(*args):
    return subprocess.run(["tmux", "-L", SOCKET, *args], check=True, capture_output=True, text=True).stdout


def capture(binary, keys):
    tmux("-f", "/dev/null", "new-session", "-d", "-s", "s", "-x", str(COLS), "-y", str(ROWS),
         "-e", "TERM=xterm-256color", "-e", "COLORTERM=truecolor", f"{binary} --demo")
    try:
        time.sleep(2)
        for key in keys:
            tmux("send-keys", "-t", "s", *(["-l", key[0]] if isinstance(key, tuple) else [key]))
            time.sleep(0.4)
        time.sleep(1)
        return tmux("capture-pane", "-e", "-p", "-N", "-t", "s")
    finally:
        tmux("kill-session", "-t", "s")


BASIC = ["000000", "aa0000", "00aa00", "aa5500", "0000aa", "aa00aa", "00aaaa", "aaaaaa",
         "555555", "ff5555", "55ff55", "ffff55", "5555ff", "ff55ff", "55ffff", "ffffff"]


def indexed(n):
    if n < 16:
        return BASIC[n]
    if n < 232:
        levels = [0, 95, 135, 175, 215, 255]
        n -= 16
        return "%02x%02x%02x" % (levels[n // 36], levels[n // 6 % 6], levels[n % 6])
    return "%02x%02x%02x" % ((8 + (n - 232) * 10,) * 3)


def cells(screen):
    """Turn text with SGR escapes into rows of (character, fg, bg)."""
    rows = []
    fg, bg = "aaaaaa", "000000"
    for line in screen.rstrip("\n").split("\n"):
        row = []
        for code, char in re.findall(r"\x1b\[([0-9;]*)m|([^\x1b])", line):
            if char:
                row.append((char, fg, bg))
                continue
            p = [int(v or 0) for v in code.split(";")]
            while p:
                v = p.pop(0)
                if v == 0:
                    fg, bg = "aaaaaa", "000000"
                elif v in (38, 48):
                    if p.pop(0) == 2:
                        colour = "%02x%02x%02x" % (p.pop(0), p.pop(0), p.pop(0))
                    else:
                        colour = indexed(p.pop(0))
                    fg, bg = (colour, bg) if v == 38 else (fg, colour)
                elif 30 <= v <= 37 or 90 <= v <= 97:
                    fg = BASIC[v - 30 if v < 90 else v - 82]
                elif 40 <= v <= 47 or 100 <= v <= 107:
                    bg = BASIC[v - 40 if v < 100 else v - 92]
                elif v == 39:
                    fg = "aaaaaa"
                elif v == 49:
                    bg = "000000"
        rows.append(row)
    return rows


SHADES = {"█": 1.0, "▓": 0.72, "▒": 0.48, "░": 0.22}


def page(rows):
    parts = ["<!DOCTYPE html><meta charset='utf-8'><style>"
             "body{margin:0;background:#000;overflow:hidden}"
             f"div{{position:absolute;width:{CELL_W}px;height:{CELL_H}px}}"
             f"span{{position:absolute;font:16px/{CELL_H}px 'DejaVu Sans Mono',monospace;white-space:pre}}"
             "</style>"]
    for y, row in enumerate(rows):
        for x, (char, fg, bg) in enumerate(row):
            at = f"left:{x * CELL_W}px;top:{y * CELL_H}px"
            parts.append(f"<div style='{at};background:#{bg}'></div>")
            if char in SHADES:
                # Bars are drawn, not typeset, so that they are solid and rows
                # stay apart. A scroll bar, under its arrow, fills its cells.
                above = y - 1
                while above >= 0 and x < len(rows[above]) and rows[above][x][0] in SHADES:
                    above -= 1
                scroll = above >= 0 and x < len(rows[above]) and rows[above][x][0] == "▲"
                top, height = (y * CELL_H, CELL_H) if scroll else (y * CELL_H + 3, CELL_H - 6)
                parts.append(f"<div style='left:{x * CELL_W}px;top:{top}px;height:{height}px;"
                             f"background:#{fg};opacity:{SHADES[char]}'></div>")
            elif char != " ":
                parts.append(f"<span style='{at};color:#{fg}'>{html.escape(char)}</span>")
    return "".join(parts)


def main():
    chrome = shutil.which("google-chrome") or shutil.which("chromium")
    if not chrome:
        raise SystemExit("Google Chrome or Chromium is needed")
    OUT.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as name:
        tmp = pathlib.Path(name)
        build(tmp)
        for shot, (binary, keys) in SHOTS.items():
            (tmp / f"{shot}.html").write_text(page(cells(capture(tmp / binary, keys))))
            subprocess.run([chrome, "--headless", "--disable-gpu", "--hide-scrollbars",
                            f"--user-data-dir={tmp / 'chrome'}", "--force-device-scale-factor=1",
                            # Headless Chrome keeps some of the window for itself.
                            f"--window-size={COLS * CELL_W},{ROWS * CELL_H + 200}",
                            f"--screenshot={OUT / (shot + '.png')}", (tmp / f"{shot}.html").as_uri()],
                           check=True, capture_output=True)
            png = str(OUT / f"{shot}.png")
            subprocess.run(["convert", png, "-crop", f"{COLS * CELL_W}x{ROWS * CELL_H}+0+0", "+repage",
                            "-strip", png], check=True)
            print(shot)


if __name__ == "__main__":
    main()
