#!/usr/bin/env python3
"""Checks the built site in website/_site/ and fails if something is wrong:

- every link and image inside the site points to a file that exists, and every #anchor to an id on that page;
- nothing is loaded from other sites (images, scripts, styles), so visitors' browsers contact only this site,
  except Paddle.js on pay/, the checkout for push relay plans;
- .well-known/apple-app-site-association is valid JSON that names an app for the setup/ page, which exists.

    python3 website/build.py && python3 website/check.py
    python3 website/check.py --base-path /simple-sip-phone    # when built with a --base-url that has a path

Links to other sites are listed but not fetched.
"""
import argparse
import html
import json
import re
import sys
from pathlib import Path
from urllib.parse import unquote

SITE = Path(__file__).resolve().parent / "_site"

# The only things a page may load from another site: the page, and what it loads.
ALLOWED_OUTSIDE = {"pay/index.html": {"https://cdn.paddle.com/paddle/v2/paddle.js"}}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--base-path", default="", help="the path the site is served under, for the 404 page's absolute links")
    base_path = parser.parse_args().base_path.rstrip("/")

    pages = sorted(SITE.rglob("*.html"))
    if not pages:
        print("No pages: run website/build.py first.")
        return 1
    ids = {page: set(re.findall(r'\sid="([^"]+)"', page.read_text(encoding="utf-8"))) for page in pages}
    problems, outside = [], set()

    for page in pages:
        name = page.relative_to(SITE)
        text = page.read_text(encoding="utf-8")
        for tag, attrs in re.findall(r"<(\w+)\b([^>]*)>", text):
            found = re.search(r'\s(?:href|src|srcset)="([^"]*)"', attrs)
            if not found:
                continue
            url = html.unescape(found.group(1)).split()[0] if found.group(1).strip() else ""
            if re.match(r"^[a-z][a-z0-9+.-]*:", url):
                # A plain link is fine; anything the browser fetches by itself is not.
                loads = tag in ("img", "script", "source", "iframe", "video", "audio") or (
                    tag == "link" and not re.search(r'rel="canonical"', attrs))
                if loads and url not in ALLOWED_OUTSIDE.get(name.as_posix(), set()):
                    problems.append(f"{name}: loads {url} from another site")
                elif tag == "a":
                    outside.add(url)
                continue
            path, _, anchor = url.partition("#")
            if path.startswith("/"):
                if not path.startswith(base_path + "/"):
                    problems.append(f"{name}: {url} is outside the site's path {base_path or '/'}")
                    continue
                target = SITE / unquote(path[len(base_path) + 1:])
            else:
                target = page if path == "" else page.parent / unquote(path)
            target = target.resolve()
            if target.is_dir():
                target = target / "index.html"
            if not target.exists():
                problems.append(f"{name}: {url} points to a missing file")
            elif anchor and target.suffix == ".html" and anchor not in ids.get(target, set()):
                problems.append(f"{name}: {url} points to a missing #{anchor}")

    # Setup links from the MikoPBX module open the app only if Apple's file names it for setup/.
    aasa = ".well-known/apple-app-site-association"
    try:
        details = json.loads((SITE / aasa).read_text(encoding="utf-8"))["applinks"]["details"]
        if not any(d.get("appIDs") and "/setup/*" in [c.get("/") for c in d.get("components", [])] for d in details):
            problems.append(f"{aasa}: no app is named for /setup/*")
    except (OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        problems.append(f"{aasa}: {error!r}")
    if not (SITE / "setup" / "index.html").exists():
        problems.append("setup/: the page setup links land on is missing")

    print(f"Checked {len(pages)} pages. Links to other sites: {len(outside)}")
    for url in sorted(outside):
        print(f"  {url}")
    if problems:
        print(f"\n{len(problems)} problem(s):")
        for problem in problems:
            print(f"  {problem}")
        return 1
    print("No broken links, and nothing loaded from other sites.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
