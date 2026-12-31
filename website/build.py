#!/usr/bin/env python3
"""Builds the Simple Sip Phone website into website/_site/.

    pip install -r website/requirements.txt
    python3 website/build.py                       # for checking locally: open website/_site/index.html
    python3 website/build.py --base-url https://www.simplesipphone.app   # as deployed (the workflow passes it)

Most pages are HTML fragments in website/pages/. Each starts with a comment holding its title and
description:

    <!-- title: Get started | description: How to sign in ... -->

setup/ is where a setup link from the MikoPBX module lands when it can't open the app, and
well-known/apple-app-site-association tells iPhones that the app opens those links.

Two pages are made from the repository's own documents, so the site never drifts from them:
Privacy from PRIVACY.md, and What's new from the What's New texts in design/app-store/listing.md
and mikopbx-module/CHANGELOG.md.

Every page gets the shared header and footer below. Links inside pages use {{root}}, so the site
works at any address. No outside fonts, scripts or trackers: everything is served from the site.
"""
import argparse
import html
import posixpath
import re
import shutil
from pathlib import Path

import markdown

HERE = Path(__file__).resolve().parent
REPO = HERE.parent
OUT = HERE / "_site"

SITE = {
    "name": "Simple Sip Phone",
    # The app's App Store page, without a country (such as /il/), so it opens each visitor's own store.
    # Empty: "Get the app" goes to the support page instead.
    "app_store_url": "https://apps.apple.com/app/simple-sip-phone/id6849597540",
    "repo": "https://github.com/royhoshen2023/simple-sip-phone",
    "module_url": "https://github.com/royhoshen2023/simple-sip-phone/releases/latest",
    "issues_url": "https://github.com/royhoshen2023/simple-sip-phone/issues",
}

MENU = [
    ("Features", "#features"),
    ("Get started", "get-started/"),
    ("For admins", "mikopbx/"),
    ("Help", "support/"),
]


# ---------------------------------------------------------------- shared parts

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
       Apple, the Apple logo, iPhone and CarPlay are trademarks of Apple Inc., registered in the U.S. and other
       countries and regions. App Store is a service mark of Apple Inc.</p>
  </div>
</footer>"""


def layout(page: dict, body: str, root: str, base_url: str) -> str:
    key, address = page["key"], page["address"]
    if key == "home":
        full_title = f"{SITE['name']}: your PBX extension on your iPhone"
    else:
        full_title = f"{page['title']} · {SITE['name']}"
    description = page["description"]
    absolute = ""
    if base_url:
        url = f"{base_url}/{address}"
        absolute = (f'<link rel="canonical" href="{url}">\n'
                    f'<meta property="og:url" content="{url}">\n'
                    f'<meta property="og:image" content="{base_url}/assets/og.jpg">\n'
                    f'<meta name="twitter:card" content="summary_large_image">\n')
    robots = '<meta name="robots" content="noindex">\n' if page.get("noindex") else ""
    # Safari on iPhone shows its App Store banner at the top of the page.
    app_id = re.search(r"/id(\d+)", SITE["app_store_url"])
    if app_id:
        robots += f'<meta name="apple-itunes-app" content="app-id={app_id.group(1)}">\n'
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
<meta property="og:site_name" content="{SITE['name']}">
{absolute}{robots}<link rel="icon" href="{root}assets/icon.svg" type="image/svg+xml">
<link rel="icon" href="{root}assets/favicon-32.png" sizes="32x32" type="image/png">
<link rel="apple-touch-icon" href="{root}assets/apple-touch-icon.png">
<script>document.documentElement.className = "js";</script>
<link rel="stylesheet" href="{root}assets/site.css">
<script src="{root}assets/site.js" defer></script>
</head>
<body class="page-{key}">
<a class="skip" href="#main">Skip to content</a>
{header(root, address)}
<main id="main">
{body}
</main>
{footer(root)}
</body>
</html>
"""


def page_head(kicker: str, title: str, lead: str, extra: str = "") -> str:
    return f"""<section class="page-head">
  <div class="wrap">
    <p class="kicker">{kicker}</p>
    <h1>{title}</h1>
    <p class="lead">{lead}</p>{extra}
  </div>
</section>"""


def store_badge(root: str, dark_too: bool) -> str:
    """Apple's "Download on the App Store" badge, unchanged, from assets/badges/ (downloaded from
    Apple's marketing tools). Black, or Apple's white badge in dark mode where the page turns dark."""
    badges = f"{root}assets/badges/app-store"
    dark = f'<source srcset="{badges}-white.svg" media="(prefers-color-scheme: dark)">' if dark_too else ""
    return (f'<a class="store-badge" href="{SITE["app_store_url"]}"><picture>{dark}'
            f'<img src="{badges}-black.svg" alt="Download on the App Store" width="162" height="54"></picture></a>')


def fill(text: str, root: str) -> str:
    """Replaces the {{...}} placeholders in a page."""
    url = SITE["app_store_url"]
    values = {
        "root": root,
        "app_store": url or f"{root}support/#get-the-app",
        # The home page's hero, on the blue gradient in both modes.
        "store_badge": (store_badge(root, dark_too=False) if url else
                        f'<a class="button light" href="{root}support/#get-the-app">Get the app</a>'),
        "get_app": (store_badge(root, dark_too=True) if url else
                    '<p class="get-app-search">On your iPhone, open the App Store and search for '
                    '<strong>Simple Sip Phone</strong>.</p>'),
        "repo": SITE["repo"],
        "module_url": SITE["module_url"],
        "issues_url": SITE["issues_url"],
    }

    def replace(match):
        name = match.group(1)
        if name not in values:
            raise SystemExit(f"Unknown placeholder {{{{{name}}}}}")
        return values[name]
    return re.sub(r"\{\{(\w+)\}\}", replace, text)


# ---------------------------------------------------------------- Markdown

def render_markdown(text: str, source: Path) -> str:
    """Markdown from the repository as HTML. Links relative to the file go to it on GitHub."""
    out = markdown.markdown(text, extensions=["tables", "fenced_code"], output_format="html")
    folder = posixpath.dirname(source.relative_to(REPO).as_posix())

    def link(match):
        attr, target = match.group(1), match.group(2)
        if re.match(r"^(https?:|mailto:|#)", target):
            return match.group(0)
        path = posixpath.normpath(posixpath.join(folder, target.split("#")[0]))
        anchor = "#" + target.split("#", 1)[1] if "#" in target else ""
        return f'{attr}="{SITE["repo"]}/blob/main/{path}{anchor}"'
    out = re.sub(r'(href)="([^"]+)"', link, out)
    # Tables scroll sideways on phones instead of squeezing.
    return out.replace("<table>", '<div class="table-wrap"><table>').replace("</table>", "</table></div>")


# ---------------------------------------------------------------- generated pages

def privacy_page() -> tuple[str, str]:
    source = REPO / "PRIVACY.md"
    text = source.read_text(encoding="utf-8")
    effective = re.search(r"^_(Effective [^_]+)_\s*$", text, re.M)
    if not effective:
        raise SystemExit("PRIVACY.md: no _Effective ..._ line")
    # The page heading and the date go in the header band; the rest is the policy as written.
    body = text[effective.end():]
    head = page_head("Privacy", "Privacy Policy", html.escape(effective.group(1)))
    return head + f'\n<section class="section"><div class="wrap prose policy">\n{render_markdown(body, source)}\n</div></section>', ""


def app_versions() -> list[dict]:
    text = (REPO / "design" / "app-store" / "listing.md").read_text(encoding="utf-8")
    section = text.split("## What's New", 1)[1].split("\n## ", 1)[0]
    versions = []
    for match in re.finditer(r"^\*\*(\d+(?:\.\d+)+)\*\*(?: \(build (\d+)\))?:\s*\n```\n(.*?)\n```", section, re.S | re.M):
        number, build, block = match.groups()
        lines = [line.strip() for line in block.strip().splitlines()]
        headline = lines[0]
        bullets = [line.lstrip("•").strip() for line in lines[1:] if line.startswith("•")]
        versions.append({"number": number, "build": build, "headline": headline, "bullets": bullets})
    first = re.search(r"^\*\*(\d+(?:\.\d+)+):\*\* first version", section, re.M)
    if first:
        versions.append({"number": first.group(1), "build": None, "headline": "The first version.", "bullets": []})
    if not versions:
        raise SystemExit("listing.md: no What's New entries found")
    return versions


def module_versions() -> list[tuple[str, str]]:
    source = REPO / "mikopbx-module" / "CHANGELOG.md"
    text = source.read_text(encoding="utf-8")
    parts = re.split(r"^## (.+?)\s*$", text, flags=re.M)
    # "## 1.10.0" sections, then "## Earlier versions" with one line per older version.
    versions = [(parts[i].replace(" versions", ""), render_markdown(parts[i + 1], source)) for i in range(1, len(parts), 2)]
    if not versions:
        raise SystemExit("CHANGELOG.md: no versions found")
    return versions


def whats_new_page() -> tuple[str, str]:
    app = "".join(
        f"""<article class="version" id="app-{v['number']}">
  <span class="version-tag">{v['number']}</span>
  <h3>{html.escape(v['headline'])}</h3>
  {"<ul>" + "".join(f"<li>{html.escape(b)}</li>" for b in v['bullets']) + "</ul>" if v['bullets'] else ""}
</article>""" for v in app_versions())
    module = "".join(
        f"""<article class="version" id="module-{number.lower()}">
  <span class="version-tag">{number}</span>
  {body}
</article>""" for number, body in module_versions())
    jump = ('\n    <div class="jump"><a href="#app">The app</a><a href="#module">The MikoPBX module</a>'
            '<a href="{{module_url}}">Download the latest module</a></div>')
    head = page_head("What's new", "What's new", "Every version of the app and of its MikoPBX module, newest first.", jump)
    body = f"""{head}
<section class="section" id="app">
  <div class="wrap">
    <h2>The app</h2>
    <p class="section-lead">Simple Sip Phone for iPhone, from the App Store.</p>
    <div class="versions">{app}</div>
  </div>
</section>
<section class="section alt" id="module">
  <div class="wrap">
    <h2>The MikoPBX module</h2>
    <p class="section-lead">Install a new version under <strong>Modules → Install from file</strong> in MikoPBX; it keeps its settings.
      Downloads are on the <a href="{SITE['repo']}/releases">releases page</a>.</p>
    <div class="versions">{module}</div>
  </div>
</section>"""
    return body, ""


def not_found_page() -> tuple[str, str]:
    head = page_head("Error 404", "Page not found", "The page you're looking for isn't here. It may have moved.",
                     '\n    <div class="jump"><a href="{{root}}">Home</a><a href="{{root}}support/">Help &amp; support</a></div>')
    return head, ""


# ---------------------------------------------------------------- pages

# key, address (folder on the site), source: a file in pages/ or a function
PAGES = [
    {"key": "home", "address": "", "source": "index.html"},
    {"key": "get-started", "address": "get-started/", "source": "get-started.html"},
    {"key": "mikopbx", "address": "mikopbx/", "source": "mikopbx.html"},
    {"key": "support", "address": "support/", "source": "support.html"},
    {"key": "whats-new", "address": "whats-new/", "source": whats_new_page,
     "title": "What's new", "description": "Every version of Simple Sip Phone for iPhone and of its free MikoPBX module."},
    {"key": "privacy", "address": "privacy/", "source": privacy_page,
     "title": "Privacy Policy", "description": "What Simple Sip Phone stores, what it sends and to whom: only to your own PBX, Apple, and an optional encrypted push relay."},
    {"key": "open-source", "address": "open-source/", "source": "open-source.html"},
    # Where a setup link from the module lands when it doesn't open the app. Not in the menu or the sitemap.
    {"key": "setup", "address": "setup/", "source": "setup.html", "noindex": True},
    {"key": "404", "address": "404.html", "source": not_found_page, "noindex": True,
     "title": "Page not found", "description": "This page doesn't exist."},
]


def build(base_url: str) -> None:
    # GitHub reports http:// for a custom domain until "Enforce HTTPS" is on, but the site is always
    # served over HTTPS (and .app domains work only over HTTPS), so its own links say https.
    base_url = re.sub(r"^http://", "https://", base_url.rstrip("/"))
    if OUT.exists():
        shutil.rmtree(OUT)
    shutil.copytree(HERE / "assets", OUT / "assets")
    shutil.copy(REPO / "design" / "AppIcon.svg", OUT / "assets" / "icon.svg")
    # Apple's file naming the app that opens setup/ links (universal links). Kept in well-known/ so the
    # workflow's website/** filter sees changes; served at /.well-known/.
    shutil.copytree(HERE / "well-known", OUT / ".well-known")

    for page in PAGES:
        source = page["source"]
        if callable(source):
            body, _ = source()
        else:
            text = (HERE / "pages" / source).read_text(encoding="utf-8")
            meta = re.match(r"\s*<!--\s*title:(.*?)\|\s*description:(.*?)-->\s*", text, re.S)
            if not meta:
                raise SystemExit(f"{source}: the first line must be <!-- title: ... | description: ... -->")
            page["title"], page["description"] = meta.group(1).strip(), " ".join(meta.group(2).split())
            body = text[meta.end():]
        address = page["address"]
        if page["key"] == "404":
            # Served for any unknown address, so its links can't be relative.
            root = (re.sub(r"^https?://[^/]+", "", base_url) + "/") if base_url else "./"
            target = OUT / "404.html"
        else:
            depth = address.count("/")
            root = "../" * depth if depth else "./"
            target = OUT / address / "index.html"
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(fill(layout(page, body, root, base_url), root), encoding="utf-8")
        print(f"  {address or '/'}")

    if base_url:
        urls = "".join(f"  <url><loc>{base_url}/{p['address']}</loc></url>\n" for p in PAGES if not p.get("noindex"))
        (OUT / "sitemap.xml").write_text(
            f'<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n{urls}</urlset>\n',
            encoding="utf-8")
        (OUT / "robots.txt").write_text(f"User-agent: *\nAllow: /\nSitemap: {base_url}/sitemap.xml\n", encoding="utf-8")
    print(f"Built {len(PAGES)} pages into {OUT.relative_to(REPO)}/")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--base-url", default="", help="the site's address, e.g. https://example.com (for links in previews and the sitemap)")
    build(parser.parse_args().base_url)
