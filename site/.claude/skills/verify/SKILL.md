---
name: verify
description: Verify changes to the static project page in site/ by serving it and driving it in a real browser.
---

# Verify the site

The page is static: no build step. Serve `site/` itself as the web root.

```bash
cd site && python3 -m http.server 18766 --bind 127.0.0.1   # pick a free port
```

Drive it with Playwright (preinstalled; `require('playwright')`, no install), in
light and dark, at 1280×900, 768×1024, 390×844 and 360×740 with touch, and in
phone landscape:

- Watch `pageerror`, console errors and any request that leaves `127.0.0.1`
  (there must be none). No sideways scroll; tap targets at least 44×44px.
- Demo: on AWS allocate `/24`, `/23`, `/24`, `/22`, `/24`, `/24`. `#result` must
  show `10.20.10.0/24`, `10.20.12.0/23`, `10.20.11.0/24`, `CAPACITY_EXHAUSTED`,
  `10.20.14.0/24`, `10.20.15.0/24`, as the server answers. "Start over" resets.
- Click a platform in `#map`: the matching `#env-N` is selected. Point at a
  block: a label shows its name and CIDR.
- Theme: `#theme` switches, the choice survives a reload, and the screenshots
  change with it. Repeat with `Storage.prototype` methods throwing.
- Phone menu: `.menu summary`, Escape, tap a link (the menu closes).
- Copy buttons: grant the clipboard permissions, click, read the clipboard.
- `javaScriptEnabled: false`, and a route that aborts `main.js`: text, map and
  menu stay, the controls with the class `js-only` are gone.
- Reduced motion: `document.getAnimations()` is empty after an allocation.

Gotcha: an allocation scrolls the map into view on small screens, so wait about
a second before the next click.
