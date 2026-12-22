# DESIGN.md: cloud-ipam project site

The visual system of `site/` and why it is that way. Rules for building the
page are in [AGENTS.md](AGENTS.md). The tokens in `styles.css` are the truth for
what ships; keep this file in sync.

## Idea

The address space is a map. Four platforms (AWS, Azure, Google Cloud, on-prem)
stand around cloud-ipam. Each is one org with one block; it carries the stages
prod and dev, and on them the subnetworks as raised blocks. Dashed cells are
free. Visitors pick an environment and a size, and the lowest free range
appears as a new block.

The map follows the data model exactly. A cell is one `/24`; cells lie in
Z-order, so every aligned range is one rectangle, and the demo picks ranges
like the server does.

## Colour

The colours come from the web UI's default theme, Forest, so the site and the
tool look alike. Light and dark follow the system; the button in the header
overrides that and is kept in `localStorage` (`cloud-ipam-theme`).

| Token | Light | Dark | Job |
| --- | --- | --- | --- |
| `--bg` | `#faf9f6` | `#141311` | page |
| `--surface` | `#f2efe9` | `#1c1a17` | header, every second section |
| `--text` | `#18181b` | `#f5f2eb` | text |
| `--muted` | `#52525b` | `#a8a29e` | secondary text |
| `--accent` | `#1b4332` | `#40916c` | buttons, selected choice |
| `--band` | `#1b4332` | `#0e2a20` | integrations section |
| `--prod`, `--dev` | `#2d6a4f`, `#3a8263` | `#2d6a4f`, `#40916c` | subnetwork blocks |
| `--new` | `#8fdcb1` | `#a5ecc4` | the range just allocated |
| `--error` | `#b42318` | `#f87171` | refused requests |

Block and platform colours have a `-left` and a `-right` shade for the side
faces; the light comes from the upper left.

## Type

- Barlow Semi Condensed 700 for headings, Barlow 400 to 600 for text, Overpass
  Mono for CIDRs, code and error codes. All under the SIL OFL.
- Body 17px, nothing below 13px, lines up to 62 characters.

## Layout

- Full-width sections with content up to 1240px. Header: text left, map right;
  below 1000px the map moves under the controls.
- Integrations hang as ports on one line that runs through cloud-ipam. On
  phones the line runs down the left edge.
- On phones the drawing shows only environment and stage names; tap a block for
  its name and CIDR.

## Effects

| Where | On hover, or `.active` |
| --- | --- |
| Five levels | the blocks rise, and the level before lights up the part this one zooms into |
| Rules | the red request tries to move into the stage and is turned away |
| Integrations | the line to cloudipam lights up |
| Roles | the bar grows, the roles it does not include fade |
| Screenshots | the picture moves up a little |

## Decisions

- 2026-12-22: New site. Replaces the page with the allocation strip and the
  3D board proposed in #150. The owner asked for a fresh design, dropped a
  first draft that drew the address space as farmland, and chose real
  environments, the colours of a UI theme, and equal care for light and dark.
- 2026-12-22: Small effects in every section, not only in the first one. The
  owner wants the page more interactive without overdoing it.
