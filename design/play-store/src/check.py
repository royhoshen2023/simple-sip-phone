"""Checks the Play listing against Play's limits: python3 check.py (see ../README.md)."""
import re
import struct
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
LIMITS = {"App name": 30, "Short description": 80, "Full description": 4000}


def section(text, heading):
    """The text under a ### heading, up to the next heading."""
    m = re.search(rf"^### {re.escape(heading)} \(\d+ max\)\n(.*?)(?=^#)", text, re.S | re.M)
    return m.group(1).strip() if m else None


def png_size(path):
    data = path.read_bytes()[:26]
    width, height = struct.unpack(">II", data[16:24])
    return width, height, data[25]   # colour type: 2 is RGB, 6 is RGB with alpha


def main():
    problems = []
    listing = (ROOT / "listing.md").read_text()
    for heading, limit in LIMITS.items():
        text = section(listing, heading)
        if text is None:
            problems.append(f"listing.md has no '### {heading} ({limit} max)'")
            continue
        print(f"{heading}: {len(text)} of {limit}")
        if len(text) > limit:
            problems.append(f"{heading} is {len(text)} characters, over {limit}")
    notes = re.search(r"\*\*Release notes\*\* \(500 max\):\n```\n(.*?)\n```", listing, re.S)
    if notes:
        print(f"Release notes: {len(notes.group(1))} of 500")
        if len(notes.group(1)) > 500:
            problems.append("the release notes are over 500 characters")
        # They're the newest version in android/CHANGELOG.md, with Play's bullets.
        changelog = (ROOT.parent.parent / "android" / "CHANGELOG.md").read_text()
        newest = re.search(r"^## .*?\n\n(.*?)(?=\n## |\Z)", changelog, re.S | re.M).group(1).strip()
        if newest.replace("\n- ", "\n• ") != notes.group(1).strip():
            problems.append("the release notes differ from the newest version in android/CHANGELOG.md")

    images = {"icon-512.png": (512, 512), "feature-graphic.png": (1024, 500)}
    shots = sorted((ROOT / "screenshots").glob("*.png"))
    if not 2 <= len(shots) <= 8:
        problems.append(f"{len(shots)} phone screenshots: Play takes 2 to 8")
    for shot in shots:
        images[f"screenshots/{shot.name}"] = (1080, 1920)
    for name, size in images.items():
        width, height, colour = png_size(ROOT / name)
        print(f"{name}: {width} x {height}{' (alpha)' if colour == 6 else ''}")
        if (width, height) != size:
            problems.append(f"{name} is {width} x {height}, not {size[0]} x {size[1]}")
        if colour == 6 and name != "icon-512.png":
            problems.append(f"{name} has an alpha channel, which Play refuses for screenshots and the feature graphic")

    for p in problems:
        print("PROBLEM:", p)
    sys.exit(1 if problems else 0)


if __name__ == "__main__":
    main()
