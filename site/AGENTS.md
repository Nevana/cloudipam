# Agent instructions: project website

These rules apply to everything under `site/`. They add to the root
[AGENTS.md](../AGENTS.md); where both speak, the stricter rule wins. The page
shows what cloudipam does, lets people try an allocation, and points them to
the providers, the install commands and the docs. No sales pitch, no pricing.

## 1. Tech stack and constraints

- Semantic HTML5, modern CSS and vanilla JavaScript (`type="module"`). No build
  step: the files in `site/` are the site.
- No frameworks, CDNs, remote fonts, analytics or third-party embeds (GDPR).
  Every asset is served from this repository. Fonts are self-hosted WOFF2 files
  in `assets/fonts/` with their license.
- Icons and drawings are inline SVG that take their colours from the page
  tokens: `aria-hidden="true"` when decorative, `role="img"` plus `aria-label`
  when they carry meaning.
- The page must work without JavaScript. All text, the map and the drawings are
  in `index.html`; JavaScript only adds the demo, the theme button and the copy
  buttons. Hide such controls without it with the class `js-only`.
- The site is served at <https://cloudipam.dev>, its canonical URL. The deploy
  sets the custom domain.
- [Publish the website](../docs/contributing/website.md) says how it is deployed.
  Never turn on `workers_dev` or `preview_urls`: the site has one address.

## 2. Files

```text
site/
  index.html    landing page, all sections
  styles.css    tokens first, then base, sections and breakpoints
  main.js       theme, menu, copy buttons, the map and its demo
  assets/       UI screenshots (light and dark), og.png, fonts
```

- `.well-known/security.txt` tells people where to report vulnerabilities. Renew
  its `Expires` date before it passes, at most one year ahead.
- The map is stored in `index.html` as `main.js` first draws it on a wide
  screen. After changing the drawing code or the example data, copy the new
  inner HTML of `#map` into `index.html`.
- The screenshots show the web UI in the Forest theme, one per mode, with the
  same example networks as the map. Retake all four when the UI changes.

## 3. Design and UI

- The visual system is in [DESIGN.md](DESIGN.md). Colours are tokens at the top
  of `styles.css`, set for light and dark. Both modes matter equally: check
  every change in both.
- Contrast WCAG 2.2 AA in both modes: 4.5:1 for text, 3:1 for large text and
  focus rings.
- Every control has a hover and a visible `:focus-visible` state and is at
  least 44×44px. Inputs use 16px text or more.
- Animation answers an action (a new block rises, hovering a level lifts its
  blocks) or plays once when a section comes into view. It shows what the tool
  does, never hides content and lasts about a second. Under
  `prefers-reduced-motion: reduce` only colours change.
- Whatever reacts to hover also reacts on touch: `main.js` marks the item in
  the middle of the screen as `.active`. No extra tab stops for effects.
- No sideways scroll at 360px. Code blocks scroll inside themselves. Text never
  runs over a drawing while scrolling.
- Forbidden: pop-ups, cookie banners, autoplay, countdowns, scroll hijacking.

## 4. Content

- English, clear and direct. No empty phrases ("revolutionary", "seamless").
- No metaphors from outside the product: show clouds, stages, networks.
- Compare with other tools only by what cloudipam does differently; never put
  another tool or spreadsheets down.
- Do not invent facts, testimonials, customer logos, metrics or prices. Take
  facts from [README.md](../README.md), `docs/` and the provider repositories.
  Mark example data as such.
- Error texts in "The rules live in the database" are real API answers. When
  the API wording changes, change them too.
- Name cloud providers and services in text, without their logos.
- Write the product name as one word, cloudipam. Technical names (image, chart,
  storage keys) stay as they are in the code.
- The provider is presented for OpenTofu; it is not in the Terraform Registry.
- Never show something as installable before it is published.
- cloudipam is a prototype: do not claim production use. Update the status in
  the install section with every release, also of the two providers.
- The license is AGPL-3.0 (providers: Apache 2.0). There is no Impressum and no
  Datenschutz page.

Sections, in this order: header with the map and the demo, the five levels
(`#how-it-works`), the rules (`#rules`), the providers, CLI and API (`#code`),
the web UI (`#features`), integrations (`#integrations`), roles and audit
(`#access`), install and status (`#quick-start`), footer.

## 5. Check before a pull request

Follow the `verify` skill in `.claude/skills/verify/`. Run
`markdownlint-cli2 --fix` on changed Markdown. Attach phone and desktop
screenshots; the design needs a human review (`human test`).
