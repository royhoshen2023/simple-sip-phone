# Simple Sip Phone website

A static site with no outside fonts, scripts or trackers (except Paddle.js on the checkout page, `pay/`). `build.py` wraps each page in `pages/` in the shared
header and footer and writes the site to `website/_site/` (not committed).

```bash
pip install -r website/requirements.txt
python3 website/build.py && python3 website/check.py
```

Open `website/_site/index.html` in a browser to check it. `check.py` fails on a broken link or anchor,
or on anything loaded from another site. On GitHub, the **Website** workflow runs both and publishes
the site on GitHub Pages: see [DEPLOY.md](../DEPLOY.md#the-website).

- **Made from the repository's own documents:** the Privacy page is `PRIVACY.md`, and What's new comes from
  the What's New texts in `design/app-store/listing.md` and from `mikopbx-module/CHANGELOG.md`. Change those,
  not the site.

- **Pages:** `pages/*.html`. Each starts with `<!-- title: ... | description: ... -->`. Write links as
  `{{root}}get-started/` so they work at any address. Other placeholders: `{{app_store}}`, `{{module_url}}`,
  `{{repo}}`, `{{issues_url}}` and `{{billing_contact}}` (from `billing_email`), set in `SITE` at the top of `build.py`.
- **Push relay plans:** `pricing/` and `terms/` (`pages/pricing.html`, `pages/terms.html`) are for PBX owners;
  the apps never link to them. Their prices must match the prices in Paddle. `pay/` is Paddle's default
  payment link: the relay's plans page sends the browser there with `?_ptxn=txn_…`, and Paddle.js opens the
  checkout. It's made by `pay_page()` in `build.py` and loads Paddle.js only once `paddle_client_token` is
  set in `SITE` (`test_…` for the sandbox, `live_…` for live). `check.py` allows that one script on that one
  page.
- **Setup links:** `setup/` (`pages/setup.html` and `assets/setup.js`) is where a setup link from the
  MikoPBX module lands when it can't open the app. It shows the account from the link's `#` part, never
  the password, and isn't in the menu or the sitemap. `well-known/apple-app-site-association` is served at
  `/.well-known/` and tells iPhones that the app (team XPW47L5J64) opens `/setup/` links; `check.py`
  checks it. The app reads the same link format in `SipPhone/SIP/SetupLink.swift`.
- **Style:** `assets/site.css`, with light and dark mode. The colours match the app icon and the App Store screenshots.
- **Phone images:** `assets/phones/*.webp` come from the App Store screenshot generator. After changing a
  screen in `design/app-store/src/gen.py`:

  ```bash
  cd design/app-store/src && python3 gen.py web && node shoot.js
  ```

  Then convert each `web-*.png` to `website/assets/phones/<name>.webp` (WebP, quality 86) and delete the
  generated `web-*` files. `7-setup` (the Set up sheet a setup link opens) is on the website only, not in the
  App Store screenshots: it's in `WEB_ONLY` in gen.py.
- **Link preview image:** `assets/og.jpg` (1200×630), from `og/og.html`: run `node website/og/render.js`, then
  save `website/og/og.png` as `assets/og.jpg` (JPEG, quality 88).
- **App Store badge:** `assets/badges/` holds Apple's official "Download on the App Store" badges (black, and
  white for dark backgrounds), downloaded unchanged from Apple's marketing tools
  (`https://toolbox.marketingtools.apple.com/api/badges/download-on-the-app-store/<black|white>/en-us`).
  Apple's guidelines: don't edit them, keep them at least 40 px high with clear space around them, and keep the
  trademark line in the footer. The App Store link is `app_store_url` in `build.py`.
- **Icon:** the build copies `design/AppIcon.svg`. `assets/apple-touch-icon.png` and `assets/favicon-32.png`
  are made from the app's 1024 px icon.
