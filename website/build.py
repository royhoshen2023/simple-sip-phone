#!/usr/bin/env python3
"""Builds the Simple Sip Phone website into website/_site/.

    python3 website/build.py

Each page in website/pages/ is an HTML fragment. Its first line is a comment with the page's
title and description:

    <!-- title: Get started | description: How to sign in ... -->

The build wraps every page in the shared header and footer below, copies website/assets/, and
takes the app icon from design/AppIcon.svg. Links inside pages use {{root}} so the site works at
any address: on GitHub Pages under /sip-client-ios/, or at the root of its own domain.
No outside fonts, scripts or trackers: everything is served from the site itself.
"""
import html
import re
import shutil
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent
OUT = HERE / "_site"

SITE = {
    "name": "Simple Sip Phone",
    # The app's App Store page. Empty until it's known: the buttons then point to the support page.
    "app_store_url": "",
    "repo": "https://github.com/royhoshen2023/sip-client-ios",
    "module_url": "https://github.com/royhoshen2023/sip-client-ios/releases/latest",
    "issues_url": "https://github.com/royhoshen2023/sip-client-ios/issues",
}

# (file in pages/, address, menu entry or None)
PAGES = [
    ("index.html", "", None),
]

MENU = [
    ("Features", "#features"),
    ("Get started", "get-started/"),
    ("For admins", "mikopbx/"),
    ("Help", "support/"),
]


def header(root: str, current: str) -> str:
    links = "".join(
        f'<a href="{root}{href}"{" aria-current=\"page\"" if href == current else ""}>{label}</a>'
        for label, href in MENU
    )
    return f"""<header class="nav">
  <div class="wrap nav-bar">
    <a class="brand" href="{root}"><img src="{root}assets/icon.svg" alt="" width="28" height="28"><span>{SITE["name"]}</span></a>
    <button class="nav-toggle" type="button" aria-expanded="false" aria-controls="nav-links" aria-label="Menu">
      <span></span><span></span>
    </button>
    <nav id="nav-links" class="nav-links" aria-label="Main">
      {links}
      <a class="button small" href="{{{{app_store}}}}">Get the app</a>
    </nav>
  </div>
</header>"""


def footer(root: str) -> str:
    return f"""<footer class="footer">
  <div class="wrap footer-grid">
    <div class="footer-brand">
      <a class="brand" href="{root}"><img src="{root}assets/icon.svg" alt="" width="28" height="28"><span>{SITE["name"]}</span></a>
      <p>Your PBX extension on your iPhone.</p>
    </div>
    <div>
      <h2>App</h2>
      <a href="{root}#features">Features</a>
      <a href="{root}get-started/">Get started</a>
      <a href="{root}whats-new/">What's new</a>
    </div>
    <div>
      <h2>For admins</h2>
      <a href="{root}mikopbx/">MikoPBX module</a>
      <a href="{SITE["module_url"]}">Download the module</a>
    </div>
    <div>
      <h2>Help</h2>
      <a href="{root}support/">Support</a>
      <a href="{root}privacy/">Privacy</a>
      <a href="{root}open-source/">Open source</a>
      <a href="{SITE["repo"]}">GitHub</a>
    </div>
  </div>
  <div class="wrap footer-legal">
    <p>© 2026 royhoshen2023 · Free software under the GNU GPL v3.</p>
    <p>Simple Sip Phone is an independent project, not made by or affiliated with Apple or MikoPBX.
       Apple, iPhone and CarPlay are trademarks of Apple Inc.</p>
  </div>
</footer>"""


def layout(title: str, description: str, body: str, root: str, current: str, key: str) -> str:
    full_title = SITE["name"] if not title else f"{title} · {SITE['name']}"
    if key == "home":
        full_title = f"{SITE['name']}: your PBX extension on your iPhone"
    return f"""<!doctype html>
<html lang="en" class="no-js">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{html.escape(full_title)}</title>
<meta name="description" content="{html.escape(description)}">
<meta name="color-scheme" content="light dark">
<meta name="theme-color" content="#2442B8">
<meta property="og:title" content="{html.escape(full_title)}">
<meta property="og:description" content="{html.escape(description)}">
<meta property="og:type" content="website">
<link rel="icon" href="{root}assets/icon.svg" type="image/svg+xml">
<link rel="icon" href="{root}assets/favicon-32.png" sizes="32x32" type="image/png">
<link rel="apple-touch-icon" href="{root}assets/apple-touch-icon.png">
<script>document.documentElement.className = "js";</script>
<link rel="stylesheet" href="{root}assets/site.css">
<script src="{root}assets/site.js" defer></script>
</head>
<body class="page-{key}">
<a class="skip" href="#main">Skip to content</a>
{header(root, current)}
<main id="main">
{body}
</main>
{footer(root)}
</body>
</html>
"""


def fill(text: str, root: str) -> str:
    """Replaces the {{...}} placeholders in a page."""
    app_store = SITE["app_store_url"] or f"{root}support/#get-the-app"
    values = {
        "root": root,
        "app_store": app_store,
        "repo": SITE["repo"],
        "module_url": SITE["module_url"],
        "issues_url": SITE["issues_url"],
    }
    def replace(match):
        name = match.group(1)
        if name not in values:
            raise KeyError(f"unknown placeholder {{{{{name}}}}}")
        return values[name]
    return re.sub(r"\{\{(\w+)\}\}", replace, text)


def build() -> None:
    if OUT.exists():
        shutil.rmtree(OUT)
    shutil.copytree(HERE / "assets", OUT / "assets")
    shutil.copy(REPO / "design" / "AppIcon.svg", OUT / "assets" / "icon.svg")

    for name, address, menu in PAGES:
        source = (HERE / "pages" / name).read_text(encoding="utf-8")
        meta = re.match(r"\s*<!--\s*title:(.*?)\|\s*description:(.*?)-->\s*", source, re.S)
        if not meta:
            raise SystemExit(f"{name}: the first line must be <!-- title: ... | description: ... -->")
        title, description = meta.group(1).strip(), " ".join(meta.group(2).split())
        body = source[meta.end():]
        depth = address.count("/")
        root = "../" * depth if depth else "./"
        key = name.removesuffix(".html").replace("index", "home")
        page = fill(layout(title, description, body, root, address, key), root)
        target = OUT / address / "index.html"
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(page, encoding="utf-8")
        print(f"  {address or '/'}")
    print(f"Built {len(PAGES)} page(s) into {OUT.relative_to(REPO)}/")


if __name__ == "__main__":
    build()
