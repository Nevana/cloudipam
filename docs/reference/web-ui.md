# Web UI

This page describes the web UI: the dashboard, the explorer, the layout and the
keyboard shortcuts.

The UI is vanilla HTML/CSS/JS in `web/static/`, embedded in the binary.

## Capacity trend

A block's or stage's page draws its allocated share per day, with the
[forecast](metrics-and-alerts.md) dashed to the day it is full and a note below.
It appears after two days of history; the forecast needs 14. Nodes you can only
see as an ancestor of a grant show none. Admin → Integrations →
Webhooks and email manages the [webhook](../how-to/set-up-webhooks.md) and
[email](../how-to/send-mail.md) targets; Global settings has
*Forecast alert*.

## Dashboard

`g s` opens the dashboard. With more than one org, a picker in the header
narrows every panel to one org (remembered per browser). It shows:

- headline tiles: total capacity, IPv4 and IPv6 utilization, active alerts;
- the blocks and stages closest to full, right below them, since that is what
  needs action first;
- an allocation map laid out by address, so each tile has its share of its
  parent's area. It starts with every block in view; a block's name zooms into
  its stages, a stage tile into its subnetworks, and the path above the map
  ("Everything / core-eu-1 / prod") zooms back out. "Open in Explorer" goes to
  what it shows. The Explorer tree is the full hierarchy, so the dashboard does
  not repeat it;
- the alerts, next to the map;
- recent changes and utilization by stage type.

The dashboard is yours to arrange, on a 12-column grid like Grafana's. Press
**Edit** (top right) to change it; **Done** locks it again, so nothing moves by
accident. In edit mode drag a panel by its title bar to move it and by its
bottom-right corner to resize it; a dashed outline shows where it will land,
panels in the way move down and every panel floats up into free space. From the
keyboard, focus the grip left of a title: the arrow keys move the panel,
Shift+arrow keys resize it. × removes a panel, and "+ Add panel" (top right)
opens a drawer with the panels that are not on the dashboard, each as a small
live preview with a short description; drag one onto the dashboard to place it,
or click it to add it at the bottom. Besides the default ones (the four headline
tiles, the allocation map, …) there are the blocks and stages forecast to fill
up first ("Running out soonest"), utilization by org and by hyperscaler,
the blocks with the most free space, the busiest stages, blocks and stages that
are still empty, the most active people and recent sign-ins and token changes.
"Reset layout" restores the default, after asking first. The layout is saved
with your account (`/v1/auth/dashboard`), so it follows you to other browsers; a
layout saved by an earlier version falls back to the default. On narrow screens
the panels stack in one column.

The default layout is the built-in one unless the deployment sets its own:
Admin → Global settings → *Default dashboard* → **Use my dashboard** makes your
current layout everyone's default (`dashboard_default_layout` in `PATCH
/v1/settings`, or `managedSettings` in the Helm chart, where it is then
read-only). People who saved their own layout keep it, even if it equals the old
default; everyone else, and anyone who presses "Reset layout", gets the new
default. Panels a viewer cannot show are left out. The panel names are: Total
capacity, IPv4 utilization, IPv6 utilization, Active alerts, Closest to full,
Allocation map, Alerts, Recent changes, Stage utilization by type, Links,
Running out soonest, Utilization by org, Most free space, Utilization by
hyperscaler, Busiest stages, Stages without subnetworks, Blocks without stages,
Most active people, Sign-ins and tokens.

Every figure comes from caller-scoped endpoints (`/v1/status`, `/v1/tree`,
`/v1/audit`), and IPv4 and IPv6 are never added together. Above a grant you
cannot count (for example the block over a stage-only grant), the map shows the
space you cannot see as "not visible" rather than free.

## Addresses

The dashboard is the home view: `/` and the logo open it, and so does signing
in.

Every view has its own path, so reloads, bookmarks, shared links and the
browser's back and forward buttons work: `/explorer/<kind>/<id>`, `/dashboard`,
`/activity?action=…&since=…` (the filters are in the query), `/admin/<section>`,
`/api`, `/api/op/<operationId>` and `/api/schema/<name>`. Clicking somewhere
adds a history entry; keyboard moves in the tree and filter changes update the
current one. Older `/#activity?…` and `/#api/…` links still work.

## Large estates

With more than 500 blocks (`localStorage` key `ipam.lazyBlocks` changes the
limit) the Explorer loads orgs and blocks first and the level below a node when
it opens (`GET /v1/tree?parent=`). The search in the top bar (`/`) asks the
server, so it finds every name, and opening a result loads only the way to it.
Filtering the tree by name, *Expand all* and following a link to a node that is
not loaded load the whole tree for the rest of the session.
The status bar says *loaded so far* while only part of the tree is in memory.

## Explorer filters

*Filters* above the tree narrows it by labels (`team=payments,env!=dev`),
region, stage type and address family. The server prunes the tree
(`GET /v1/tree?label=…&region=…`): a node stays when it matches, it leads to a
match, or it lies below one. A node's labels are read merged over its
parents', so a label on an org covers everything in it. The filter is part of
the address (`/explorer?region=eu-west-1`), so a link shares it.

## Layout

The Admin view is laid out like a system settings app. A sidebar on the left
lists its sections by category: *Catalogs* (hyperscalers, stage and subnet
types), *Identity & access* (users, groups, identity providers, global access)
and *System* (global settings). Pick one to open its page on the right. The
search field above narrows the list, and Enter opens the first match.

Activity (`g h`) lists changes by day, newest first. Its filters sit in a
sidebar like Admin's: search and person fields on top, then lists for the time
range, the action and the kind; the active choice is highlighted. Each row shows
who did it, in a circle tinted by what they did (green created or signed in,
blue changed, red deleted or failed), what changed and where, the fields an edit
touched and the time; click a row or press Enter on it for the details.

In the Explorer and the API reference, drag the line between the two panes to
resize them (or focus it and use the arrow keys; double-click resets). The width
is remembered per browser.

The top bar has three parts: the views on the left, the search in the middle,
and on the right the Zen switch (in the Explorer and on the dashboard), the
alerts bell and your avatar. Settings, help and the system status are in the
avatar's menu (or `,` and `?`). The bell's badge counts active capacity and
overlap alerts that no silence hides (orange for warnings, red when one is
critical; no badge when there are none). Its list loads 50 alerts at a time,
names the blocks that share an overlapping range, offers **Silence** per alert
and shows the silenced ones collapsed below; Admin → *Alert silences* (also open
to anyone who may silence an alert) manages them, and a block or stage page
shows its silences with an on/off switch. The server's health (database
reachable, migrations applied) is at the bottom left of the status bar, not an
alert indicator; click it for the system status, including the last capacity
evaluation. On a phone, a red dot on the avatar says the server is not ready;
there the Zen switch is in the avatar's menu, and the Explorer's *Expand all*,
*Collapse all* and *Import* are behind **⋯**. Cards, buttons and panel headings
(the ⓘ marks) explain themselves on hover or keyboard focus.

Forms and editors open as a panel from the right, so the tree and the resource
you change stay in view: creating and editing nodes, access, users and groups,
API tokens and the details of an activity entry. The Access section lists each
user or group once with all its roles there, direct and inherited; the pencil
edits that principal's roles. Deleting, search, help and status stay centred
dialogs.

A click outside a dialog or panel closes it, like Esc, × and Cancel. If a form
or editor has changes (compared with the values it opened with), it first asks
whether to save them: Save, Discard or Keep editing. Search, help and status
close without asking.

Deletes wait five seconds before they reach the server, with **Undo** and a
countdown in the message, and the node shows struck through in the tree
meanwhile; leaving the page then asks first, and a delete that has not run yet
is dropped. A node with nothing below it is deleted without a dialog; one with
children first asks for its name. Error messages stay for 12 seconds and can be
dismissed; after the server's detail they say in plain words what to do next, by
error code. `?` opens help: how orgs, blocks, stages, subnetworks and ranges fit
together, and the keyboard shortcuts.

Every theme, light and dark, keeps text at WCAG AA contrast (4.5:1) against the
backgrounds it sits on, chips included.

## Zen mode

The switch in the top bar turns **Zen mode** on and
off (also Settings → Appearance → *View*), an iOS-style switch that names the
current mode: *Standard* or *Zen*. Standard, the default, shows everything. Zen
keeps a node page to the essentials: path, name, kind, CIDR (click to copy),
the key figures (Available, utilization, Largest free; Usable and Type for a
subnetwork), the allocation bar, the children (name, CIDR, use) and the main
actions (Add, Edit). It hides the ID line, the other figures, the properties
and labels, the trend, silences, Access and History, and the explanatory hints;
the hidden sections are not loaded either. On the dashboard Zen keeps the
panels and hides the layout tools (Edit, Add panel, Reset layout) and the panel
info; switching to Zen leaves edit mode. Activity, Admin and the API reference
look the same in both modes, so the switch is hidden there. The choice is
saved per browser with the other appearance settings, and *Reset to defaults*
turns it off. On wide screens switching on a node page animates: what stays
slides into place, the rest fades (not with reduced motion).

## Allocating

A new stage or subnetwork starts in **auto** mode: give a prefix length and the
server takes the lowest free range of that size. Typing `/22` in the CIDR field
does the same. Clicking free space in a block's or stage's allocation bar opens
a short form right under the bar instead: the start of the free range, a size
(from the whole range down to 256 times smaller), a name and a type, then
Create. "More fields…" opens the full form with the range filled in.

## Small screens

Below 860px the Explorer shows the tree and the details one at a time, with a
Back button; on touch screens the key hints are hidden. A click on a node in the
tree selects it and opens or closes it. On a phone a node with children stays in
the tree, so you can browse down; its **Details** button (or a leaf) opens the
page.

## Motion

Usage bars and allocation tiles fill from empty to their value when they first
appear: when the page loads, when you open the dashboard and when you open a
node. The dashboard's periodic refresh does not replay it, and reduced motion
turns it off.

## Keyboard shortcuts

`j`/`k` move · `h`/`l` fold or jump to parent/child · `+`/`-` expand/collapse
all · `n` new child · `N` new org · `I` import · `e` edit · `x` delete · `c`
copy CIDR · `/` or `⌘K` lookup · `f` filter · `g t` / `g s` / `g h` / `g a` / `g
o` tree / dashboard / activity / admin / API · `t` theme · `,` settings (theme,
mode, density, view, password, two-factor, API tokens) · `r` refresh · `?` help

## Next steps

- [Get started](../tutorials/getting-started.md)
- [API reference](api.md)
