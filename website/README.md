# Simple Sip Phone website

A static site with no outside fonts, scripts or trackers. `build.py` wraps each page in `pages/` in the shared
header and footer and writes the site to `website/_site/` (not committed).

```bash
python3 website/build.py
```

Open `website/_site/index.html` in a browser to check it.

- **Pages:** `pages/*.html`. Each starts with `<!-- title: ... | description: ... -->`. Write links as
  `{{root}}get-started/` so they work at any address. Other placeholders: `{{app_store}}`, `{{module_url}}`,
  `{{repo}}` and `{{issues_url}}`, set in `SITE` at the top of `build.py`.
- **Style:** `assets/site.css`, with light and dark mode. The colours match the app icon and the App Store screenshots.
- **Phone images:** `assets/phones/*.webp` come from the App Store screenshot generator. After changing a
  screen in `design/app-store/src/gen.py`:

  ```bash
  cd design/app-store/src && python3 gen.py web && node shoot.js
  ```

  Then convert each `web-*.png` to `website/assets/phones/<name>.webp` (WebP, quality 86) and delete the
  generated `web-*` files.
- **Icon:** the build copies `design/AppIcon.svg`. `assets/apple-touch-icon.png` and `assets/favicon-32.png`
  are made from the app's 1024 px icon.
