// cloudipam UI: vanilla ES module, no build step, no dependencies.
// State lives in `S`; views re-render from it. All data comes from the REST API.

// ─── DOM helpers ────────────────────────────────────────────────────────────

const $ = (sel, root = document) => root.querySelector(sel);
const PROPS = new Set(['value', 'checked', 'disabled', 'selected', 'hidden', 'tabIndex', 'type']);

function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'dataset') Object.assign(el.dataset, v);
    else if (k === 'style') Object.assign(el.style, v);
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (PROPS.has(k)) el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    el.append(kid instanceof Node ? kid : String(kid));
  }
  return el;
}

// Line icons drawn with SVG, which h() cannot create (it has no namespace).
const ICONS = {
  pencil: 'M10.5 3.5l2 2L6 12H4v-2z M9 5l2 2',
  trash: 'M3 4.5h10 M6.5 4.5V3h3v1.5 M4.5 4.5l.6 8.5h5.8l.6-8.5',
  cloud: 'M4.5 12h7a2.5 2.5 0 0 0 .3-5A3.5 3.5 0 0 0 5 6.5 2.75 2.75 0 0 0 4.5 12z',
  layers: 'M8 2.5l5.5 3-5.5 3-5.5-3z M2.5 8.5l5.5 3 5.5-3 M2.5 11l5.5 3 5.5-3',
  network: 'M6.5 2.5h3v3h-3z M2.5 10.5h3v3h-3z M10.5 10.5h3v3h-3z M8 5.5V8 M4 10.5V8h8v2.5',
  sliders: 'M3 4.5h10 M3 8h10 M3 11.5h10 M6 3v3 M10 6.5v3 M5 10v3',
  bell: 'M4.5 11V7.5a3.5 3.5 0 0 1 7 0V11l1 1.5h-9z M6.75 13.5a1.25 1.25 0 0 0 2.5 0',
  user: 'M8 8a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z M3 13.5c.6-2.4 2.6-3.5 5-3.5s4.4 1.1 5 3.5',
  users: 'M6 7.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4z M1.8 13c.5-2 2.1-3 4.2-3s3.7 1 4.2 3 M10.5 3.6a2 2 0 0 1 0 3.8 M12 10.2c1.2.4 2 1.3 2.3 2.8',
  key: 'M6 10a3 3 0 1 1 2.6-1.5l4.9 4.9 M11.5 11.4l1.2-1.2',
  plug: 'M6 2.5v3 M10 2.5v3 M4.5 5.5h7v2.5a3.5 3.5 0 0 1-7 0z M8 11.5v2',
  shield: 'M8 2l5 2v4c0 3-2.2 5.2-5 6-2.8-.8-5-3-5-6V4z M6 8l1.5 1.5L10.5 6.5',
};
function icon(name) {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', 'ico');
  const path = document.createElementNS(NS, 'path');
  path.setAttribute('d', ICONS[name]);
  svg.append(path);
  return svg;
}

// labelFor returns a <label> tied to el, giving el an id when it has none, so
// screen readers name the field and a click on the label focuses it.
let fieldSeq = 0;
function labelFor(el, ...text) {
  if (el && !el.id) el.id = `f${++fieldSeq}`;
  return h('label', { for: el?.id }, ...text);
}

// growIn lets the usage bars and allocation tiles under el fill from empty
// to their value, for figures that just appeared (not for periodic refreshes).
function growIn(el) {
  el.classList.remove('grow');
  void el.offsetWidth; // restart the animation when it is already running
  el.classList.add('grow');
  clearTimeout(el.growTimer);
  el.growTimer = setTimeout(() => el.classList.remove('grow'), 1200);
  if (!matchMedia('(prefers-reduced-motion: reduce)').matches) el.querySelectorAll('.kpi .v > span, .fam .fv, .alert-counts > span').forEach(countUp);
}

// countUp lets a headline figure ("42%", "16,777,216") count up from zero.
// Figures that are not plain numbers ("≈2⁹⁶", "—") stay as they are.
function countUp(el) {
  const t = el.firstChild;
  const m = t?.nodeType === Node.TEXT_NODE && /^(\d[\d,]*(?:\.(\d+))?)(%?)$/.exec(t.data);
  if (!m) return;
  const end = t.data, to = Number(m[1].replace(/,/g, '')), dec = (m[2] || '').length;
  const fmt = (v) => (m[1].includes(',') ? Math.round(v).toLocaleString('en-US') : v.toFixed(dec)) + m[3];
  const t0 = performance.now();
  const step = (now) => {
    const k = Math.min(1, (now - t0) / 900);
    t.data = k < 1 ? fmt(to * (1 - (1 - k) ** 3)) : end; // ease-out, then the exact original text
    if (k < 1 && t.isConnected) requestAnimationFrame(step);
  };
  t.data = fmt(0);
  requestAnimationFrame(step);
}

const debounce = (fn, ms) => {
  let t;
  return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
};

// toast shows a short message. Errors stay longer and can be dismissed;
// action adds a button such as Undo. ms 0 keeps the toast until removed.
function toast(msg, isErr = false, { action, countdown, pending = false, ms = isErr ? 12000 : 2600 } = {}) {
  const el = h('div', { class: 'toast' + (isErr ? ' err' : '') + (pending ? ' pending' : ''), role: isErr ? 'alert' : 'status' }, h('span', null, msg),
    action ? h('button', { class: 'btn small', onclick: () => { el.remove(); action.run(); } }, action.label) : null,
    isErr ? h('button', { class: 'icon x', title: 'Dismiss', 'aria-label': 'Dismiss', onclick: () => el.remove() }, '×') : null);
  if (countdown) el.append(h('i', { class: 'countdown', style: { animationDuration: `${countdown}ms` } }));
  $('#toasts').append(el);
  if (ms) setTimeout(() => el.remove(), ms);
  return el;
}

// undoable runs a delete after a few seconds and offers Undo until then: the
// server cannot bring a deleted resource back. key stops a second delete of
// the same thing while one waits. Leaving the page asks first; a delete that
// is still waiting then never runs.
const UNDO_MS = 5000;
const pendingDeletes = new Set();
function undoable(key, what, run) {
  if (pendingDeletes.has(key)) return;
  pendingDeletes.add(key);
  renderTree(); // shows a node that is about to go as pending
  markPending();
  const timer = setTimeout(async () => {
    pendingDeletes.delete(key);
    t.remove();
    try { await run(); toast(`Deleted ${what}`); } catch (e) { renderTree(); markPending(); toast(`Could not delete ${what}: ${e.message}`, true); }
  }, UNDO_MS);
  const t = toast(`Deleting ${what}…`, false, { ms: 0, pending: true, countdown: UNDO_MS, action: { label: 'Undo', run: () => {
    clearTimeout(timer);
    pendingDeletes.delete(key);
    renderTree();
    markPending();
    toast(`Kept ${what}`);
  } } });
}
addEventListener('beforeunload', (e) => { if (pendingDeletes.size) e.preventDefault(); });
const markPending = () => $('#detail').classList.toggle('pending-delete', pendingDeletes.has(S.selected));

async function copy(text) {
  try { await navigator.clipboard.writeText(text); toast(`copied ${text}`); }
  catch { toast(text); }
}

const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch { /* private mode */ } },
};

// ─── API client ─────────────────────────────────────────────────────────────

// HINTS says in plain words what to do about an error code. The server's
// detail stays in front, since it names the exact node or field.
const HINTS = {
  MALFORMED_REQUEST: 'The request could not be read. Reload the page and try again.',
  VALIDATION_FAILED: 'Check the fields marked below.',
  CIDR_INVALID: 'Enter a network such as 10.0.0.0/24 or fd00::/48.',
  CIDR_NOT_CANONICAL: 'Use the network address of the range, as suggested.',
  CIDR_NOT_CONTAINED: 'The range must lie inside its parent; use Suggest to pick a free one.',
  CIDR_OVERLAP: 'The range overlaps one that already exists; use Suggest to pick a free one.',
  CIDR_WOULD_ORPHAN_CHILDREN: 'Some children would fall outside the new range; keep it large enough for them.',
  CAPACITY_EXHAUSTED: 'No free range of that size is left; try a smaller one or another parent.',
  REFERENCE_INVALID: 'Something it refers to is missing or disabled; reload and pick again.',
  DUPLICATE: 'Choose another name.',
  HAS_CHILDREN: 'Delete what is inside it first, or delete the whole subtree.',
  IN_USE: 'It is still in use; change what uses it first.',
  NOT_FOUND: 'It may have been deleted meanwhile; reload to see the current state.',
  REVISION_MISMATCH: 'Someone changed it since you opened it; reload to see their change, then try again.',
  PERMISSION_DENIED: 'Your roles do not allow this; ask an owner of the resource for access.',
  LAST_SUPER_ADMIN: 'Make someone else a super admin first.',
  TOO_MANY_REQUESTS: 'Wait a moment, then try again.',
  DEMO_RESTRICTED: 'Install cloudipam to try it yourself.',
  MFA_REQUIRED: 'Set up an authenticator first: avatar menu → Settings → Security.',
  UNAVAILABLE: 'The server cannot be reached right now; check the connection and try again.',
  INTERNAL: 'Something failed on the server; try again, and check the server log if it keeps failing.',
};

class ApiError extends Error {
  constructor(problem, status) {
    const detail = problem.detail || problem.title || `HTTP ${status}`;
    const hint = HINTS[problem.code];
    super(hint ? `${detail[0].toUpperCase()}${detail.slice(1).replace(/\.$/, '')}. ${hint}` : detail);
    this.problem = problem;
    this.status = status;
  }
}

// api calls the REST API with a JSON body, or with raw (a media type) a text body as is.
async function api(method, path, body, { rev, raw, onHeaders } = {}) {
  const headers = { Accept: 'application/json' };
  if (body !== undefined) headers['Content-Type'] = raw || (method === 'PATCH' ? 'application/merge-patch+json' : 'application/json');
  if (rev) headers['If-Match'] = `"${rev}"`;
  let res;
  try {
    res = await fetch(path, { method, headers, body: body === undefined || raw ? body : JSON.stringify(body) });
  } catch (e) {
    throw new ApiError({ code: 'UNAVAILABLE', detail: `network error: ${e.message}` }, 0);
  }
  if (res.status === 204) return null;
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { detail: text }; }
  if (res.status === 401 && !path.startsWith('/v1/auth/') && S.me) {
    S.me = null;
    showLogin('Your session ended. Please sign in again.');
  }
  if (!res.ok) throw new ApiError(data || {}, res.status);
  onHeaders?.(res.headers);
  return data;
}

// ─── CIDR math (BigInt, IPv4 + IPv6) ────────────────────────────────────────

function parseCidr(s) {
  const [ip, l] = s.split('/');
  const len = Number(l);
  if (ip.includes(':')) {
    const [head, tail] = ip.split('::');
    const hp = head ? head.split(':') : [];
    const tp = tail === undefined ? [] : (tail ? tail.split(':') : []);
    const groups = tail === undefined ? hp : [...hp, ...Array(8 - hp.length - tp.length).fill('0'), ...tp];
    return { n: groups.reduce((a, g) => (a << 16n) + BigInt('0x' + (g || '0')), 0n), len, bits: 128 };
  }
  return { n: ip.split('.').reduce((a, o) => (a << 8n) + BigInt(o), 0n), len, bits: 32 };
}
const sizeOf = (c) => 1n << BigInt(c.bits - c.len);

function fmtCount(s) {
  const n = BigInt(s);
  if (n >= 1n << 48n) {
    const bits = n.toString(2).length - 1;
    const sup = String(bits).replace(/\d/g, (d) => '⁰¹²³⁴⁵⁶⁷⁸⁹'[d]);
    return (n === 1n << BigInt(bits) ? '' : '≈') + `2${sup}`;
  }
  return n.toLocaleString('en-US');
}
const pct = (u) => (u * 100 >= 99.95 && u < 1 ? '99.9' : (u * 100).toFixed(u > 0 && u < 0.1 ? 1 : 0)) + '%';

function ago(ts) {
  const s = Math.round((Date.now() - new Date(ts)) / 1000);
  if (s < 60) return `${s}s ago`;
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

// ─── Model ──────────────────────────────────────────────────────────────────

const KINDS = {
  org: { badge: 'Org', label: 'org', child: 'block', url: (id) => `/v1/orgs/${id}`, children: (id) => `/v1/orgs/${id}/blocks` },
  block: { badge: 'Block', label: 'block', child: 'stage', url: (id) => `/v1/blocks/${id}`, children: (id) => `/v1/blocks/${id}/stages`, next: (id) => `/v1/blocks/${id}/next-available` },
  stage: { badge: 'Stage', label: 'stage', child: 'subnetwork', url: (id) => `/v1/stages/${id}`, children: (id) => `/v1/stages/${id}/subnetworks`, next: (id) => `/v1/stages/${id}/next-available` },
  subnetwork: { badge: 'Subnet', label: 'subnetwork', child: 'secondary_range', url: (id) => `/v1/subnetworks/${id}`, children: (id) => `/v1/subnetworks/${id}/secondary-ranges` },
  secondary_range: { badge: 'Range', label: 'secondary range', child: null, url: (id) => `/v1/secondary-ranges/${id}` },
};

// Hover texts. Kinds explain the hierarchy; stat cards explain their figure.
const KIND_TIPS = {
  org: 'Org: the top level, a DNS name bound to one hyperscaler. The blocks of one org never overlap.',
  block: 'IP block: a CIDR owned by an org. Stages are carved out of it.',
  stage: 'Stage: the part of a block for one environment, such as prod or dev; a block may have several of one type. Subnetworks are allocated inside it.',
  subnetwork: 'Subnetwork: a typed network inside a stage (inbound, outbound, internal, …).',
  secondary_range: 'Secondary range: a pods or services range of a subnetwork. It may lie outside the subnetwork.',
};
const STAT_TIPS = {
  Total: 'Addresses in this range.',
  Allocated: 'Addresses already given to the next level down.',
  Available: 'Addresses not given to any child yet.',
  Utilization: 'Allocated ÷ total. Amber from the warning threshold, red from the critical one (Admin → Global settings).',
  'In stages': 'Addresses carved into stages.',
  'In subnetworks': 'Addresses given to subnetworks.',
  Used: 'In subnetworks ÷ total. Amber from the warning threshold, red from the critical one (Admin → Global settings).',
  Carved: 'In stages ÷ total: how little room is left for another stage. It turns amber, and the block alerts as a warning, from the warning threshold; never red, since nothing may be used yet.',
  'Used by subnetworks': 'Share of the block that the stages\' subnetworks use. A block can be fully carved and still nearly empty.',
  'Largest free': 'The largest aligned prefix that is still free: the biggest child you can create here.',
  Hyperscaler: 'The cloud this org is bound to. It decides the subnet rules, such as reserved addresses.',
  Blocks: 'IP blocks in this org.',
  Usable: 'Addresses you can assign, after the ones the hyperscaler reserves.',
  Reserved: 'Addresses the hyperscaler reserves in every subnetwork (network, gateway, broadcast, …).',
  Type: 'What the subnetwork is for, from the subnet type catalog.',
  'Secondary ranges': 'Pods and services ranges attached to this subnetwork.',
  Kind: 'pods or services.',
  Endpoints: 'Operations in the API description.',
  Schemas: 'Named request and response types in the API description.',
  'Base URL': 'Prefix every path with this.',
};

const S = {
  roots: [],
  byId: new Map(),
  parentOf: new Map(),
  expanded: new Set((() => { try { return JSON.parse(store.get('ipam.open') || '[]'); } catch { return []; } })()), // collapsed by default, remembered per browser
  selected: null,
  visible: [],
  filter: '',
  view: 'tree',
  tab: 'hyperscalers',
  warn: 0.8,
  crit: 0.95,
  cat: { hyperscalers: [], stageTypes: [], subnetTypes: [] },
  current: null,
  me: null,
  roles: [],
  perms: new Set(),
  rootPerms: new Set(),
};

// sevOf colours a utilization. A block's figure is carved space, which the
// server never alerts on as critical (it needs planning, not paging), so a
// block shows at most amber.
const sevOf = (u, kind) => (u == null ? '' : u >= S.crit && kind !== 'block' ? 'crit' : u >= S.warn ? 'warn' : '');

async function loadCatalogs() {
  const [hs, st, sn, settings] = await Promise.all([
    api('GET', '/v1/hyperscalers?include_disabled=true'),
    api('GET', '/v1/stage-types'),
    api('GET', '/v1/subnet-types'),
    api('GET', '/v1/settings'),
  ]);
  S.cat = { hyperscalers: hs.items, stageTypes: st.items, subnetTypes: sn.items };
  S.settings = settings;
  S.warn = settings.utilization_warning_threshold;
  S.crit = settings.utilization_critical_threshold;
}

// The Explorer filter, built like Activity's: the box above the tree searches
// names and CIDRs in the browser; the Filters panel (labels, region, stage type,
// address family) goes to the server, which keeps the matching nodes with their ancestors.
const treeFilter = { label: '', region: '', stage_type: '', family: '' };
const treeFilterOn = () => Object.values(treeFilter).some(Boolean);
const treeFilterQuery = () => new URLSearchParams(Object.entries(treeFilter).filter(([, v]) => v));
const FILTER_LABELS = { label: 'labels', region: 'region', stage_type: 'stage type', family: 'family' };

function readTreeFilter(q) {
  for (const k of Object.keys(treeFilter)) treeFilter[k] = q.get(k) || '';
  if (treeFilterOn()) $('#tree-filter-panel').hidden = false;
}

function renderTreeFilters() {
  const panel = $('#tree-filter-panel');
  const chip = (k, v) => h('span', { class: 'chip' }, `${FILTER_LABELS[k]}: ${v}`,
    h('button', { title: 'Clear', 'aria-label': `Clear ${FILTER_LABELS[k]}`, onclick: () => applyTreeFilter({ [k]: '' }) }, '×'));
  const on = Object.values(treeFilter).filter(Boolean).length;
  $('#tree-filter-toggle').setAttribute('aria-expanded', String(!panel.hidden));
  $('#tree-filter-toggle .count').textContent = on;
  $('#tree-filter-toggle .count').hidden = !on;
  $('#tree-filters').replaceChildren(
    ...Object.entries(treeFilter).filter(([, v]) => v).map(([k, v]) => chip(k, v)));
  for (const k of ['label', 'region']) if (document.activeElement !== $(`#tf-${k}`)) $(`#tf-${k}`).value = treeFilter[k];
  const group = (key, label, options) => h('div', { class: 'admin-group', role: 'group', 'aria-label': label },
    h('div', { class: 'admin-group-label' }, label),
    options.map(([v, l]) => h('button', { type: 'button', dataset: { key, value: v }, class: treeFilter[key] === v ? 'active' : '', 'aria-pressed': String(treeFilter[key] === v) }, h('span', null, l))));
  $('#tree-filter-nav').replaceChildren(
    group('stage_type', 'Stage type', [['', 'Any'], ...S.cat.stageTypes.map((x) => [x.slug, x.display_name])]),
    group('family', 'Address family', [['', 'Any'], ['ipv4', 'IPv4'], ['ipv6', 'IPv6']]));
}

// applyTreeFilter sets the given filters and reloads; a refused value (the server says why) is put back.
async function applyTreeFilter(change) {
  const before = { ...treeFilter };
  Object.assign(treeFilter, change);
  try { await loadTree(); } catch (e) { Object.assign(treeFilter, before); renderTreeFilters(); toast(e.message, true); return; }
  syncUrl('replace');
}

// A big estate loads orgs and blocks first and the levels below when a node
// opens (GET /v1/tree?parent=). Filtering the tree by name, expanding everything
// or following a link to a node that is not loaded falls back to the whole tree for the rest of the session.
const lazyBlocks = () => Number(store.get('ipam.lazyBlocks') ?? 500);
const countBlocks = (nodes) => nodes.reduce((n, o) => n + o.child_count, 0);

const indexTree = (nodes) => {
  S.byId.clear();
  S.parentOf.clear();
  const walk = (n, parent) => {
    S.byId.set(n.id, n);
    if (parent) S.parentOf.set(n.id, parent.id);
    n.children.forEach((c) => walk(c, n));
  };
  nodes.forEach((n) => walk(n, null));
};

// loadChildren fetches the next level of a node whose children are not loaded.
async function loadChildren(n) {
  const { nodes } = await api('GET', `/v1/tree?parent=${n.kind}:${n.id}`);
  n.children = nodes;
  nodes.forEach((c) => { S.byId.set(c.id, c); S.parentOf.set(c.id, n.id); });
}

// reopenLoaded loads the children of every node that is open, level by level.
async function reopenLoaded() {
  for (;;) {
    const need = [...S.byId.values()].filter((n) => S.expanded.has(n.id) && n.child_count && !n.children.length);
    if (!need.length) return;
    await Promise.all(need.map(loadChildren));
  }
}

// loadPathTo loads what the tree lacks to show the last node of a path (org first).
async function loadPathTo(path) {
  const id = path[path.length - 1].id;
  if (S.byId.has(id)) return;
  if (treeFilterOn()) await applyTreeFilter({ label: '', region: '', stage_type: '', family: '' });
  if (!S.byId.has(path[0].id)) await loadTree(); // created since the last load
  for (let i = 0; i + 1 < path.length && !S.byId.has(id); i++) {
    const n = S.byId.get(path[i].id);
    if (n && !S.byId.has(path[i + 1].id)) await loadChildren(n);
  }
}

// loadFullTree switches to loading the whole tree, for what needs every node.
async function loadFullTree() {
  if (!S.lazy) return;
  S.lazy = false;
  await loadTree();
}

async function loadTree() {
  const q = treeFilterQuery();
  let nodes;
  if (q.size) {
    ({ nodes } = await api('GET', `/v1/tree?${q}`));
  } else if (S.lazy ?? true) {
    ({ nodes } = await api('GET', '/v1/tree?depth=2'));
    S.lazy = countBlocks(nodes) > lazyBlocks();
    if (!S.lazy) ({ nodes } = await api('GET', '/v1/tree'));
  } else {
    ({ nodes } = await api('GET', '/v1/tree'));
  }
  S.roots = nodes;
  indexTree(nodes);
  if (S.lazy) {
    await reopenLoaded();
    if (S.selected && !S.byId.has(S.selected)) { S.lazy = false; return loadTree(); }
  }
  if (S.selected && !S.byId.has(S.selected)) S.selected = S.parentOf.get(S.selected) || null;
  if (!S.selected && nodes.length) S.selected = nodes[0].id;
  renderTreeFilters();
  renderTree();
  renderStatus();
  if (S.view === 'tree') syncUrl('replace');
}

async function refresh() {
  try {
    await loadCatalogs();
    await loadTree();
    if (S.view === 'tree') await renderDetail();
    else if (S.view === 'admin') renderAdmin();
    pollAlerts();
  } catch (e) {
    toast(e.message, true);
  }
}

// ─── Tree view ──────────────────────────────────────────────────────────────

// cidrText dims the prefix length so the address reads first; the text stays the same.
const cidrText = (c) => (c && c.includes('/') ? [c.slice(0, c.indexOf('/')), h('span', { class: 'pfx' }, c.slice(c.indexOf('/')))] : c);

function highlight(text, q) {
  if (!q) return text;
  const i = text.toLowerCase().indexOf(q);
  if (i < 0) return text;
  return [text.slice(0, i), h('mark', null, text.slice(i, i + q.length)), text.slice(i + q.length)];
}

function renderTree() {
  const root = $('#tree');
  if (S.byId.size) store.set('ipam.open', JSON.stringify([...S.expanded].filter((id) => S.byId.has(id))));
  const q = S.filter.trim().toLowerCase();
  let keep = null;
  if (q) {
    keep = new Set();
    for (const n of S.byId.values()) {
      const hit = n.name.toLowerCase().includes(q) || (n.cidr || '').includes(q) || (n.tag || '').toLowerCase().includes(q);
      if (hit) for (let id = n.id; id; id = S.parentOf.get(id)) keep.add(id);
    }
  }
  // Rows are rebuilt on every render, so motion comes from comparing with the last
  // render: rows that just appeared slide in, a caret that just flipped turns.
  const shown = new Set(S.visible), wasOpen = S.shownOpen || new Set();
  S.visible = [];
  S.shownOpen = new Set();
  let entering = 0;
  const frag = document.createDocumentFragment();
  const walk = (nodes, depth) => {
    const list = keep ? nodes.filter((n) => keep.has(n.id)) : nodes;
    for (const n of list) {
      const open = keep || treeFilterOn() ? true : S.expanded.has(n.id);
      S.visible.push(n.id);
      if (open) S.shownOpen.add(n.id);
      const row = treeRow(n, depth, open, q);
      if (shown.size && !shown.has(n.id)) { row.classList.add('enter'); row.style.setProperty('--n', entering++); }
      const caret = row.querySelector('.caret'), now = performance.now();
      if (shown.has(n.id) && n.child_count && open !== wasOpen.has(n.id)) {
        caret.classList.add('turn');
        S.turning = { id: n.id, open, at: now };
      } else if (S.turning?.id === n.id && S.turning.open === open && now - S.turning.at < 180) {
        // Redrawn mid-turn (children just loaded): carry on where the last caret was.
        caret.classList.add('turn');
        caret.style.setProperty('--turn-at', `${Math.round(S.turning.at - now)}ms`);
      }
      frag.append(row);
      if (open && n.children.length) walk(n.children, depth + 1);
    }
  };
  walk(S.roots, 0);
  if (!S.roots.length) {
    frag.append(h('div', { class: 'empty' },
      h('h3', null, 'No organizations yet'),
      h('p', null, 'Start by creating an organization, then add IP blocks, stages and subnetworks to it.'),
      h('button', { class: 'btn primary', onclick: () => openCreate('org', null) }, 'New org', h('kbd', null, 'N'))));
  } else if (q && !S.visible.length) {
    frag.append(h('div', { class: 'empty' }, `Nothing matches “${S.filter}”.`));
  }
  root.replaceChildren(frag);
  if (!S.treeGrown && S.roots.length) { S.treeGrown = true; growIn(root); }
  // The tree keeps focus itself; this tells assistive technology which row is current.
  const sel = root.querySelector('.row.selected');
  if (sel) root.setAttribute('aria-activedescendant', sel.id); else root.removeAttribute('aria-activedescendant');
  sel?.scrollIntoView({ block: 'nearest' });
}

function treeRow(n, depth, open, q) {
  const util = n.capacity && n.kind !== 'org' ? n.capacity.utilization : null;
  const sev = sevOf(util, n.kind);
  const hasKids = n.child_count > 0;
  // A stage shows its type only when its name is not simply the type (prod-b, prod).
  const showTag = n.tag && (n.kind === 'subnetwork' || n.kind === 'secondary_range' || (n.kind === 'stage' && n.tag !== n.name));
  return h('div', {
    class: 'row' + (n.id === S.selected ? ' selected' : '') + (pendingDeletes.has(n.id) ? ' pending-delete' : ''),
    role: 'treeitem',
    id: `tn-${n.id}`,
    'aria-level': depth + 1,
    'aria-selected': String(n.id === S.selected),
    'aria-expanded': hasKids ? String(open) : null,
    dataset: { id: n.id },
  },
  h('span', { class: 'indent', style: { width: `calc(${depth} * var(--indent-step, 18px))` } }),
  h('span', { class: 'caret' + (hasKids ? (open ? ' open' : ' shut') : ''), dataset: { toggle: '1' } }),
  h('span', { class: `kind k-${n.kind}` }, KINDS[n.kind].badge),
  h('span', { class: 'name' }, highlight(n.name, q), showTag ? h('span', { class: 'tag' }, ' ', n.tag) : null),
  h('span', { class: 'cidr' }, n.cidr ? (q ? highlight(n.cidr, q) : cidrText(n.cidr)) : h('span', { class: 'tag' }, n.tag || '')),
  h('span', {
    class: `bar ${util == null ? 'none' : sev}`,
    'data-tip': util == null ? null : n.kind === 'block' ? `${pct(util)} of ${n.cidr} is carved into stages`
      : `${pct(util)} of ${n.cidr} is given to ${KINDS[KINDS[n.kind].child]?.label || 'children'}s`,
  }, util == null ? null : h('i', { style: { width: `${Math.min(100, util * 100).toFixed(1)}%` } })),
  h('span', { class: 'pct ' + sev }, util == null ? '' : pct(util)),
  hasKids ? h('button', { class: 'row-open', type: 'button', 'aria-label': `Open ${n.name}` }, '›') : null);
}

function pathTo(id) {
  const out = [];
  for (let cur = id; cur; cur = S.parentOf.get(cur)) out.unshift(S.byId.get(cur));
  return out.filter(Boolean);
}

function renderStatus() {
  const counts = { org: 0, block: 0, stage: 0, subnetwork: 0, secondary_range: 0 };
  for (const n of S.byId.values()) counts[n.kind]++;
  const n = (count, one, many) => `${count} ${count === 1 ? one : many}`;
  $('#sb-left').textContent = [
    n(counts.org, 'org', 'orgs'), n(counts.block, 'block', 'blocks'), n(counts.stage, 'stage', 'stages'),
    n(counts.subnetwork, 'subnetwork', 'subnetworks'), n(counts.secondary_range, 'secondary range', 'secondary ranges'),
    S.lazy ? 'loaded so far' : null,
    `updated ${new Date().toLocaleTimeString()}`].filter(Boolean).join(' · ');
}

function select(id, { focusTree = false, url = 'push' } = {}) {
  if (!S.byId.has(id)) {
    if (S.lazy) loadFullTree().then(() => select(id, { focusTree, url })).catch((e) => toast(e.message, true));
    return;
  }
  for (let p = S.parentOf.get(id); p; p = S.parentOf.get(p)) S.expanded.add(p);
  S.selected = id;
  const ready = S.view !== 'tree' ? setView('tree', { url: null }) : renderDetail();
  renderTree();
  if (focusTree) $('#tree').focus();
  syncUrl(url);
  return ready;
}

function moveSelection(delta) {
  if (!S.visible.length) return;
  const i = S.visible.indexOf(S.selected);
  const next = S.visible[Math.max(0, Math.min(S.visible.length - 1, (i < 0 ? 0 : i) + delta))];
  if (next && next !== S.selected) select(next, { url: 'replace' });
}

function toggle(id, open) {
  const n = S.byId.get(id);
  if (!n || !n.child_count) return;
  const isOpen = S.expanded.has(id);
  if (open ?? !isOpen) S.expanded.add(id); else S.expanded.delete(id);
  renderTree();
  if (S.expanded.has(id) && !n.children.length) {
    loadChildren(n).then(renderTree).catch((e) => { S.expanded.delete(id); renderTree(); toast(e.message, true); });
  }
}

// Expands every node that has children, or collapses all of them so only the
// orgs remain. A selection that collapsing would hide moves up to its org.
async function setAllExpanded(open) {
  if (open) await loadFullTree();
  if (open) {
    for (const n of S.byId.values()) if (n.child_count) S.expanded.add(n.id);
  } else {
    S.expanded.clear();
  }
  const root = S.selected ? pathTo(S.selected)[0] : null;
  if (!open && root && root.id !== S.selected) select(root.id, { url: 'replace' });
  else renderTree();
}

// ─── Detail view ────────────────────────────────────────────────────────────

let detailSeq = 0;

// hierarchySteps explains the five kinds of node, top-down.
function hierarchySteps() {
  const step = (kind, text) => h('div', null, h('span', { class: `kind k-${kind}` }, KINDS[kind].badge), h('span', { class: 'dim' }, text));
  return h('div', { class: 'steps' },
    step('org', 'a DNS-named organization on one hyperscaler'),
    step('block', 'an address block such as 10.0.0.0/16'),
    step('stage', 'an environment carved out of the block, such as prod or dev'),
    step('subnetwork', 'a network inside the stage'),
    step('secondary_range', 'pod or service ranges for the subnetwork'));
}

async function renderDetail() {
  const pane = $('#detail');
  const id = S.selected;
  if (!id) {
    pane.replaceChildren(h('div', { class: 'empty' },
      h('h3', null, 'Nothing selected'),
      h('p', { class: 'zen-hide' }, 'Pick a node on the left. The hierarchy works top-down:'),
      h('div', { class: 'zen-hide' }, hierarchySteps())));
    S.current = null;
    return;
  }
  const node = S.byId.get(id);
  const seq = ++detailSeq;
  pane.setAttribute('aria-busy', 'true');
  let data;
  try {
    const [d, granted] = await Promise.all([
      api('GET', KINDS[node.kind].url(id)),
      api('POST', '/v1/iam/test-permissions', { resource: { kind: node.kind, id } }),
    ]);
    data = d;
    S.perms = new Set(granted.permissions);
  } catch (e) {
    if (seq === detailSeq) { pane.replaceChildren(problemBox(e)); pane.removeAttribute('aria-busy'); }
    return;
  }
  if (seq !== detailSeq) return;
  // Access and history load beside each other and paint with the rest in one go: no sections popping in one after another.
  // Zen shows none of these, so it does not fetch them.
  const zen = prefs.view === 'zen';
  const [access, history, trend, silences] = await Promise.all([
    !zen && BINDABLE.has(node.kind) && can('ipam.iam.getPolicy') ? accessSection(node) : [],
    !zen && can('ipam.audit.list') ? historySection(node) : [],
    !zen && (node.kind === 'block' || node.kind === 'stage') && data.cidr && data.capacity && !node.limited
      ? api('GET', `/v1/${node.kind}s/${node.id}/capacity-history`).catch((error) => ({ error })) : null,
    !zen && (node.kind === 'block' || node.kind === 'stage') && !node.limited
      ? api('GET', '/v1/alert-silences').then((r) => r.items.filter((x) => x.node === id)).catch(() => []) : [],
  ]);
  if (seq !== detailSeq) return;
  pane.removeAttribute('aria-busy');
  markPending();
  S.current = { node, data };
  pane.classList.toggle('enter', S.grownDetail !== id);
  pane.replaceChildren(...detailView(node, data, trend, silences), ...access, ...history);
  if (S.grownDetail !== id) { S.grownDetail = id; growIn(pane); } // a new node, not a refresh of the same one
}

// zenHide marks a figure Zen leaves out.
const zenHide = (el) => { el?.classList.add('zen-hide'); return el; };

function stat(k, v, cls = '') {
  const tip = STAT_TIPS[k.replace(/^IPv[46] /, '')];
  return h('div', { class: 'stat', 'data-tip': tip ? `${k}: ${tip}` : String(v) }, h('div', { class: 'k' }, k), h('div', { class: 'v ' + cls }, v));
}

function capacityStats(c, prefix = '') {
  // Used for orgs (and the shared tiles of blocks and stages): space in
  // stages, which like a block's is carved, not used.
  const sev = sevOf(c.utilization, 'block');
  return [
    stat(prefix + 'Total', fmtCount(c.total)),
    stat(prefix + 'Allocated', fmtCount(c.allocated)),
    stat(prefix + 'Available', fmtCount(c.available)),
    stat(prefix + 'Utilization', pct(c.utilization), sev),
    c.largest_free_prefix !== undefined
      ? stat('Largest free', c.largest_free_prefix === null ? 'full' : `/${c.largest_free_prefix}`, c.largest_free_prefix === null ? 'crit' : '')
      : null,
  ];
}

// Org totals are kept per address family; IPv4 and IPv6 are never added up.
function familyStats(fc) {
  // Zen keeps Available and Utilization of each family.
  return [['ipv4', 'IPv4 '], ['ipv6', 'IPv6 ']].flatMap(([f, label]) => (fc[f] ? capacityStats(fc[f], label).map((el, i) => (i === 2 || i === 3 ? el : zenHide(el))) : []));
}

function detailView(node, d, trend, silences = []) {
  const k = KINDS[node.kind];
  const title = d.name;
  const childKind = k.child;
  const actions = h('div', { class: 'd-actions' },
    childKind && can(perm(childKind, 'create')) ? h('button', {
      class: 'btn primary', onclick: () => openCreate(childKind, node),
      'data-tip': `Create a ${KINDS[childKind].label} inside this ${k.label}. You can give a CIDR or let the server pick the next free one.`,
    }, `Add ${KINDS[childKind].label}`, h('kbd', null, 'n')) : null,
    can(perm(node.kind, 'update')) ? h('button', { class: 'btn keep', onclick: () => openEdit(node, d), 'data-tip': `Change this ${k.label}'s fields.` }, 'Edit', h('kbd', null, 'e')) : null,
    d.cidr ? h('button', { class: 'btn zen-hide', onclick: () => copy(d.cidr), 'data-tip': `Copy ${d.cidr} to the clipboard.` }, 'Copy CIDR', h('kbd', null, 'c')) : null,
    BINDABLE.has(node.kind) ? h('button', { class: 'btn zen-hide', onclick: () => openExport(node), 'data-tip': `Download this ${k.label} and everything below it as YAML, JSON or CSV, in the format Import reads.` }, 'Export') : null,
    can(perm(node.kind, 'delete')) ? h('button', { class: 'btn danger zen-hide', onclick: () => openDelete(node, d), 'data-tip': `Delete this ${k.label}. You confirm in the next step.` }, 'Delete', h('kbd', null, 'x')) : null);
  // On a phone only the main actions show; this reveals the rest.
  if (actions.children.length > 2) actions.append(h('button', { class: 'btn keep d-more zen-hide', type: 'button', 'aria-label': 'More actions', 'aria-expanded': 'false',
    onclick: (e) => e.currentTarget.setAttribute('aria-expanded', String(actions.classList.toggle('open'))) }, '⋯'));

  // Where the node sits; the links are ordinary paths, so they open in a new tab too.
  const ancestors = pathTo(node.id).slice(0, -1);
  const out = [
    // On a phone the tree and the details take turns; this goes back.
    h('div', { class: 'd-top' },
      h('button', { class: 'btn small back-tree', type: 'button', onclick: () => { document.body.classList.remove('show-detail'); $('#tree').focus(); } }, '← Tree'),
      ancestors.length ? h('nav', { class: 'd-path', 'aria-label': 'Path' }, ancestors.map((n, i) => [
        i ? h('span', { class: 'sep', 'aria-hidden': 'true' }, '/') : null,
        h('a', { href: `/explorer/${n.kind.replace('_', '-')}/${n.id}`, title: `${KINDS[n.kind].label} ${n.name}` },
          h('i', { class: `k-${n.kind}` }), n.name)])) : null),
    h('div', { class: 'd-head' },
      h('span', { class: `kind k-${node.kind}`, 'data-tip': KIND_TIPS[node.kind] }, k.badge),
      h('h1', null, title),
      d.cidr ? h('span', { class: 'cidr', title: 'click to copy', onclick: () => copy(d.cidr) }, cidrText(d.cidr)) : null,
      node.kind === 'org' ? h('span', { class: 'dim' }, d.display_name) : null),
    actions,
    h('div', { class: 'd-meta zen-hide' },
      h('span', { title: 'Click to copy the ID', onclick: () => copy(d.id || d.slug) }, `ID ${d.id}`),
      h('span', { 'data-tip': 'Goes up by one with every change. API writes can send it as If-Match to avoid overwriting someone else\'s edit.' }, `Revision ${d.revision}`),
      h('span', null, `Updated ${ago(d.updated_at)}`)),
    node.limited ? h('div', { class: 'notice' },
      'You can see this because you have access to something inside it. Ask an owner if you need more.') : null,
  ].filter(Boolean);

  const stats = h('div', { class: 'stats' });
  if (node.kind === 'org') {
    const hs = S.cat.hyperscalers.find((x) => x.slug === d.hyperscaler);
    stats.append(stat('Hyperscaler', hs ? hs.display_name : d.hyperscaler, 'text'), stat('Blocks', d.block_count),
      ...(d.capacity_by_family ? familyStats(d.capacity_by_family) : []).filter(Boolean));
  } else if (node.kind === 'block' && d.capacity) {
    // A block has two measures: how much is carved into stages, which
    // decides room for new stages and drives its alerts, and how much the
    // stages' subnetworks actually use.
    const c = d.capacity;
    const used = node.children.reduce((a, st) => a + BigInt(st.capacity?.allocated ?? 0), 0n);
    const total = BigInt(c.total);
    const u = total ? Number((used * 10000n) / total) / 10000 : 0;
    const [, , available, , largest] = capacityStats(c);
    stats.append(zenHide(stat('Total', fmtCount(c.total))), zenHide(stat('In stages', fmtCount(c.allocated))), available,
      stat('Carved', pct(c.utilization), sevOf(c.utilization, 'block')), zenHide(stat('Used by subnetworks', pct(u))), largest);
  } else if (node.kind === 'stage' && d.capacity) {
    const c = d.capacity;
    const [, , available, , largest] = capacityStats(c);
    stats.append(zenHide(stat('Total', fmtCount(c.total))), zenHide(stat('In subnetworks', fmtCount(c.allocated))), available,
      stat('Used', pct(c.utilization), sevOf(c.utilization)), largest);
  } else if (node.kind === 'subnetwork') {
    const reserved = BigInt(d.total_addresses) - BigInt(d.usable_addresses);
    stats.append(zenHide(stat('Total', fmtCount(d.total_addresses))), stat('Usable', fmtCount(d.usable_addresses)),
      zenHide(stat('Reserved', reserved.toString())), stat('Type', d.subnet_type), zenHide(stat('Secondary ranges', d.secondary_range_count)));
  } else {
    stats.append(stat('Kind', d.kind), stat('Total', fmtCount(d.total_addresses)));
  }
  out.push(stats);
  // Silences of this node, muted, next to the figures their alerts are about.
  if (silences.length) out.push(h('div', { class: 'silence-hints' }, silences.map((x) => h('div', { class: 'silence-hint faint' },
    silenceSwitch(x, renderDetail),
    h('span', null, `${ALERT_NAMES[x.alertname] || x.alertname}: ${x.state === 'active' ? (x.expires_at ? `silenced until ${fmtDay(x.expires_at)}` : 'silenced') : x.state === 'expired' ? 'silence expired' : 'silence off'}`),
    h('span', { class: 'dim', title: x.reason }, ` · ${x.reason}`)))));

  if ((node.kind === 'block' || node.kind === 'stage') && d.cidr) {
    out.push(h('h2', { class: 'h-alloc' }, 'Allocation', h('span', { class: 'faint zen-hide' }, `${node.children.length} ${KINDS[childKind].label}${node.children.length === 1 ? '' : 's'} · ${matchMedia('(hover: none)').matches ? 'tap' : 'hover'} a segment for details`)));
    out.push(allocMap(node, d));
    if (trend) out.push(h('h2', null, 'Trend', h('span', { class: 'faint' }, 'allocated share per day, with the forecast dashed')), capacityTrend(trend));
  }

  const props = [
    node.kind === 'stage' ? ['Stage type', d.stage_type] : null,
    ['Description', d.description || h('span', { class: 'faint' }, '—')],
    node.kind === 'subnetwork' ? ['Region', d.region || h('span', { class: 'faint' }, '—')] : null,
    node.kind === 'subnetwork' ? ['Cloud reference', d.cloud_ref ? h('span', { class: 'mono' }, d.cloud_ref) : h('span', { class: 'faint' }, '—')] : null,
    ['Labels', labelChips(d.labels)],
    ['Created', new Date(d.created_at).toLocaleString()],
  ].filter(Boolean);
  out.push(h('h2', { class: 'zen-hide' }, 'Properties'), h('dl', { class: 'kv zen-hide' }, props.map(([a, b]) => [h('dt', null, a), h('dd', null, b)])));

  if (childKind) {
    const cap = KINDS[childKind].label[0].toUpperCase() + KINDS[childKind].label.slice(1);
    out.push(h('h2', { class: 'h-kids' }, `${cap}s`,
      node.kind === 'subnetwork' ? h('span', { class: 'faint zen-hide' }, 'may lie outside the primary range, but never overlap it or each other') : null));
    out.push(childTable(node, childKind));
  }
  return out;
}

// capacityTrend draws the daily allocation of a block or stage as a line and,
// when the history allows, the forecast as a dashed line to the day it is full.
function capacityTrend(hist) {
  const e = hist.error;
  return h('div', { class: 'trend' }, ...(e ? [h('div', { class: 'faint' }, e.status === 403 ? 'No trend for this node.' : e.message)] : trendView(hist)));
}

function trendView(hist) {
  const day = (s) => Date.parse(s + 'T00:00:00Z') / 864e5;
  const ratio = (p) => (BigInt(p.total) ? Number((BigInt(p.allocated) * 10000n) / BigInt(p.total)) / 10000 : 0);
  const pts = hist.points;
  const f = hist.forecast;
  if (pts.length < 2) return [h('div', { class: 'faint' }, 'The trend appears after two days of history.')];
  const x0 = day(pts[0].day);
  const last = pts[pts.length - 1];
  const xLast = day(last.day);
  let xEnd = xLast;
  let yEnd = ratio(last);
  if (f?.exhausts_at) {
    // A date far away would squash the history, so the dashed line stops at a horizon.
    const horizon = xLast + Math.max(30, 2 * (xLast - x0));
    xEnd = Math.min(day(f.exhausts_at), horizon);
    yEnd = xEnd === day(f.exhausts_at) ? 1 : Math.min(1, yEnd + (f.per_day / Number(last.total)) * (xEnd - xLast));
  }
  const W = 600, H = 140;
  const sx = (x) => ((x - x0) / Math.max(1, xEnd - x0)) * W;
  const sy = (y) => H - Math.min(1, Math.max(0, y)) * (H - 4) - 2;
  const line = pts.map((p) => `${sx(day(p.day)).toFixed(1)},${sy(ratio(p)).toFixed(1)}`).join(' ');
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('role', 'img');
  svg.setAttribute('class', 'trend-svg');
  const el = (name, attrs) => { const e = document.createElementNS('http://www.w3.org/2000/svg', name); for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v); return e; };
  svg.append(el('line', { x1: 0, x2: W, y1: sy(1), y2: sy(1), class: 'full' }), el('polyline', { points: line, class: 'used' }));
  if (xEnd > xLast) svg.append(el('line', { x1: sx(xLast), y1: sy(ratio(last)), x2: sx(xEnd), y2: sy(yEnd), class: 'forecast' }));
  let note = 'Not enough history for a forecast yet (it needs 14 days).';
  if (f) {
    note = f.exhausts_at ? `Forecast: full on ${f.exhausts_at}, at ${fmtCount(BigInt(Math.round(f.per_day)).toString())} addresses a day over the last ${f.based_on_days} days.`
      : `No forecast: the last ${f.based_on_days} days show no growth.`;
  }
  svg.setAttribute('aria-label', `Allocated share over time. ${note}`);
  return [svg, h('div', { class: 'trend-axis faint' }, h('span', null, pts[0].day), h('span', null, xEnd > xLast ? f.exhausts_at ?? '' : last.day)),
    h('div', { class: 'trend-note' }, note)];
}

function labelChips(labels) {
  const entries = Object.entries(labels || {});
  if (!entries.length) return h('span', { class: 'faint' }, '—');
  return h('span', { class: 'labels' }, entries.map(([k, v]) => h('span', null, `${k}=${v}`)));
}

function fmtAddr(n, bits) {
  if (bits === 32) return [24n, 16n, 8n, 0n].map((sh) => String((n >> sh) & 255n)).join('.');
  const g = Array.from({ length: 8 }, (_, i) => Number((n >> BigInt(112 - i * 16)) & 0xffffn));
  let best = [-1, 0];
  for (let i = 0; i < 8;) {
    if (g[i]) { i++; continue; }
    let j = i;
    while (j < 8 && !g[j]) j++;
    if (j - i > best[1] && j - i > 1) best = [i, j - i];
    i = j;
  }
  const hex = (a) => a.map((x) => x.toString(16)).join(':');
  return best[0] < 0 ? hex(g) : `${hex(g.slice(0, best[0]))}::${hex(g.slice(best[0] + best[1]))}`;
}

// freeRanges splits the space between children into the largest aligned
// prefixes, so every free piece is a CIDR you could create.
function freeRanges(p, used) {
  const out = [];
  const end = p.n + sizeOf(p);
  let cur = p.n;
  const fill = (to) => {
    while (cur < to) {
      let len = p.len;
      while (cur % (1n << BigInt(p.bits - len)) !== 0n || cur + (1n << BigInt(p.bits - len)) > to) len++;
      out.push({ n: cur, len, bits: p.bits });
      cur += 1n << BigInt(p.bits - len);
    }
  };
  for (const c of used) { fill(c.n); cur = c.n + sizeOf(c) > cur ? c.n + sizeOf(c) : cur; }
  fill(end);
  return out;
}

// allocMap draws a block's stages or a stage's subnetworks along the address
// range, with the free space as its own segments. A fixed line below the bar
// describes the segment under the pointer (or keyboard focus), so nothing has
// to fit inside a narrow segment and nothing pops up over the page.
function allocMap(node, d) {
  const p = parseCidr(d.cidr);
  const total = sizeOf(p);
  const childKind = KINDS[node.kind].child;
  const childLabel = KINDS[childKind].label;
  const gapKind = d.capacity ? 'free' : 'unknown'; // without figures the caller may not see every child
  const pos = (x) => Number((x * 100000n) / total) / 1000;
  const range = (c) => `${fmtAddr(c.n, c.bits)} – ${fmtAddr(c.n + sizeOf(c) - 1n, c.bits)}`;
  const share = (c) => { const v = pos(sizeOf(c)); return v >= 1 ? `${v.toFixed(0)}%` : v >= 0.1 ? `${v.toFixed(1)}%` : '<0.1%'; };
  const items = node.children.filter((c) => c.cidr).map((c) => ({ node: c, ...parseCidr(c.cidr) })).sort((a, b) => (a.n < b.n ? -1 : 1));
  // Ranges of deleted subnetworks that auto-allocation leaves alone for now are free, but marked.
  const waiting = (d.capacity?.waiting?.ranges || []).map((w) => ({ gap: true, until: w.until, ...parseCidr(w.cidr) }));
  const byStart = (a, b) => (a.n < b.n ? -1 : 1);
  const segs = [...items, ...waiting, ...freeRanges(p, [...items, ...waiting].sort(byStart)).map((g) => ({ gap: true, ...g }))].sort(byStart);
  const gapOf = (x) => (x.until ? 'waiting' : gapKind);
  const waitDay = (x) => new Date(x.until).toLocaleDateString();
  const canCreate = can(perm(childKind, 'create'));

  const info = h('div', { class: 'map-info', 'aria-live': 'polite' });
  const paint = (...parts) => info.replaceChildren(...parts.filter(Boolean));
  const free = segs.filter((x) => x.gap).reduce((n, x) => n + sizeOf(x), 0n);
  const overview = () => paint(
    h('span', { class: 'mono' }, cidrText(d.cidr)), h('span', { class: 'faint mono' }, range(p)),
    h('span', null, `${fmtCount(total.toString())} addresses`),
    h('span', { class: 'faint' }, `${plural(items.length, childLabel)}${gapKind === 'free' ? ` · ${fmtCount(free.toString())} free in ${plural(segs.length - items.length, 'range')}` : ''}`),
    d.capacity?.waiting ? h('span', { class: 'faint' }, `${fmtCount(d.capacity.waiting.addresses)} of them wait after a delete`) : null);
  const describe = (x) => {
    const cidr = `${fmtAddr(x.n, x.bits)}/${x.len}`;
    if (x.gap) {
      paint(
        h('span', { class: `seg-chip ${gapOf(x)}` }, x.until ? 'Waiting' : gapKind === 'free' ? 'Free' : 'Not visible'),
        h('span', { class: 'mono' }, cidr), h('span', { class: 'faint mono' }, range(x)),
        h('span', null, `${fmtCount(sizeOf(x).toString())} addresses · ${share(x)} of ${d.cidr}`),
        x.until ? h('span', { class: 'faint' }, `a deleted subnetwork used it; auto-allocation skips it until ${waitDay(x)}`) : null,
        gapKind === 'free' && canCreate ? h('span', { class: 'faint' }, `click to add a ${childLabel} here`)
          : gapKind === 'unknown' ? h('span', { class: 'faint' }, 'your access starts below this level') : null);
      return;
    }
    const c = x.node;
    const u = c.capacity?.utilization;
    paint(
      h('span', { class: `kind k-${c.kind}` }, KINDS[c.kind].badge), h('b', null, c.name),
      c.kind === 'subnetwork' && c.tag ? h('span', { class: 'tag' }, c.tag) : null,
      h('span', { class: 'mono' }, cidrText(c.cidr)), h('span', { class: 'faint mono' }, range(x)),
      h('span', null, `${fmtCount(sizeOf(x).toString())} addresses · ${share(x)} of ${d.cidr}`),
      u == null ? null : h('span', { class: sevOf(u) }, `${pct(u)} used`));
  };

  // Clicking free space opens a short form right under the bar: size, name
  // and type, which is all most allocations need; "More fields" opens the
  // full form with the range filled in.
  const place = h('div', { class: 'map-place', hidden: true });
  const placeAt = (x) => {
    const typeKey = childKind === 'stage' ? 'stage_type' : 'subnet_type';
    const sizes = [];
    for (let l = x.len; l <= Math.min(x.bits, x.len + 8); l++) sizes.push(l);
    const size = h('select', { name: 'size', 'aria-label': 'Size' },
      sizes.map((l) => h('option', { value: l }, `/${l} · ${fmtCount((1n << BigInt(x.bits - l)).toString())} addresses`)));
    const name = h('input', {
      name: 'name', autocomplete: 'off', spellcheck: 'false', 'aria-label': `${childLabel} name`,
      placeholder: childKind === 'stage' ? 'name (default: the type)' : 'name, e.g. k8s-nodes-a',
    });
    const type = h('select', { name: typeKey, 'aria-label': `${childLabel} type`, required: true },
      childKind === 'subnetwork' ? h('option', { value: '', disabled: true, selected: true }, 'Type…') : null,
      opts(childKind === 'stage' ? S.cat.stageTypes : S.cat.subnetTypes).map((o) => h('option', { value: o.value }, o.label)));
    const err = h('div', { class: 'err', role: 'alert' });
    const create = h('button', { class: 'btn primary small', type: 'submit' }, 'Create');
    const cidr = () => `${fmtAddr(x.n, x.bits)}/${size.value}`;
    const close = () => { place.hidden = true; place.replaceChildren(); };
    const submit = async (e) => {
      e.preventDefault();
      if (childKind === 'subnetwork' && !name.value.trim()) { name.focus(); return; }
      if (!type.value) { type.focus(); return; }
      if (create.disabled) return; // a second click while the first is on its way
      create.disabled = true;
      err.replaceChildren();
      const body = { cidr: cidr(), [typeKey]: type.value, ...(name.value.trim() ? { name: name.value.trim() } : {}) };
      try {
        const created = await api('POST', KINDS[node.kind].children(node.id), body);
        toast(`Created ${childLabel} ${created.name} ${created.cidr}`, false, { ms: 8000, action: { label: 'Copy CIDR', run: () => copy(created.cidr) } });
        S.expanded.add(node.id);
        S.selected = created.id;
        await loadTree();
        await renderDetail();
      } catch (ex) {
        err.replaceChildren(ex.message);
        create.disabled = false;
      }
    };
    place.replaceChildren(h('form', { class: 'map-place-form', onsubmit: submit, onkeydown: (e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); } } },
      h('span', { class: 'dim' }, `New ${childLabel} at`), h('span', { class: 'mono' }, fmtAddr(x.n, x.bits)),
      size, name, type, create,
      h('button', { class: 'btn small', type: 'button', onclick: () => { close(); openCreate(childKind, node, { cidr: cidr() }); } }, 'More fields…'),
      h('button', { class: 'icon x', type: 'button', title: escTip('Cancel'), 'aria-label': 'Cancel', onclick: close }, '×'),
      err));
    place.hidden = false;
    name.focus();
  };

  const openOf = (x) => (x.gap ? (gapKind === 'free' && canCreate ? () => placeAt(x) : null) : () => select(x.node.id));
  const bar = h('div', { class: 'map', onmouseleave: overview, onfocusout: (e) => { if (!bar.contains(e.relatedTarget)) overview(); } },
    segs.map((x) => {
      const left = pos(x.n - p.n);
      const width = Math.max(pos(sizeOf(x)), 0.25);
      const open = openOf(x);
      const u = x.node?.capacity?.utilization;
      return h('div', {
        class: x.gap ? `seg gap ${gapKind}${x.until ? ' waiting' : ''}` : `seg item ${sevOf(u, x.node.kind)}`,
        style: { left: `${left}%`, width: `${width}%` },
        tabIndex: open || !x.gap ? 0 : -1,
        role: open ? 'button' : null,
        'aria-label': x.gap ? `${gapOf(x)} ${fmtAddr(x.n, x.bits)}/${x.len}${open ? ': create here' : ''}` : `${x.node.name} ${x.node.cidr}`,
        onmouseenter: () => describe(x), onfocus: () => describe(x),
        onclick: open, onkeydown: (e) => { if ((e.key === 'Enter' || e.key === ' ') && open) { e.preventDefault(); e.stopPropagation(); open(); } },
      }, x.gap ? (width > 14 ? h('span', { class: 'sl' }, `/${x.len}`) : null)
        : width > 7 ? h('span', { class: 'sl' }, h('b', null, x.node.name), width > 20 ? h('span', null, x.node.cidr) : null) : null);
    }));
  overview();
  // On a phone the thin segments are hard to hit; "List" shows the same ranges as rows.
  const list = h('div', { class: 'map-rows' }, segs.map((x) => h('button', { class: `map-row ${x.gap ? `gap ${gapKind}${x.until ? ' waiting' : ''}` : 'item'}`, type: 'button', disabled: !openOf(x) && x.gap, onclick: openOf(x) },
    h('b', null, x.until ? `waiting until ${waitDay(x)}` : x.gap ? gapKind : x.node.name), h('span', { class: 'mono' }, x.gap ? `${fmtAddr(x.n, x.bits)}/${x.len}` : x.node.cidr),
    h('span', { class: 'faint' }, x.gap ? share(x) : `${share(x)}${x.node.capacity ? ` · ${pct(x.node.capacity.utilization)}` : ''}`))));
  const alloc = h('div', { class: 'alloc' }, bar, list, info, place);
  const toggle = h('button', { class: 'btn small map-toggle', type: 'button', 'aria-pressed': 'false',
    onclick: () => { toggle.setAttribute('aria-pressed', String(alloc.classList.toggle('as-list'))); toggle.textContent = alloc.classList.contains('as-list') ? 'Bar' : 'List'; } }, 'List');
  alloc.prepend(toggle);
  return alloc;
}

function childTable(node, childKind) {
  if (!node.children.length) {
    return h('div', { class: 'empty' }, `No ${KINDS[childKind].label}s yet. Use “Add ${KINDS[childKind].label}” to create one.`);
  }
  // Columns that would be empty for every row (subnetworks have no
  // utilization; leaves have no children) are left out.
  const utilOf = (c) => (c.capacity && c.kind !== 'org' ? c.capacity.utilization : null);
  const showUsed = node.children.some((c) => utilOf(c) != null);
  const showKids = node.children.some((c) => c.child_count);
  const grandchild = KINDS[KINDS[childKind].child];
  const rows = node.children.map((c) => {
    const util = utilOf(c);
    return h('tr', { onclick: () => select(c.id) },
      h('td', null, h('span', { class: `kind k-${c.kind}` }, KINDS[c.kind].badge), ' ', c.name),
      h('td', { class: 'dim mono' }, cidrText(c.cidr) || ''),
      h('td', { class: 'faint hide-s zen-hide' }, c.tag || ''),
      h('td', { class: 'r num hide-s zen-hide' }, c.cidr ? fmtCount(sizeOf(parseCidr(c.cidr)).toString()) : ''),
      showUsed ? h('td', { class: 'r num ' + sevOf(util, c.kind) }, util == null ? '' : pct(util)) : null,
      showKids ? h('td', { class: 'r faint' }, c.child_count ? `${c.child_count} ▸` : '') : null);
  });
  return h('div', { class: 'table-wrap' }, h('table', null,
    h('thead', null, h('tr', null, h('th', null, 'Name'), h('th', null, 'CIDR'), h('th', { class: 'hide-s zen-hide' }, 'Type'),
      h('th', { class: 'r hide-s zen-hide' }, 'Addresses'), showUsed ? h('th', { class: 'r' }, 'Used') : null,
      showKids ? h('th', { class: 'r' }, grandchild ? `${grandchild.label[0].toUpperCase()}${grandchild.label.slice(1)}s` : 'Children') : null)),
    h('tbody', null, rows)));
}

// cards labels each cell with its column title, so a phone can show the table
// as stacked cards (table.cards in app.css). Wide screens still see a table.
function cards(table, extra = '') {
  const heads = [...table.tHead.rows[0].cells].map((c) => c.textContent);
  table.classList.add('cards');
  if (extra) table.classList.add(extra);
  for (const tr of table.tBodies[0].rows) [...tr.cells].forEach((td, i) => { if (heads[i]) td.dataset.label = heads[i]; });
  return table;
}

// narrow is true where the phone layout applies (see "Phones" in app.css).
const narrow = () => matchMedia('(max-width: 860px)').matches;
// backTo makes the "← Admin" style button that returns from a page to its list on a phone.
const backTo = (label, cls, fn) => h('button', { class: 'btn small back-page', type: 'button', onclick: () => {
  document.body.classList.remove(cls); fn?.();
  const item = $(cls === 'show-api-page' ? '#api-nav .api-item.active' : '#admin-nav button.active');
  if (item) { item.tabIndex = item.tabIndex; item.focus({ preventScroll: true }); } // keep the keyboard where the list left off
} }, `← ${label}`);

function problemBox(e) {
  const p = e.problem || {};
  // Field errors that only repeat the message (a single-field failure) add nothing.
  const items = [...(p.errors || []).filter((f) => !e.message.includes(f.message)).map((f) => `${f.field || 'request'}: ${f.message}`),
    ...(p.conflicts || []).map((c) => `conflicts with ${c.kind.replace('_', ' ')} ${c.name} ${c.cidr} (${c.relation})`)];
  return h('div', { class: 'problem' },
    h('span', { class: 'code' }, p.code || 'ERROR'), ' ', e.message,
    items.length ? h('ul', null, items.map((i) => h('li', null, i))) : null);
}

// ─── Modal + forms ──────────────────────────────────────────────────────────

const modal = $('#modal');

// openModal shows the shared dialog. With side, it slides in from the right
// as a panel, the way cloud consoles edit a resource: used for forms and
// editors, so the page they change stays in view. Short confirmations, search
// and help stay centred.
//
// A click on the backdrop, Esc, × and Cancel all go through requestClose.
// Dialogs that edit something pass guard = { dirty, save, saveLabel }: while
// dirty() is true, closing asks whether to save the changes first. Dialogs
// without a guard (search, help, status) just close.
let modalGuard = null;
// Safari cannot animate a dialog out of the top layer (no `overlay` transition), so closing
// plays the exit as a class while the dialog is still open, then closes it for real.
let closeTimer = 0;
const closeNow = modal.close.bind(modal);
modal.close = () => {
  if (!modal.open || closeTimer) return;
  modal.classList.add('closing');
  closeTimer = setTimeout(() => { closeTimer = 0; modal.classList.remove('closing'); closeNow(); }, 400); // = --dur
};
// escTip is the × tooltip: touch screens have no Esc key to name.
const escTip = (verb) => (matchMedia('(hover: none)').matches ? null : `${verb} (Esc)`);
function openModal({ title, body, foot, wide = false, side = false, onClose, guard = null }) {
  clearTimeout(closeTimer); closeTimer = 0; modal.classList.remove('closing'); // reopened mid-exit
  modal.replaceChildren(...[
    h('div', { class: 'm-head' }, h('span', { class: 't' }, title),
      h('button', { class: 'icon x', title: escTip('Close'), 'aria-label': 'Close', onclick: () => requestClose() }, '×')),
    h('div', { class: 'm-body' }, body),
    foot ? h('div', { class: 'm-foot' }, foot) : null].filter(Boolean));
  modal.classList.toggle('side', side);
  modal.classList.toggle('wide', wide && !side);
  modalGuard = guard;
  // The close event is queued; when another dialog opened in the meantime, it
  // belongs to the old one and must not clear the new one's guard.
  modal.onclose = () => {
    if (modal.open) return;
    modalGuard = null;
    onClose?.();
    if (S.view === 'tree') $('#tree').focus();
  };
  if (!modal.open) modal.showModal();
}

// requestClose closes the dialog, unless it has unsaved changes: then it asks.
// From Esc the prompt opens after the key event, or the same Esc closes it.
function requestClose({ fromKey = false } = {}) {
  if (!modal.open || unsaved.open) return;
  let dirty = false;
  try { dirty = !!modalGuard?.dirty(); } catch { dirty = true; }
  if (!dirty) modal.close();
  else if (fromKey) { const g = modalGuard; setTimeout(() => askUnsaved(g)); }
  else askUnsaved(modalGuard);
}

modal.addEventListener('cancel', (e) => { e.preventDefault(); requestClose({ fromKey: true }); });

// The backdrop is the dialog element itself, outside its box. Both the press
// and the release must land there, so selecting text in a field and letting
// go over the backdrop does not close the dialog.
const onBackdrop = (e) => {
  if (e.target !== modal) return false;
  const r = modal.getBoundingClientRect();
  return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
};
let pressedBackdrop = false;
modal.addEventListener('pointerdown', (e) => { pressedBackdrop = onBackdrop(e); });
modal.addEventListener('click', (e) => {
  if (pressedBackdrop && onBackdrop(e)) requestClose();
  pressedBackdrop = false;
});

// unsaved is the "Save changes?" prompt, stacked above the dialog. Esc or a
// click outside it means keep editing.
const unsaved = h('dialog', { class: 'unsaved', 'aria-labelledby': 'unsaved-title' });
document.body.append(unsaved);
unsaved.addEventListener('click', (e) => { if (e.target === unsaved) unsaved.close(); });
unsaved.addEventListener('close', () => unsaved.replaceChildren());

function askUnsaved(guard) {
  const keep = h('button', { class: 'btn', type: 'button', onclick: () => unsaved.close() }, 'Keep editing');
  const discard = h('button', { class: 'btn danger', type: 'button', onclick: () => { unsaved.close(); modal.close(); } }, 'Discard');
  const save = guard.save ? h('button', {
    class: 'btn primary', type: 'button',
    onclick: () => { unsaved.close(); guard.save(); },
  }, guard.saveLabel || 'Save') : null;
  unsaved.replaceChildren(h('div', { class: 'm-body' },
    h('h3', { id: 'unsaved-title' }, 'Save changes?'),
    h('p', { class: 'dim' }, 'You have changes that are not saved yet.')),
  h('div', { class: 'm-foot' }, keep, discard, save));
  unsaved.showModal();
  keep.focus();
}

// formState serialises every control under root, to tell whether a dialog
// changed since it opened.
function formState(root) {
  return JSON.stringify([...root.querySelectorAll('input, select, textarea')]
    .filter((el) => !el.matches('[type=search], [data-no-dirty]'))
    .map((el) => (el.type === 'checkbox' || el.type === 'radio' ? el.checked
      : el.type === 'file' ? [...el.files].map((f) => f.name) : el.value)));
}

function parseLabels(text) {
  const out = {};
  for (const raw of text.split('\n')) {
    const line = raw.trim();
    if (!line) continue;
    const i = line.indexOf('=');
    if (i <= 0) throw new Error(`label line “${line}” must look like key=value`);
    out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return out;
}
const labelsText = (l) => Object.entries(l || {}).map(([k, v]) => `${k}=${v}`).join('\n');

// openForm renders fields and calls submit(values). Each field spec:
// { key, label, type, value, options, help, placeholder, required, cidr,
// onchange(value, values) for a select }. changed: ask before closing even if
// untouched (the form replaced one the user already edited).
function openForm({ title, fields, submitLabel = 'Save', submit, changed = false }) {
  const ctls = {};
  const errBox = h('div');
  const rows = fields.map((f) => {
    const err = h('div', { class: 'err' });
    let ctl;
    if (f.type === 'cidr') {
      ctl = cidrControl(f);
    } else if (f.type === 'select') {
      const el = h('select', { name: f.key, required: !!f.required, onchange: f.onchange ? () => f.onchange(el.value, readValues()) : null },
        f.placeholder ? h('option', { value: '', disabled: true, selected: !f.value }, f.placeholder) : null,
        f.options.map((o) => h('option', { value: o.value, selected: o.value === f.value }, o.label)));
      ctl = { el, get: () => el.value };
    } else if (f.type === 'checkbox') {
      const el = h('input', { type: 'checkbox', name: f.key, checked: !!f.value });
      ctl = { el, get: () => el.checked };
    } else if (f.type === 'textarea' || f.type === 'labels') {
      const el = h('textarea', { name: f.key, placeholder: f.placeholder || (f.type === 'labels' ? 'e.g. team=network\ncost-center=4711' : ''), spellcheck: 'false' },
        f.type === 'labels' ? labelsText(f.value) : (f.value || ''));
      ctl = { el, get: () => (f.type === 'labels' ? parseLabels(el.value) : el.value) };
    } else {
      const el = h('input', {
        name: f.key, type: ['number', 'password', 'date'].includes(f.type) ? f.type : 'text', value: f.value ?? '', placeholder: f.placeholder || '',
        autocomplete: 'off', spellcheck: 'false', step: f.step || null,
      });
      ctl = { el, get: () => (f.type === 'number' ? (el.value === '' ? null : Number(el.value)) : el.value.trim()) };
    }
    ctl.err = err;
    ctls[f.key] = ctl;
    return h('div', { class: 'field' },
      labelFor(f.type === 'cidr' ? ctl.el.querySelector('input[name=cidr]') : ctl.el, f.label, f.required ? h('span', { class: 'accent', 'aria-hidden': 'true' }, ' *') : ''),
      h('div', { class: 'ctl' }, f.type === 'checkbox' ? h('label', { class: 'check' }, ctl.el, 'on')
        : f.type === 'password' ? h('span', { class: 'reveal-wrap' }, ctl.el, h('button', { type: 'button', class: 'reveal', 'aria-pressed': 'false' }, 'Show')) : ctl.el, f.help ? h('div', { class: 'help' }, f.help) : null, err));
  });

  const readValues = () => Object.fromEntries(Object.entries(ctls).map(([k, c]) => [k, c.get()]));
  const submitBtn = h('button', { class: 'btn primary', type: 'submit' }, submitLabel, h('kbd', null, '⏎'));
  const form = h('form', {
    onsubmit: async (e) => {
      e.preventDefault();
      errBox.replaceChildren();
      Object.values(ctls).forEach((c) => c.err.replaceChildren());
      let values;
      try {
        values = readValues();
      } catch (err) {
        errBox.replaceChildren(h('div', { class: 'problem' }, err.message));
        return;
      }
      submitBtn.disabled = true;
      try {
        await submit(values);
        modal.close();
      } catch (err) {
        // Each problem is said once: next to its field when there is one (the
        // CIDR control's own verdict already shows CIDR problems), with only the
        // hint on what to do above; otherwise in full above the form.
        let placed = 0;
        for (const fe of err.problem?.errors || []) {
          const key = (fe.field || '').split('.')[0];
          const ctl = ctls[key === 'prefix_length' ? 'cidr' : key];
          if (!ctl) continue;
          placed++;
          if (ctl.recheck) ctl.recheck(); else ctl.err.append(h('div', null, fe.message));
        }
        const hint = HINTS[err.problem?.code];
        errBox.replaceChildren(placed && hint ? h('div', { class: 'problem' }, hint) : problemBox(err));
      } finally {
        submitBtn.disabled = false;
      }
    },
  }, rows, errBox, // problems sit just above the buttons, next to what the user acts on
  h('div', { class: 'm-foot' }, h('span', { class: 'hint' }, 'Esc to cancel'),
    h('button', { class: 'btn', type: 'button', onclick: () => requestClose() }, 'Cancel'), submitBtn));

  const initial = formState(form);
  openModal({
    title, body: form, side: true,
    guard: { dirty: () => changed || formState(form) !== initial, save: () => form.requestSubmit(), saveLabel: submitLabel },
  });
  modal.querySelector('.m-body').style.paddingBottom = '0';
  // On touch screens a focused <select> swallows the first tap, and when switching the provider type the rebuilt form focuses it again, which reopens the picker. So there the first text field gets the focus.
  form.querySelector(matchMedia('(pointer: coarse)').matches ? 'input:not([type=checkbox]), textarea' : 'input:not([type=checkbox]), select, textarea')?.focus();
}

// cidrControl: explicit CIDR with live server-side validation, optionally an
// "auto" mode that sends prefix_length, plus next-available suggestions.
function cidrControl(f) {
  const c = f.cidr;
  // A new child starts in auto (the next free range of a size) unless a CIDR
  // was given, such as from a click on free space in the allocation map.
  let mode = c.allowAuto && !f.value ? 'auto' : 'explicit';
  const input = h('input', { name: 'cidr', value: f.value || '', placeholder: c.placeholder || 'e.g. 10.0.0.0/24', autocomplete: 'off', spellcheck: 'false', inputmode: 'url' });
  const plen = h('input', { name: 'suggest-prefix', type: 'number', min: 0, max: 128, value: c.defaultPrefix || '', placeholder: '24', 'aria-label': 'Prefix length to suggest', style: { width: '74px' } });
  const verdict = h('div', { class: 'verdict', role: 'status', 'aria-live': 'polite' }, h('span', { class: 'faint' }, 'Type a CIDR to check it against existing allocations'));

  const showVerdict = (v) => {
    if (v.valid && v.warnings.length) {
      verdict.className = 'verdict warn';
      verdict.replaceChildren(`✓ ${v.canonical_cidr} · ${fmtCount(v.total_addresses)} addresses`,
        ...v.warnings.map((x) => h('div', { class: 'v-line' }, `! ${x.message}.${x.code === 'CIDR_OVERLAP' ? ' Fine in separate networks; it raises an alert.' : ''}`)));
      return;
    }
    if (v.valid) {
      verdict.className = 'verdict ok';
      verdict.replaceChildren(`✓ ${v.canonical_cidr} · ${fmtCount(v.total_addresses)} addresses · no conflicts`);
      return;
    }
    verdict.className = 'verdict bad';
    verdict.replaceChildren(
      ...v.violations.map((x) => h('div', { class: 'v-line', title: x.code }, `✗ ${x.message}`)),
      ...v.conflicts.map((x) => h('div', { class: 'v-conf' }, `  ↳ ${x.kind.replace('_', ' ')} ${x.name} ${x.cidr} (${x.relation})`)),
      ...(v.violations.some((x) => x.code === 'CIDR_NOT_CANONICAL') && v.canonical_cidr
        ? [h('button', { class: 'btn small', type: 'button', onclick: () => { input.value = v.canonical_cidr; validate(); } }, `Use ${v.canonical_cidr}`)]
        : []));
  };

  const validate = debounce(async () => {
    const raw = input.value.trim();
    if (!raw) { verdict.className = 'verdict'; verdict.replaceChildren(h('span', { class: 'faint' }, 'Type a CIDR to check it against existing allocations')); return; }
    try {
      showVerdict(await api('POST', '/v1/validate/cidr', { parent: { kind: c.parentKind, id: c.parentId }, cidr: raw, ...(c.ignoreId ? { ignore_id: c.ignoreId } : {}) }));
    } catch (e) {
      verdict.className = 'verdict bad';
      verdict.replaceChildren(h('div', { class: 'v-line' }, e.message));
    }
  }, 160);
  // "/22" in the CIDR field means the next free /22.
  input.addEventListener('input', () => {
    const m = c.allowAuto && input.value.trim().match(/^\/(\d{1,3})$/);
    if (!m) {
      const typed = input.value.trim().match(/\/(\d{1,3})$/);
      if (typed) plen.value = typed[1]; // one prefix length, not two
      validate();
      return;
    }
    input.value = '';
    plen.value = m[1];
    setMode('auto');
  });

  const preview = debounce(async () => {
    if (mode !== 'auto') return;
    const n = plen.value;
    if (n === '') { verdict.className = 'verdict'; verdict.replaceChildren('Enter a prefix length'); return; }
    // The tree already knows the largest free range; asking for more only
    // earns a 409.
    const fits = c.largestFree;
    if (fits === null || (fits !== undefined && Number(n) < fits)) {
      verdict.className = 'verdict bad';
      verdict.replaceChildren(h('div', { class: 'v-line' }, fits === null ? 'There is no free space left here.' : `No /${n} is free here; the largest free range is a /${fits}.`));
      return;
    }
    try {
      const r = await api('GET', `${c.nextUrl}?prefix_length=${n}`);
      verdict.className = 'verdict ok';
      verdict.replaceChildren(`Will allocate ${r.candidates[0]} (lowest free /${n})`);
    } catch (e) {
      verdict.className = 'verdict bad';
      verdict.replaceChildren(h('div', { class: 'v-line' }, e.message));
    }
  }, 160);
  plen.addEventListener('input', preview);

  const suggest = c.nextUrl ? h('button', {
    class: 'btn small', type: 'button', title: 'Fill in the lowest free prefix of this length',
    onclick: async () => {
      const n = plen.value || c.defaultPrefix;
      if (!n) { plen.focus(); return; }
      try {
        const r = await api('GET', `${c.nextUrl}?prefix_length=${n}`);
        input.value = r.candidates[0];
        validate();
      } catch (e) { toast(e.message, true); }
    },
  }, 'Suggest') : null;

  const explicitLine = h('div', { class: 'line' }, input, c.nextUrl ? [h('span', { class: 'faint' }, '/'), plen, suggest] : null);
  const autoPlen = h('input', { name: 'auto-prefix', type: 'number', min: 0, max: 128, value: c.defaultPrefix || '', placeholder: '24', 'aria-label': 'Prefix length', style: { width: '74px' } });
  const autoLine = h('div', { class: 'line' }, h('span', { class: 'dim' }, 'Prefix length /'), autoPlen,
    c.defaultPrefix ? h('span', { class: 'faint' }, `default /${c.defaultPrefix}: room for ${2 ** (c.defaultExtra || 0)} of this size`) : null);
  autoPlen.addEventListener('input', () => { plen.value = autoPlen.value; preview(); });

  const toggleEl = c.allowAuto ? h('div', { class: 'seg-toggle', role: 'group', 'aria-label': 'How to choose the range' },
    ...['explicit', 'auto'].map((m) => h('button', {
      type: 'button', 'data-mode': m, onclick: () => setMode(m, true),
      'aria-label': m === 'auto' ? 'Auto: the next free range of a size' : 'Explicit: type a CIDR',
    }, m))) : null;

  function setMode(m, focus = false) {
    mode = m;
    toggleEl?.querySelectorAll('button').forEach((b) => {
      b.classList.toggle('on', b.dataset.mode === m);
      b.setAttribute('aria-pressed', String(b.dataset.mode === m));
    });
    explicitLine.hidden = m !== 'explicit';
    autoLine.hidden = m !== 'auto';
    if (m === 'auto') { autoPlen.value = plen.value; if (focus || document.activeElement === input) autoPlen.focus(); preview(); }
    else { if (focus) input.focus(); validate(); }
  }
  setMode(mode);
  return {
    recheck: () => (mode === 'auto' ? preview() : validate()),
    el: h('div', { class: 'ctl' }, toggleEl, explicitLine, autoLine, verdict),
    get: () => (mode === 'auto'
      ? { prefix_length: autoPlen.value === '' ? null : Number(autoPlen.value) }
      : { cidr: input.value.trim() }),
  };
}

// Builds the body for a create (all values) or a patch (changed values only).
function body(values, initial) {
  const out = {};
  for (const [k, v] of Object.entries(values)) {
    if (k === 'cidr') { Object.assign(out, v); continue; }
    if (v === '' && ['region', 'cloud_ref'].includes(k)) { out[k] = null; continue; }
    out[k] = v;
  }
  if (!initial) return out;
  for (const k of Object.keys(out)) {
    const a = JSON.stringify(out[k] ?? null);
    const b = JSON.stringify(initial[k] ?? (k === 'labels' ? {} : null));
    if (a === b || (k === 'description' && (out[k] || '') === (initial[k] || ''))) delete out[k];
  }
  return out;
}

const opts = (items, label = (x) => (x.slug === x.display_name.toLowerCase() ? x.display_name : `${x.slug} — ${x.display_name}`)) => items.map((x) => ({ value: x.slug, label: label(x) }));

function fieldsFor(kind, { parent, data, cidr: preset } = {}) {
  const d = data || {};
  const cidr = (parentKind, parentId, extra = {}) => ({
    key: 'cidr', label: 'CIDR', type: 'cidr', required: true, value: d.cidr ?? preset,
    cidr: { parentKind, parentId, ignoreId: d.id, ...(parent?.cidr ? { placeholder: `within ${parent.cidr}` } : {}), ...extra },
  });
  switch (kind) {
    case 'org':
      return [
        { key: 'name', label: 'name', required: true, value: d.name, placeholder: 'e.g. eu.region.acme', help: 'lower-case DNS name' },
        { key: 'display_name', label: 'display name', value: d.display_name },
        { key: 'hyperscaler', label: 'hyperscaler', type: 'select', value: d.hyperscaler, required: true,
          options: opts(S.cat.hyperscalers.filter((x) => x.enabled || x.slug === d.hyperscaler)) },
        { key: 'description', label: 'description', type: 'textarea', value: d.description },
        { key: 'labels', label: 'labels', type: 'labels', value: d.labels },
        { key: 'deletion_protection', label: 'protect', type: 'checkbox', value: d.deletion_protection, help: 'Refuse to delete this while on, also when a parent is deleted. Turning it off needs the delete permission.' },
      ];
    case 'block':
      return [
        { key: 'name', label: 'name', required: true, value: d.name, placeholder: 'e.g. core-eu-1' },
        cidr('org', parent?.id ?? d.org_id, { placeholder: 'e.g. 10.0.0.0/16' }),
        { key: 'description', label: 'description', type: 'textarea', value: d.description },
        { key: 'labels', label: 'labels', type: 'labels', value: d.labels },
        { key: 'deletion_protection', label: 'protect', type: 'checkbox', value: d.deletion_protection ?? S.settings?.protect_new_blocks, help: 'Refuse to delete this while on, also when a parent is deleted. Turning it off needs the delete permission.' },
      ];
    case 'stage':
      // A block may hold several stages of one type; the name tells them apart.
      return [
        { key: 'stage_type', label: 'stage type', type: 'select', required: true, value: d.stage_type, options: opts(S.cat.stageTypes) },
        { key: 'name', label: 'name', required: !!data, value: d.name, placeholder: data ? '' : 'same as the type',
          help: data ? 'Unique in the block.' : 'Unique in the block. Empty uses the type, or type-2, type-3 … when a stage already has that name.' },
        cidr('block', parent?.id ?? d.block_id, data ? {} : { allowAuto: true, nextUrl: KINDS.block.next(parent.id), largestFree: parent.capacity?.largest_free_prefix, defaultPrefix: suggestPrefix(parent, 2), defaultExtra: 2 }),
        { key: 'description', label: 'description', type: 'textarea', value: d.description },
        { key: 'labels', label: 'labels', type: 'labels', value: d.labels },
        { key: 'deletion_protection', label: 'protect', type: 'checkbox', value: d.deletion_protection, help: 'Refuse to delete this while on, also when a parent is deleted. Turning it off needs the delete permission.' },
      ];
    case 'subnetwork':
      return [
        { key: 'name', label: 'name', required: true, value: d.name, placeholder: 'e.g. k8s-nodes-a' },
        // Chosen on purpose: a preset type is easy to miss and hard to notice later.
        { key: 'subnet_type', label: 'subnet type', type: 'select', required: true, value: d.subnet_type, options: opts(S.cat.subnetTypes),
          placeholder: data ? null : 'Choose a type…',
          help: S.cat.subnetTypes.filter((x) => x.description).map((x) => `${x.display_name}: ${x.description}`).join(' · ') || null },
        cidr('stage', parent?.id ?? d.stage_id, data ? {} : { allowAuto: true, nextUrl: KINDS.stage.next(parent.id), largestFree: parent.capacity?.largest_free_prefix, defaultPrefix: suggestPrefix(parent, 4), defaultExtra: 4 }),
        { key: 'region', label: 'region', value: d.region, placeholder: 'e.g. eu-central-1' },
        { key: 'cloud_ref', label: 'cloud reference', value: d.cloud_ref, placeholder: 'arn:… / resource id / self-link' },
        { key: 'description', label: 'description', type: 'textarea', value: d.description },
        { key: 'labels', label: 'labels', type: 'labels', value: d.labels },
      ];
    case 'secondary_range':
      return [
        { key: 'name', label: 'name', required: true, value: d.name, placeholder: 'e.g. pods' },
        { key: 'kind', label: 'kind', type: 'select', value: d.kind, options: [{ value: 'pods', label: 'pods' }, { value: 'services', label: 'services' }] },
        cidr('subnetwork', parent?.id ?? d.subnetwork_id, { placeholder: '100.64.0.0/14' }),
        { key: 'description', label: 'description', type: 'textarea', value: d.description },
        { key: 'labels', label: 'labels', type: 'labels', value: d.labels },
      ];
    default:
      return [];
  }
}

// A sensible default prefix: the parent's length plus a few bits.
// suggestPrefix is the default size for a new child: extra bits below the
// parent, or smaller when only a smaller range is still free.
function suggestPrefix(parent, extra) {
  if (!parent?.cidr) return '';
  const p = parseCidr(parent.cidr);
  return String(Math.min(p.bits, Math.max(p.len + extra, parent.capacity?.largest_free_prefix ?? 0)));
}

function openCreate(kind, parent, { cidr } = {}) {
  const url = parent ? KINDS[parent.kind].children(parent.id) : '/v1/orgs';
  openForm({
    title: parent ? `New ${KINDS[kind].label} in ${parent.name}` : `New ${KINDS[kind].label}`,
    fields: fieldsFor(kind, { parent, cidr }),
    submitLabel: 'Create',
    submit: async (values) => {
      const created = await api('POST', url, body(values));
      toast(`Created ${KINDS[kind].label} ${created.name} ${created.cidr || ''}`, false,
        created.cidr ? { ms: 8000, action: { label: 'Copy CIDR', run: () => copy(created.cidr) } } : {});
      if (parent) S.expanded.add(parent.id);
      S.selected = created.id;
      await loadTree();
      await renderDetail();
    },
  });
}

function openEdit(node, d) {
  openForm({
    title: `Edit ${KINDS[node.kind].label} ${node.name}`,
    fields: fieldsFor(node.kind, { data: d }),
    submit: async (values) => {
      const patch = body(values, d);
      if (!Object.keys(patch).length) return;
      await api('PATCH', KINDS[node.kind].url(node.id), patch, { rev: d.revision });
      toast(`Updated ${node.name}`);
      await loadTree();
      await renderDetail();
    },
  });
}

// openDelete deletes a node with nothing below it at once, with Undo in the
// toast; a node with children first asks for its name, since the whole
// subtree goes with it.
function openDelete(node, d) {
  const n = node.child_count;
  const confirmInput = h('input', { name: 'confirm', 'aria-label': `Type ${node.name} to confirm`, autocomplete: 'off', spellcheck: 'false' });
  const go = () => {
    if (n && confirmInput.value !== node.name) { confirmInput.focus(); return; }
    if (modal.open) modal.close();
    undoable(node.id, `${KINDS[node.kind].label} ${node.name}`, async () => {
      await api('DELETE', KINDS[node.kind].url(node.id) + (n ? '?recursive=true' : ''), undefined, { rev: d.revision });
      if (S.selected === node.id) S.selected = S.parentOf.get(node.id) || null;
      await loadTree();
      await renderDetail();
    });
  };
  if (!n) { go(); return; }
  openModal({
    title: `Delete ${KINDS[node.kind].label} ${node.name}`,
    body: [
      h('p', null, 'This removes ', h('b', null, `${node.name} ${d.cidr || ''}`), ' and its entire subtree (',
        h('b', { class: 'crit' }, `${n} direct child${n === 1 ? '' : 'ren'}`), '). You can undo for a few seconds'
        + (S.settings?.trash_retention_days ? `, and restore it from the Trash for ${S.settings.trash_retention_days} days.` : '.')),
      h('div', { class: 'field' }, labelFor(confirmInput, 'Type the name to confirm'), h('div', { class: 'ctl' }, confirmInput))],
    foot: [h('button', { class: 'btn', onclick: () => requestClose() }, 'Cancel'),
      h('button', { class: 'btn danger solid', onclick: go }, 'Delete subtree')],
  });
  confirmInput.addEventListener('keydown', (e) => { if (e.key === 'Enter') go(); });
  confirmInput.focus();
}

// ─── Import / export ────────────────────────────────────────────────────────

// download hands the browser a file built in the page.
function download(name, text, type) {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = h('a', { href: url, download: name, hidden: true });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// importTemplates returns a small example file per format. Names along the
// selected node's path are kept (they exist, so the import only matches
// them); below them comes an example chain down to a secondary range, plus a
// second entry next to the first new one. Stages and subnetworks use
// prefix_length, so the server picks free ranges.
function importTemplates() {
  const sel = S.selected ? pathTo(S.selected).filter((n) => n.kind !== 'secondary_range') : [];
  const bits = (n) => (n?.cidr ? Number(n.cidr.split('/')[1]) : null);
  const slug = (items, i, def) => items?.[i]?.slug || def;
  const chain = [
    { kind: 'org', name: 'eu.region.acme', fields: { display_name: 'ACME EU', hyperscaler: S.cat.hyperscalers.find((x) => x.enabled)?.slug || 'gcp', labels: { team: 'network' } } },
    { kind: 'block', name: 'core', fields: { cidr: '10.0.0.0/16', description: 'Core address space' } },
    { kind: 'stage', name: slug(S.cat.stageTypes, 0, 'prod'), fields: { prefix_length: Math.min(30, (bits(sel[1]) ?? 16) + 2) } },
    { kind: 'subnetwork', name: 'web', fields: { subnet_type: slug(S.cat.subnetTypes, 0, 'internal'), prefix_length: Math.min(30, Math.max(24, (bits(sel[2]) ?? 18) + 4)), region: 'europe-west3', labels: { tier: 'frontend' } } },
    { kind: 'secondary_range', name: 'pods', fields: { kind: 'pods', cidr: '10.100.0.0/16' } },
  ].map((c, i) => (sel[i] ? { kind: c.kind, name: sel[i].name, fields: {} } : c));
  const at = Math.max(sel.length, 1); // the sibling sits beside the first new node below an org
  const sibling = [null, { name: 'shared', fields: { cidr: '10.1.0.0/16' } },
    { name: slug(S.cat.stageTypes, 1, 'dev'), fields: { prefix_length: chain[2].fields.prefix_length ?? Math.min(30, (bits(sel[1]) ?? 16) + 2) } },
    { name: 'db', fields: { subnet_type: slug(S.cat.subnetTypes, 0, 'internal'), prefix_length: chain[3].fields.prefix_length ?? 26 } },
    { name: 'services', fields: { kind: 'services', cidr: '10.101.0.0/20' } }][at];
  sibling.kind = chain[at].kind;
  const names = chain.map((c) => c.name);

  // CSV: one row per resource.
  const cols = ['kind', 'parent', 'name', 'cidr', 'prefix_length', 'type', 'region', 'display_name', 'hyperscaler', 'description', 'labels'];
  const cell = (v) => (v == null ? '' : /[",;\n]/.test(String(v)) ? `"${String(v).replace(/"/g, '""')}"` : String(v));
  const row = (c, parent) => cols.map((k) => cell({
    kind: c.kind, parent: parent.join('/'), name: c.name, type: c.fields.subnet_type || c.fields.kind,
    labels: c.fields.labels && Object.entries(c.fields.labels).map(([a, b]) => `${a}=${b}`).join(';'),
  }[k] ?? c.fields[k])).join(',');
  const csv = [cols.join(','),
    '# One row per resource. parent is the path of names above it; leave out the columns you do not need.',
    ...chain.map((c, i) => row(c, names.slice(0, i))), row(sibling, names.slice(0, at)),
    `# To grant a role, add a "members" column and a row like: binding,${names.slice(0, 2).join('/')},roles/ipam.viewer,…,user:alice@example.com;group:netops`,
  ].join('\n') + '\n';

  // JSON and YAML: the same nested document.
  const childKey = { org: 'blocks', block: 'stages', stage: 'subnetworks', subnetwork: 'secondary_ranges' };
  const nodeOf = (c) => ({ [c.kind === 'stage' ? 'stage_type' : 'name']: c.name, ...c.fields });
  const objs = chain.map(nodeOf);
  objs.forEach((o, i) => { if (i) objs[i - 1][childKey[chain[i - 1].kind]] = [o]; });
  objs[at - 1][childKey[chain[at - 1].kind]].push(nodeOf(sibling));
  const doc = { version: 1, orgs: [objs[0]] };

  const scalar = (v) => (typeof v === 'string' && (/^[\s\-?:,[\]{}#&*!|>'"%@`]|: | #|^$/.test(v) || /^(true|false|null|yes|no|~|[\d.]+)$/i.test(v)) ? JSON.stringify(v) : String(v));
  const yaml = (v, ind) => (Array.isArray(v)
    ? v.map((x) => `${ind}- ${yaml(x, ind + '  ').trimStart()}`).join('\n')
    : Object.entries(v).map(([k, x]) => (k === 'labels'
      ? `${ind}${k}: {${Object.entries(x).map(([a, b]) => `${a}: ${scalar(b)}`).join(', ')}}`
      : x && typeof x === 'object' ? `${ind}${k}:\n${yaml(x, ind + '  ')}` : `${ind}${k}: ${scalar(x)}`)).join('\n'));
  return {
    csv,
    json: JSON.stringify(doc, null, 2) + '\n',
    yaml: `# cloudipam import. Existing resources are matched by name; nothing is deleted.
# Stages and subnetworks may give prefix_length instead of cidr: the server picks a free range.
# To grant roles, add an "iam" list to an org, block, stage or subnetwork:
#   iam:
#     - role: roles/ipam.viewer
#       members: [user:alice@example.com, group:netops]
${yaml(doc, '')}
`,
  };
}

const IMPORT_ACTIONS = {
  create: ['new', 'ok'], update: ['update', 'info'], unchanged: ['unchanged', 'muted'],
  skip: ['skipped', 'warn'], ignored: ['ignored', 'muted'], error: ['error', 'crit'],
};
const IMPORT_TYPES = { yaml: 'application/yaml', json: 'application/json', csv: 'text/csv' };
const IMPORT_MAX = 20 << 20;

// openImport is a side panel: choose a file, see a dry run of every item,
// then import. Changing an option runs the dry run again.
function openImport() {
  const st = { text: null, name: '', update: false, iam: false, result: null, show: 'all', seq: 0 };
  const err = h('div');
  const preview = h('div', { class: 'imp-preview' });
  const fileInput = h('input', { name: 'import-file', type: 'file', accept: '.yaml,.yml,.json,.csv', hidden: true });
  const fileLine = h('div', { class: 'ctl' });
  const go = h('button', { class: 'btn primary', disabled: true, onclick: () => run(false) }, 'Import');

  const load = async (file) => {
    if (!file) return;
    if (file.size > IMPORT_MAX) { err.replaceChildren(h('div', { class: 'problem' }, `${file.name} is larger than 20 MB.`)); return; }
    st.text = await file.text();
    st.name = file.name;
    run(true);
  };
  fileInput.addEventListener('change', () => load(fileInput.files[0]));
  const drop = h('div', {
    class: 'drop', tabIndex: 0, role: 'button', 'aria-label': 'Choose a file to import',
    onclick: () => fileInput.click(),
    onkeydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); fileInput.click(); } },
    ondragover: (e) => { e.preventDefault(); drop.classList.add('over'); },
    ondragleave: () => drop.classList.remove('over'),
    ondrop: (e) => { e.preventDefault(); drop.classList.remove('over'); load(e.dataTransfer.files[0]); },
  }, h('b', null, 'Drop a file here or click to choose'), h('span', { class: 'faint' }, 'YAML, JSON or CSV · up to 20 MB'));
  const paste = h('textarea', { name: 'paste', 'aria-label': 'Paste file contents', class: 'mono', placeholder: 'version: 1\norgs:\n  - name: …', spellcheck: 'false', rows: 6 });
  const pasteBox = h('details', { class: 'paste' }, h('summary', null, 'or paste the content'), paste,
    h('button', { class: 'btn small', type: 'button', onclick: () => { st.text = paste.value; st.name = ''; run(true); } }, 'Check'));
  const paintFile = () => fileLine.replaceChildren(...(st.text == null ? [drop, pasteBox] : [h('div', { class: 'line' },
    h('span', { class: 'file-chip' }, st.name || 'pasted text', st.result ? h('span', { class: 'faint' }, ` · ${st.result.format.toUpperCase()} · ${st.result.items.length} item${st.result.items.length === 1 ? '' : 's'}`) : null),
    h('button', { class: 'btn small', type: 'button', onclick: () => { st.text = null; st.result = null; fileInput.value = ''; paint(); } }, 'Choose another'))]));

  const existingHelp = h('div', { class: 'help' });
  const seg = h('div', { class: 'seg-toggle', role: 'group', 'aria-label': 'Existing resources' }, ['skip', 'update'].map((m) => h('button', {
    type: 'button', dataset: { mode: m }, onclick: () => { st.update = m === 'update'; paintOptions(); if (st.text != null) run(true); },
  }, m === 'skip' ? 'Skip' : 'Update')));
  const iamBox = h('input', { name: 'iam', type: 'checkbox', onchange: () => { st.iam = iamBox.checked; if (st.text != null) run(true); } });
  const paintOptions = () => {
    seg.querySelectorAll('button').forEach((b) => b.classList.toggle('on', (b.dataset.mode === 'update') === st.update));
    existingHelp.textContent = st.update
      ? 'Resources that already exist get the fields the file sets. Fields the file leaves out stay as they are.'
      : 'Resources that already exist are left as they are; the preview shows where the file differs.';
  };

  const tpl = (f) => h('a', { href: '#', onclick: (e) => { e.preventDefault(); download(`cloudipam-template.${f}`, importTemplates()[f], IMPORT_TYPES[f]); } }, f.toUpperCase());
  const where = S.selected ? pathTo(S.selected).filter((n) => n.kind !== 'secondary_range').map((n) => n.name).join(' / ') : '';

  const run = async (dryRun) => {
    const seq = ++st.seq;
    err.replaceChildren();
    go.disabled = true;
    if (dryRun) { st.result = null; preview.replaceChildren(h('div', { class: 'faint' }, 'Checking…')); }
    const q = new URLSearchParams({ dry_run: dryRun, on_existing: st.update ? 'update' : 'skip', include_iam: st.iam });
    if (st.name) q.set('filename', st.name);
    let res;
    try {
      res = await api('POST', `/v1/import?${q}`, st.text, { raw: 'text/plain; charset=utf-8' });
    } catch (e) {
      if (seq !== st.seq) return;
      if (!e.problem?.items) { st.result = null; preview.replaceChildren(); err.replaceChildren(problemBox(e)); paintFile(); return; }
      res = e.problem; // 422: the import found errors (things changed since the dry run)
    }
    if (res.total) { // a big file runs in the background; follow it
      try { res = await followImport(res, dryRun, () => seq === st.seq); } catch (e) {
        if (seq === st.seq) { preview.replaceChildren(); err.replaceChildren(problemBox(e)); paintFile(); }
        return;
      }
      if (!res) return;
    }
    if (seq !== st.seq) return;
    st.result = res;
    if (res.applied) { done(res); return; }
    paint();
  };

  // followImport shows the progress of a background import and returns its report.
  const followImport = async (job, dryRun, wanted) => {
    const bar = h('progress', { max: job.total, value: job.done, 'aria-label': 'Import progress' });
    const text = h('div', { class: 'faint' });
    if (wanted()) preview.replaceChildren(h('div', { class: 'imp-job', role: 'status' }, bar, text));
    for (let failures = 0; job.status === 'running';) {
      bar.value = job.done;
      text.textContent = `${dryRun ? 'Checking' : 'Importing'} ${job.done.toLocaleString()} of ${job.total.toLocaleString()} resources. ${dryRun ? 'Nothing is written.' : 'It continues when you close this panel.'}`;
      await new Promise((r) => setTimeout(r, 2000));
      if (!wanted() || !preview.isConnected) return null; // the panel is closed or checks another file
      try { job = await api('GET', `/v1/import/${job.id}`); failures = 0; } catch (e) { if (++failures === 5) throw e; }
    }
    if (!job.result) throw new Error(job.error);
    return job.result;
  };

  const done = async (res) => {
    const n = (res.summary.create || 0) + (res.summary.update || 0);
    modal.querySelector('.m-foot')?.replaceChildren(
      h('button', { class: 'btn', onclick: () => { modal.close(); Object.assign(S.act, { request_id: res.request_id, resource: null, kind: '', action: '', actor: '', q: '', since: 'all' }); setView('activity'); } }, 'Show in Activity'),
      h('button', { class: 'btn primary', onclick: () => requestClose() }, 'Close'));
    modal.querySelector('.m-body').replaceChildren(h('div', { class: 'imp-done' },
      h('div', { class: 'big ok' }, '✓'),
      h('h3', null, n ? `Imported ${n} change${n === 1 ? '' : 's'}` : 'Nothing to import'),
      summaryChips(res.summary)));
    await loadTree();
    // Open the tree down to everything the import created, and show the first one.
    const created = res.items.filter((it) => it.action === 'create' && it.kind !== 'binding' && S.byId.has(it.id));
    for (const it of created) for (let p = S.parentOf.get(it.id); p; p = S.parentOf.get(p)) S.expanded.add(p);
    if (created.length) select(created[0].id, { url: 'replace' });
    else { renderTree(); renderDetail(); }
  };

  const summaryChips = (sum) => h('div', { class: 'imp-sum' }, Object.keys(IMPORT_ACTIONS).filter((a) => sum[a]).map((a) =>
    h('span', { class: `badge ${IMPORT_ACTIONS[a][1]}` }, `${sum[a]} ${IMPORT_ACTIONS[a][0]}`)));

  const itemRow = (it) => {
    const [label, cls] = IMPORT_ACTIONS[it.action];
    const parts = it.path.split('/');
    const name = it.kind === 'binding' ? it.role : parts.pop();
    const parent = (it.kind === 'binding' ? parts : parts).join(' / ');
    const e = it.error;
    const detail = [
      it.cidr ? h('span', { class: 'mono' }, it.cidr) : null,
      it.changes?.length ? h('div', { class: 'faint' }, it.kind === 'binding' ? `adds ${it.changes.join(', ')}` : `${it.action === 'update' ? 'changes' : 'differs in'} ${it.changes.join(', ')}`) : null,
      it.action === 'ignored' ? h('div', { class: 'faint' }, 'turn on "Apply IAM bindings" to grant it') : null,
      e ? h('div', { class: 'crit' }, h('span', { class: 'code' }, e.code), ' ', e.detail,
        [...(e.errors || []).map((f) => `${f.field}: ${f.message}`), ...(e.conflicts || []).map((c) => `overlaps ${c.kind.replace('_', ' ')} ${c.name} ${c.cidr}`)]
          .map((x) => h('div', { class: 'dim' }, x))) : null];
    return h('tr', { class: `imp-${it.action}` },
      h('td', { class: 'r faint mono' }, it.line),
      h('td', null, it.kind === 'binding' ? h('span', { class: 'kind', 'data-tip': 'IAM binding' }, 'IAM') : h('span', { class: `kind k-${it.kind}`, 'data-tip': KINDS[it.kind].label }, KINDS[it.kind].badge)),
      h('td', { class: 'path' }, parent ? h('span', { class: 'faint' }, `${parent} / `) : null, h('b', null, name)),
      h('td', null, h('span', { class: `badge ${cls}` }, label)),
      h('td', null, detail));
  };

  const paint = () => {
    paintFile();
    const res = st.result;
    if (!res) { preview.replaceChildren(); go.disabled = true; go.textContent = 'Import'; return; }
    const errors = res.summary.error || 0;
    const changes = (res.summary.create || 0) + (res.summary.update || 0);
    const shown = res.items.filter((it) => st.show === 'all' || (st.show === 'errors' ? it.action === 'error' : !['unchanged', 'ignored'].includes(it.action)));
    const LIMIT = 500;
    preview.replaceChildren(
      h('div', { class: 'imp-head' }, h('h2', null, 'Preview'), summaryChips(res.summary),
        h('div', { class: 'seg-toggle' }, [['all', 'All'], ['changes', 'Changes'], ['errors', 'Errors']].map(([k, l]) =>
          h('button', { type: 'button', class: st.show === k ? 'on' : '', onclick: () => { st.show = k; paint(); } }, l)))),
      errors ? h('div', { class: 'problem' }, `${errors} item${errors === 1 ? '' : 's'} cannot be imported. Fix the file and choose it again; nothing has been written.`)
        : changes ? h('div', { class: 'notice' }, 'This is a dry run: nothing has been written yet. Import applies all of it, or nothing if anything changed meanwhile.')
          : h('div', { class: 'notice' }, 'Everything in the file is already there. There is nothing to import.'),
      shown.length ? h('table', { class: 'plain imp-table' },
        h('thead', null, h('tr', null, h('th', { class: 'r' }, 'Line'), h('th', null, ''), h('th', null, 'Resource'), h('th', null, 'Action'), h('th', null, 'Details'))),
        h('tbody', null, shown.slice(0, LIMIT).map(itemRow))) : h('div', { class: 'faint' }, 'No items match.'),
      shown.length > LIMIT ? h('div', { class: 'faint' }, `… and ${shown.length - LIMIT} more`) : '');
    go.disabled = errors > 0 || changes === 0;
    go.textContent = changes ? `Import ${changes} change${changes === 1 ? '' : 's'}` : 'Import';
  };

  openModal({
    side: true,
    title: 'Import',
    // A loaded file with changes is work in progress; "save" imports it.
    guard: { dirty: () => st.text != null && !go.disabled, save: () => go.click(), saveLabel: 'Import' },
    body: [err,
      h('p', { class: 'dim' }, 'Create resources from a YAML, JSON or CSV file. Existing resources are matched by their path of names, and nothing is ever deleted. You see every change before anything is written.'),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'File'), fileLine, fileInput),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'Existing resources'), h('div', { class: 'ctl' }, seg, existingHelp)),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'IAM bindings'), h('div', { class: 'ctl' },
        h('label', { class: 'check' }, iamBox, 'Apply bindings from the file'),
        h('div', { class: 'help' }, 'Off: bindings in the file are shown but ignored. On: their members are added to the role; nobody loses access.'))),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'Templates'), h('div', { class: 'ctl' },
        h('div', { class: 'line tpl' }, tpl('csv'), tpl('json'), tpl('yaml')),
        h('div', { class: 'help' }, where ? `Examples start at ${where}, the selected node.` : 'Example files to fill in.', ' ',
          h('a', { href: '#', onclick: (e) => { e.preventDefault(); openExport(null); } }, 'Export everything'), ' gives a file in the same format.'))),
      preview],
    foot: [h('span', { class: 'hint' }, 'Nothing is written until you import'), h('button', { class: 'btn', onclick: () => requestClose() }, 'Cancel'), go],
  });
  paintOptions();
  paint();
  drop.focus();
}

const EXPORT_FORMATS = {
  yaml: 'Nested, easy to read and edit by hand.',
  json: 'Nested, for scripts and other tools.',
  csv: 'One row per resource, for spreadsheets.',
};

// openExport downloads a node's subtree (or everything) in the import format.
function openExport(node) {
  const res = node ? { kind: node.kind, id: node.id } : { kind: 'root' };
  const label = node ? `${KINDS[node.kind].label} ${node.name}` : 'everything';
  let format = store.get('ipam.export.format') || 'yaml';
  if (!EXPORT_FORMATS[format]) format = 'yaml';
  const err = h('div');
  const help = h('div', { class: 'help' });
  const seg = h('div', { class: 'seg-toggle', role: 'group', 'aria-label': 'Format' }, Object.keys(EXPORT_FORMATS).map((f) => h('button', {
    type: 'button', dataset: { f }, onclick: () => { format = f; paint(); },
  }, f.toUpperCase())));
  const paint = () => {
    seg.querySelectorAll('button').forEach((b) => b.classList.toggle('on', b.dataset.f === format));
    help.textContent = EXPORT_FORMATS[format];
  };
  // Bindings are exported where the caller may read the policy; offer them when that holds here.
  const canIam = node ? can('ipam.iam.getPolicy') : (S.me?.is_super_admin || S.rootPerms.has('ipam.iam.getPolicy'));
  const iamBox = h('input', { name: 'iam', type: 'checkbox' });
  const go = h('button', {
    class: 'btn primary', onclick: async () => {
      const q = new URLSearchParams({ resource_kind: res.kind, format, include_iam: iamBox.checked });
      if (res.id) q.set('resource_id', res.id);
      go.disabled = true;
      try {
        const r = await fetch(`/v1/export?${q}`);
        const text = await r.text();
        if (!r.ok) throw new ApiError((() => { try { return JSON.parse(text); } catch { return { detail: text }; } })(), r.status);
        const name = /filename="([^"]+)"/.exec(r.headers.get('Content-Disposition') || '')?.[1] || `cloudipam.${format}`;
        store.set('ipam.export.format', format);
        download(name, text, IMPORT_TYPES[format]);
        modal.close();
        toast(`Downloaded ${name}`);
      } catch (e) {
        err.replaceChildren(problemBox(e));
      } finally {
        go.disabled = false;
      }
    },
  }, 'Download');
  openModal({
    side: true,
    title: `Export ${label}`,
    body: [err,
      h('p', { class: 'dim' }, !node ? 'The file holds every org you can see, with everything below it.'
        : node.kind === 'org' ? 'The file holds this org and everything below it that you can see.'
          : `The file holds this ${KINDS[node.kind].label}, everything below it that you can see, and its parents (without their other children), so it imports into the same place again.`),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'Format'), h('div', { class: 'ctl' }, seg, help)),
      canIam ? h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'IAM bindings'), h('div', { class: 'ctl' },
        h('label', { class: 'check' }, iamBox, 'Include bindings'),
        h('div', { class: 'help' }, `Adds the roles granted on ${node ? `this ${KINDS[node.kind].label} and everything below it` : 'every resource'}, with users by email and groups by name. Bindings on parents are left out.`))) : null],
    foot: [h('button', { class: 'btn', onclick: () => requestClose() }, 'Cancel'), go],
  });
  paint();
  go.focus();
}

// ─── Command palette (lookup) ───────────────────────────────────────────────

// looksLikeIP is true only for a whole address or prefix, so a half-typed
// "10.0" stays a name search instead of a lookup the server rejects.
const looksLikeIP = (q) => /^\d{1,3}(\.\d{1,3}){3}(\/\d{1,2})?$/.test(q)
  || (/^[0-9a-f:.]+(\/\d{1,3})?$/i.test(q) && (q.includes('::') || q.split(':').length === 8) && /\d/.test(q));

function openPalette() {
  const input = h('input', { name: 'palette-query', 'aria-label': 'Search', placeholder: 'Search an IP (10.0.4.17), a CIDR or a name', autocomplete: 'off', spellcheck: 'false' });
  const list = h('div', { class: 'pal-list' });
  let items = [];
  let active = 0;
  let empty = 'No matches'; // what an empty result means, set by the last search

  const paint = () => {
    list.replaceChildren();
    let section = null;
    items.forEach((it, i) => {
      if (it.section !== section) { section = it.section; list.append(h('div', { class: 'pal-section' }, section)); }
      list.append(h('div', { class: 'pal-item' + (i === active ? ' active' : ''), onclick: () => choose(i), onmousemove: () => { active = i; paintActive(); } },
        h('span', { class: `kind k-${it.kind}` }, KINDS[it.kind].badge), h('span', null, it.label), h('span', { class: 'path' }, it.path)));
    });
    if (!items.length && input.value.trim()) list.append(h('div', { class: 'pal-empty' }, empty));
  };
  const paintActive = () => list.querySelectorAll('.pal-item').forEach((el, i) => el.classList.toggle('active', i === active));
  const choose = (i) => { const it = items[i]; if (!it) return; modal.close(); loadPathTo(it.chain).then(() => { select(it.id, { focusTree: true }); document.body.classList.add('show-detail'); }).catch((e) => toast(e.message, true)); };

  const search = debounce(async () => {
    const q = input.value.trim();
    let found = [];
    let why = 'No org, block, stage or subnetwork you can see has this name or CIDR.';
    if (looksLikeIP(q)) why = `${q} is not inside any block you can see: it is free, or in a block you have no access to.`;
    if (q) {
      const results = (section, matches) => matches.map(({ path }) => {
        const last = path[path.length - 1];
        return { section, id: last.id, kind: last.kind, chain: path, label: `${last.name} ${last.cidr || ''}`, path: path.slice(0, -1).map((x) => x.name).join(' / ') };
      });
      try {
        const [at, named] = await Promise.all([
          looksLikeIP(q) ? api('GET', `/v1/lookup?q=${encodeURIComponent(q)}`) : null,
          api('GET', `/v1/search?limit=30&q=${encodeURIComponent(q)}`)]);
        found = [...(at ? results(`Contains ${at.query}`, at.matches) : []),
          ...results(named.truncated ? 'Names (first 30, type more to narrow down)' : 'Names', named.matches)];
      } catch (e) {
        why = `The search failed: ${e.message}`;
      }
    }
    if (input.value.trim() !== q) return;
    empty = why;
    items = found;
    active = 0;
    paint();
  }, 120);

  input.addEventListener('input', search);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown' || (e.ctrlKey && e.key === 'n')) { e.preventDefault(); active = Math.min(items.length - 1, active + 1); paintActive(); }
    if (e.key === 'ArrowUp' || (e.ctrlKey && e.key === 'p')) { e.preventDefault(); active = Math.max(0, active - 1); paintActive(); }
    if (e.key === 'Enter') { e.preventDefault(); choose(active); }
  });
  openModal({ title: 'Search', body: h('div', { class: 'pal' }, input, list), wide: true });
  modal.querySelector('.m-body').style.padding = '0';
  input.focus();
}

// ─── Alerts, health, help ───────────────────────────────────────────────────

const ALERT_PAGE = 50;
let alerts = { items: [], total: 0, critical: 0 }; // the first page, and the counts of all

// alertPage loads one page of the alerts, critical ones first.
async function alertPage(offset = 0, silenced = 'exclude') {
  const out = {};
  out.items = await api('GET', `/v1/alerts?silenced=${silenced}&limit=${ALERT_PAGE}&offset=${offset}`, undefined, {
    onHeaders: (hd) => { out.total = Number(hd.get('X-Total-Count')); out.critical = Number(hd.get('X-Critical-Count')); },
  });
  return out;
}

// The pill is painted from the last known counts at once, so a reload does not show an empty circle until the poll answers.
function paintAlerts(crit, n) {
  const pill = $('#alerts-pill'); // the bell; topbar.js paints the same before app.js runs
  pill.className = 'bell' + (crit ? ' crit' : n ? ' warn' : '');
  $('.bell-n', pill).textContent = String(n);
  $('.bell-n', pill).hidden = !n;
  pill.setAttribute('aria-label', n ? `${n} alert${n > 1 ? 's' : ''}` : 'No alerts');
  pill.dataset.tip = n
    ? `${crit} critical, ${n - crit} warning: blocks or stages over their threshold, or networks that overlap. Click for the list.`
    : 'No active alerts: nothing you can see is over its threshold or overlaps.';
  if (n) pill.dataset.tip += ' Silenced alerts are not counted.';
}

async function pollAlerts() {
  try {
    alerts = await alertPage();
    paintAlerts(alerts.critical, alerts.total);
    store.set('ipam.alerts', `${alerts.critical},${alerts.total}`);
  } catch { /* health dot shows the outage */ }
}

// The status bar shows whether this server is ready (database reachable, migrations
// applied); phones, without a status bar, mark the avatar when it is not. It says
// nothing about capacity: that is what the alerts bell is for.
async function pollHealth() {
  const btn = $('#health');
  const dot = $('.dot', btn);
  let body = null, ok = false;
  try {
    const r = await fetch('/readyz');
    ok = r.ok;
    body = await r.json().catch(() => null);
  } catch { /* unreachable */ }
  S.health = { ok, body, at: new Date() };
  dot.className = 'dot ' + (ok ? 'ok' : 'down');
  $('.health-t', btn).textContent = !body ? 'Server unreachable' : ok ? 'Server OK' : 'Server not ready';
  document.documentElement.classList.toggle('server-down', !ok);
  const checks = Object.entries(body?.checks || {});
  const detail = checks.map(([name, c]) => `${name} ${c.status === 'ok' ? `ok (${Math.round(c.latency_ms)} ms)` : `down: ${c.error || 'failed'}`}`).join(', ');
  btn.dataset.tip = !body ? 'Server unreachable. Click for details.'
    : `${ok ? 'Server ready' : 'Server not ready'}: ${detail}. This is the server's health, not your alerts. Click for details.`;
}

async function openSystemStatus() {
  const [, st] = await Promise.all([pollHealth(), api('GET', '/v1/status').catch((e) => e)]);
  const hs = S.health;
  const checks = Object.entries(hs.body?.checks || {});
  const body = h('div', { class: 'sys' },
    h('p', { class: 'dim' }, 'The status at the bottom left shows whether this server can serve requests (on a phone, a red dot on your avatar says it cannot). Alerts about your address space are on the bell in the top bar.'),
    h('h2', null, 'Server', h('span', { class: hs.ok ? 'ok' : 'crit' }, hs.body ? (hs.ok ? 'ready' : 'not ready') : 'unreachable')),
    checks.length ? h('table', { class: 'plain' },
      h('thead', null, h('tr', null, ['Check', 'Status', 'Latency', ''].map((t) => h('th', null, t)))),
      h('tbody', null, checks.map(([name, c]) => h('tr', null,
        h('td', null, { database: 'Database reachable', migrations: 'Schema migrations applied' }[name] || name),
        h('td', { class: c.status === 'ok' ? 'ok' : 'crit' }, c.status),
        h('td', { class: 'mono' }, `${c.latency_ms.toFixed(1)} ms`),
        h('td', { class: 'crit wrap' }, c.error || ''))))) : null,
    h('dl', { class: 'kv' },
      h('dt', null, 'Version'), h('dd', { class: 'mono' }, hs.body?.version || '—'),
      h('dt', null, 'Checked'), h('dd', null, hs.at.toLocaleTimeString())),
    h('h2', null, 'Capacity evaluation'),
    st instanceof Error ? h('div', { class: 'faint' }, st.message) : st.evaluation ? evaluationView(st.evaluation) : h('div', { class: 'faint' }, 'Not reported by this server.'),
    h('h2', null, 'Alerts'),
    h('p', null, alerts.total ? `${plural(alerts.total, 'active alert')} you can see. ` : 'No active alerts you can see. ',
      alerts.total ? h('button', { class: 'btn small', onclick: openAlerts }, 'Show them') : null));
  openModal({ title: 'System status', wide: true, body });
}

function evaluationView(ev) {
  return h('div', { id: 'sys-eval' }, h('dl', { class: 'kv' },
    h('dt', null, 'State'), h('dd', { class: ev.state === 'ok' ? 'ok' : ev.state === 'stale' ? 'warn' : 'crit' }, ev.state),
    h('dt', null, 'Last run'), h('dd', null, ev.evaluated_at ? `${ago(ev.evaluated_at)} (${new Date(ev.evaluated_at).toLocaleTimeString()})` : 'not yet'),
    h('dt', null, 'Interval'), h('dd', null, `every ${ev.interval_seconds}s`),
    h('dt', null, 'Replica'), h('dd', { class: 'mono' }, ev.replica_name ? `${ev.replica_name} (${ev.replica})` : ev.replica || '—'),
    ev.last_error ? [h('dt', null, 'Last error'), h('dd', { class: 'crit' }, ev.last_error)] : null),
  h('p', { class: 'faint' }, 'Every interval one replica recomputes utilization and overlaps; the alerts and the dashboard come from that result.'));
}

const ALERT_NAMES = { IpamCapacityCritical: 'Capacity critical', IpamCapacityWarning: 'Capacity warning', IpamCapacityExhaustionSoon: 'Full soon', IpamCrossOrgOverlap: 'Overlap between orgs', IpamSecondaryRangeOverlap: 'Overlap in a block' };

async function openAlerts() {
  const none = { items: [], total: 0 };
  const quiet = await alertPage(0, 'only').catch(() => none);
  const silence = !!S.me?.can_silence_alerts;
  const link = (id, text) => (S.byId.has(id)
    ? h('a', { href: '#', onclick: (e) => { e.preventDefault(); modal.close(); select(id); document.body.classList.add('show-detail'); } }, text) : text);
  // An overlap names many networks; the first ones are in the summary, all are one click away.
  const summary = (a) => (a.nodes ? [a.annotations.summary,
    h('details', { class: 'alert-nodes' }, h('summary', null, a.nodes_total === 1 ? '1 network you can see' : `${a.nodes_total} networks`),
      h('ul', null, a.nodes.map((n) => h('li', null, link(n.id, `${n.org} / ${n.name}`), ' ', h('span', { class: 'faint mono' }, n.cidr))),
        a.nodes_total > a.nodes.length ? h('li', { class: 'faint' }, `and ${a.nodes_total - a.nodes.length} more`) : null))]
    : link(a.target?.node, a.annotations.summary));
  const name = (a) => ALERT_NAMES[a.labels.alertname] || a.labels.alertname;
  const row = (a) => h('tr', null,
    h('td', { class: a.labels.severity === 'critical' ? 'crit' : 'warn' }, a.labels.severity),
    h('td', { title: a.labels.alertname }, name(a)),
    h('td', { class: 'dim wrap' }, summary(a),
      a.labels.level === 'block' ? h('div', { class: 'faint' }, 'Carved into stages: little or no room for another stage. What subnetworks use is on the block page.') : null),
    h('td', { class: 'faint' }, ago(a.startsAt)),
    silence && a.target ? h('td', { class: 'r' }, h('button', { class: 'btn small', 'data-tip': 'Hide this alert on purpose, with a reason and an end date. It comes back when the silence ends or is turned off.', onclick: () => openSilence(a) }, 'Silence')) : null);
  const quietRow = (a) => h('li', null, h('span', { class: 'faint' }, name(a)), ' ', h('span', { class: 'dim' }, summary(a)));
  // paged fills list with the first page and returns a button that adds the next one.
  const paged = (list, first, render, silenced) => {
    let shown = first.items.length;
    list.append(...first.items.map(render));
    const more = h('button', { class: 'btn small more', type: 'button', hidden: shown >= first.total, onclick: async () => {
      more.disabled = true;
      try {
        const next = await alertPage(shown, silenced);
        list.append(...next.items.map(render));
        shown += next.items.length;
        more.hidden = !next.items.length || shown >= next.total;
        label(next.total);
      } catch (e) { toast(e.message, true); }
      more.disabled = false;
    } });
    const label = (total) => { more.textContent = `Show more (${shown} of ${total})`; };
    label(first.total);
    return more;
  };
  const rows = h('tbody');
  const more = paged(rows, alerts, row, 'exclude');
  const quietList = h('ul', { class: 'silenced-list' });
  const moreQuiet = paged(quietList, quiet, quietRow, 'only');
  openModal({
    title: `Alerts (${alerts.total})`,
    wide: true,
    body: h('div', null, alerts.total ? [cards(h('table', null,
      h('thead', null, h('tr', null, h('th', null, 'Severity'), h('th', null, 'Alert'), h('th', null, 'Summary'), h('th', null, 'Since'), silence ? h('th') : null)),
      rows), 'alerts'), more]
      : h('div', { class: 'empty' }, 'No active alerts.'),
    quiet.total ? h('details', { class: 'silenced' },
      h('summary', null, `Silenced (${quiet.total})`), quietList, moreQuiet,
      silence ? h('button', { class: 'btn small', onclick: () => { modal.close(); navigate('/admin/alert-silences'); } }, 'Manage silences') : null) : null),
  });
}

// ─── Alert silences ─────────────────────────────────────────────────────────

const SILENCE_STATE = { active: ['active', 'ok'], disabled: ['off', 'faint'], expired: ['expired', 'warn'] };
const fmtDay = (ts) => new Date(ts).toLocaleDateString();

// silenceFields is the reason and the duration; the UI suggests 30 days.
function silenceFields(x) {
  const keep = x?.expires_at && x.state !== 'expired';
  return [
    { key: 'reason', label: 'Reason', type: 'textarea', required: true, value: x?.reason, placeholder: 'Why this alert is accepted, e.g. full on purpose until the migration' },
    { key: 'for', label: 'Silence for', type: 'select', value: keep ? 'keep' : x && !x.expires_at ? 'none' : '30', options: [
      ...(keep ? [{ value: 'keep', label: `until ${fmtDay(x.expires_at)} (unchanged)` }] : []),
      { value: '1', label: '1 day' }, { value: '7', label: '7 days' }, { value: '30', label: '30 days' },
      { value: 'none', label: 'no end date (until turned off)' }, { value: 'date', label: 'until the date below' }] },
    { key: 'until', label: 'End date', type: 'date', help: 'used with "until the date below"; the silence ends at the end of that day' },
  ];
}

// silenceEnd turns the form into expires_at: undefined keeps it, null is no end date.
function silenceEnd(v) {
  if (v.for === 'keep') return undefined;
  if (v.for === 'none') return null;
  if (v.for === 'date') {
    if (!v.until) throw new Error('Pick an end date, or another duration.');
    return new Date(`${v.until}T23:59:59`).toISOString();
  }
  return new Date(Date.now() + Number(v.for) * 864e5).toISOString();
}

function openSilence(a) {
  openForm({
    title: `Silence ${ALERT_NAMES[a.labels.alertname] || a.labels.alertname}`, submitLabel: 'Silence',
    fields: [
      // With more than two networks a silence covers the overlaps of one of them.
      ...(a.nodes?.length > 1 && !a.target.other_node && !a.target.cidr ? [{ key: 'node', label: 'Block', type: 'select', value: a.target.node,
        options: a.nodes.map((n) => ({ value: n.id, label: `${n.org} / ${n.name}` })),
        help: 'Hides every overlap of this block. The alert goes away once no overlap is left. To accept a range that many orgs use, add it to "Accepted overlaps" in the global settings.' }] : []),
      ...silenceFields()],
    submit: async (v) => {
      const body = { alertname: a.labels.alertname, ...a.target, ...(v.node ? { node: v.node } : {}), reason: v.reason.trim() };
      const end = silenceEnd(v);
      if (end) body.expires_at = end;
      await api('POST', '/v1/alert-silences', body);
      toast('Silenced. The alert leaves the list at the next evaluation.');
    },
  });
}

function openSilenceEdit(x, done) {
  openForm({
    title: `Edit silence of ${ALERT_NAMES[x.alertname] || x.alertname}`, fields: silenceFields(x),
    submit: async (v) => {
      const body = { reason: v.reason.trim() };
      const end = silenceEnd(v);
      if (end !== undefined) body.expires_at = end;
      if (x.state === 'expired') body.enabled = true; // a new end date is how an expired silence comes back
      await api('PATCH', `/v1/alert-silences/${x.id}`, body, { rev: x.revision });
      toast('Silence saved');
      await done();
    },
  });
}

// silenceSwitch turns a silence on and off; an expired one needs a new end date first.
function silenceSwitch(x, done) {
  const el = h('input', { type: 'checkbox', role: 'switch', checked: x.state === 'active', 'aria-label': `Silence of ${ALERT_NAMES[x.alertname] || x.alertname} on ${x.node_name}`,
    onchange: async () => {
      if (x.state === 'expired' && el.checked) { el.checked = false; openSilenceEdit(x, done); return; }
      el.disabled = true;
      try {
        await api('PATCH', `/v1/alert-silences/${x.id}`, { enabled: el.checked }, { rev: x.revision });
        toast(el.checked ? 'Silence on: the alert is hidden at the next evaluation' : 'Silence off: the alert comes back at the next evaluation');
        await done();
      } catch (e) { el.checked = !el.checked; el.disabled = false; toast(e.message, true); }
    } });
  return h('label', { class: 'check switch', 'data-tip': x.state === 'expired' ? 'Expired: turning it on asks for a new end date.' : null }, el, 'on');
}

const silenceNode = (x) => [`${x.org} / ${x.node_name}`, x.alertname === 'IpamCrossOrgOverlap'
  ? h('div', { class: 'faint' }, x.other_org ? `with ${x.other_org}${x.other_node_name ? ` / ${x.other_node_name}` : ''}` : 'with every other org') : x.cidr ? h('div', { class: 'faint mono' }, x.cidr) : null];

const silenceUntil = (x) => (x.expires_at ? `${x.state === 'expired' ? 'ended' : 'until'} ${fmtDay(x.expires_at)}` : 'no end date');

const silenceFilter = { state: '', org: '' };

async function renderSilences(el) {
  const { items } = await api('GET', '/v1/alert-silences');
  const reload = () => renderSilences(el).catch((e) => el.replaceChildren(problemBox(e)));
  const orgs = [...new Set(items.map((x) => x.org))].sort();
  const shown = items.filter((x) => (!silenceFilter.state || x.state === silenceFilter.state) && (!silenceFilter.org || x.org === silenceFilter.org));
  const pick = (key, label, options) => {
    const sel = h('select', { 'aria-label': label, onchange: () => { silenceFilter[key] = sel.value; reload(); } },
      h('option', { value: '' }, `${label}: all`), options.map(([v, t]) => h('option', { value: v, selected: v === silenceFilter[key] }, t)));
    return sel;
  };
  const rows = shown.map((x) => h('tr', null,
    h('td', null, ALERT_NAMES[x.alertname] || x.alertname),
    h('td', { class: 'wrap' }, ...silenceNode(x)),
    h('td', { class: 'dim wrap' }, x.reason),
    h('td', null, h('span', { class: SILENCE_STATE[x.state][1] }, SILENCE_STATE[x.state][0]), x.silencing ? h('div', { class: 'faint' }, 'hiding an alert now') : null),
    h('td', { class: 'dim' }, silenceUntil(x)),
    h('td', { class: 'faint wrap' }, `${ago(x.updated_at)} by ${x.updated_by}`),
    h('td', { class: 'r silence-actions' }, silenceSwitch(x, reload),
      h('button', { class: 'btn small', onclick: () => openSilenceEdit(x, reload) }, 'Edit'),
      h('button', { class: 'btn small danger', onclick: () => undoable(`silence:${x.id}`, 'the silence', async () => {
        await api('DELETE', `/v1/alert-silences/${x.id}`, undefined, { rev: x.revision });
        await reload();
      }) }, 'Delete'))));
  el.replaceChildren(
    h('div', { class: 'toolbar wrap' }, pick('state', 'State', [['active', 'active'], ['disabled', 'off'], ['expired', 'expired']]),
      orgs.length > 1 ? pick('org', 'Org', orgs.map((o) => [o, o])) : null, h('span', { class: 'grow' })),
    shown.length ? cards(h('table', null, h('thead', null, h('tr', null, ['Alert', 'Node', 'Reason', 'State', 'Ends', 'Last change', ''].map((t) => h('th', null, t)))), h('tbody', null, rows)))
      : h('div', { class: 'empty' }, items.length ? 'No silences match the filters.' : 'No silences yet. Start one from an alert: open the alerts list in the top bar and pick Silence.'));
}

function openHelp() {
  const keys = [
    [['j', 'k'], 'move down / up (also arrow keys)'],
    [['h', 'l'], 'collapse / expand, or go to parent / first child'],
    [['⏎'], 'toggle node'],
    [['+', '-'], 'expand / collapse the whole tree'],
    [['n'], 'new child of the selected node'],
    [['N'], 'new org'],
    [['I'], 'import from a YAML, JSON or CSV file'],
    [['e'], 'edit selected node'],
    [['x'], 'delete selected node'],
    [['c'], 'copy CIDR of selected node'],
    [['/'], 'search an IP, CIDR or name (also ⌘K)'],
    [['f'], 'filter the tree'],
    [['g', 't'], 'go to tree'],
    [['g', 's'], 'go to the dashboard (capacity, alerts, recent changes)'],
    [['g', 'h'], 'go to activity (change history)'],
    [['g', 'a'], 'go to admin'],
    [['g', 'o'], 'go to the API reference (endpoints, OpenAPI schemas, downloads)'],
    [['r'], 'refresh'],
    [['t'], 'switch between light and dark'],
    [[','], 'open settings (theme, mode, density)'],
    [['esc'], 'close dialog / leave input'],
  ];
  openModal({
    title: 'Help',
    body: [
      h('h3', null, 'How addresses are organised'),
      hierarchySteps(),
      h('p', { class: 'dim' }, 'Utilization is the share of a node\'s addresses given to its children. For a block that means carved into stages: ',
        'a block at 100% has no room for another stage, even when its stages are still empty, so it shows amber and alerts as a warning, never as critical. Its page also shows how much the subnetworks use.'),
      h('p', { class: 'dim' }, 'Roles granted on a node apply to everything below it. A delete waits a few seconds, with Undo in the message.'),
      h('div', { class: 'help-keys' }, // hidden on touch screens, which have no keys
        h('h3', null, 'Keyboard shortcuts'),
        h('div', { class: 'help-grid' }, keys.map(([ks, d]) => [h('span', null, ks.map((k) => h('kbd', null, k))), h('span', { class: 'dim' }, d)]))),
      h('p', { class: 'dim' }, 'Every endpoint, with its fields and errors, is described under ',
        h('a', { href: '/api', onclick: (e) => { e.preventDefault(); modal.close(); setView('api'); } }, 'API'),
        '. The README of the project covers setup, roles, import and alerts.'),
    ],
  });
}

// ─── Admin view ─────────────────────────────────────────────────────────────

const ADMIN = {
  hyperscalers: {
    title: 'Hyperscalers', base: '/v1/hyperscalers', list: () => S.cat.hyperscalers, noun: 'hyperscaler',
    cols: [['Slug', (x) => x.slug], ['Name', (x) => x.display_name], ['Reserved IPs per subnet', (x) => x.reserved_ips_per_subnet, 'r'],
      ['Enabled', (x) => (x.enabled ? h('span', { class: 'ok' }, 'Yes') : h('span', { class: 'faint' }, 'No'))], ['Orgs', (x) => x.org_count, 'r']],
    fields: (x = {}) => [
      { key: 'slug', label: 'slug', required: true, value: x.slug, placeholder: 'hetzner' },
      { key: 'display_name', label: 'display name', required: true, value: x.display_name },
      { key: 'reserved_ips_per_subnet', label: 'reserved ips', type: 'number', value: x.reserved_ips_per_subnet ?? 0, help: 'addresses the provider reserves in every subnet' },
      { key: 'enabled', label: 'enabled', type: 'checkbox', value: x.enabled ?? true },
      { key: 'description', label: 'description', type: 'textarea', value: x.description },
    ],
  },
  'stage-types': {
    title: 'Stage types', base: '/v1/stage-types', list: () => S.cat.stageTypes, noun: 'stage type',
    cols: [['Slug', (x) => x.slug], ['Name', (x) => x.display_name], ['Order', (x) => x.sort_order, 'r'],
      ['Default', (x) => (x.is_default ? 'Yes' : '')], ['Used by', (x) => x.usage_count, 'r']],
    fields: catalogFields,
  },
  'subnet-types': {
    title: 'Subnet types', base: '/v1/subnet-types', list: () => S.cat.subnetTypes, noun: 'subnet type',
    cols: [['Slug', (x) => x.slug], ['Name', (x) => x.display_name], ['Order', (x) => x.sort_order, 'r'],
      ['Default', (x) => (x.is_default ? 'Yes' : '')], ['Used by', (x) => x.usage_count, 'r']],
    fields: catalogFields,
  },
};

function catalogFields(x = {}) {
  return [
    { key: 'slug', label: 'slug', required: true, value: x.slug },
    { key: 'display_name', label: 'display name', required: true, value: x.display_name },
    { key: 'sort_order', label: 'sort order', type: 'number', value: x.sort_order ?? 100 },
    { key: 'is_default', label: 'default', type: 'checkbox', value: x.is_default },
    { key: 'description', label: 'description', type: 'textarea', value: x.description },
  ];
}

// The admin view is laid out like a system settings app: categories in a
// sidebar on the left, the chosen page on the right. The ids are the URL
// segments (/admin/<id>).
const ADMIN_SECTIONS = [
  ['Catalogs', [
    { id: 'hyperscalers', label: 'Hyperscalers', icon: 'cloud', about: 'Cloud providers an org runs on, and how many addresses each one reserves in every subnet.' },
    { id: 'stage-types', label: 'Stage types', icon: 'layers', about: 'The environments a block is carved into, such as prod or dev.' },
    { id: 'subnet-types', label: 'Subnet types', icon: 'network', about: 'The kinds of subnetworks, such as inbound, outbound or internal.' },
  ]],
  ['Identity & access', [
    { id: 'users', label: 'Users', icon: 'user', about: 'Local and federated accounts, and who is a super admin.' },
    { id: 'groups', label: 'Groups', icon: 'users', about: 'Groups of users, filled by hand or from identity provider groups. Grant roles to a group instead of to each user.' },
    { id: 'service-accounts', label: 'Service accounts', icon: 'key', about: 'Identities for pipelines and automation. They cannot sign in; give them roles and API tokens instead of using a person\'s token.', keywords: 'automation ci cd terraform token bot' },
    { id: 'roles', label: 'Roles', icon: 'shield', about: 'Built-in roles and custom roles made from single permissions. A change applies to every binding of the role at once.', keywords: 'permissions custom rbac' },
    { id: 'providers', label: 'Identity providers', icon: 'key', about: 'How people sign in: local passwords, Google, Microsoft Entra ID or any OpenID Connect provider.' },
    { id: 'access', label: 'Global access', icon: 'shield', about: 'Roles granted on the root. They apply to every org and everything below it.' },
  ]],
  ['System', [
    { id: 'settings', label: 'Global settings', icon: 'sliders', about: 'Utilization thresholds, alert evaluation and how long history is kept.', keywords: 'alerts threshold warning critical retention audit history' },
    { id: 'alert-silences', label: 'Alert silences', icon: 'bell', open: true, about: 'Alerts hidden on purpose, with a reason and an end date. Turn a silence off to bring its alert back.', keywords: 'alerts silence mute acknowledge snooze' },
    { id: 'integrations', label: 'Integrations', icon: 'plug', about: 'Connect Alertmanager, Elastic and Splunk. Pick a service to configure it.', keywords: 'alertmanager elastic elasticsearch splunk hec log export siem connections' },
  ]],
];
const ADMIN_IDS = ADMIN_SECTIONS.flatMap(([, items]) => items.map((x) => x.id));
// Super admins get every section; anyone who may silence an alert gets the open ones.
const canAdmin = () => !!(S.me?.is_super_admin || S.me?.can_silence_alerts);
const adminOpen = (x) => S.me?.is_super_admin || x.open;
const adminIds = () => ADMIN_SECTIONS.flatMap(([, items]) => items.filter(adminOpen).map((x) => x.id));
const adminSection = (id) => ADMIN_SECTIONS.flatMap(([, items]) => items).find((x) => x.id === id);

function adminTile(x) {
  return h('span', { class: 'admin-ico', 'aria-hidden': 'true' }, icon(x.icon));
}

// paintAdminNav draws the sidebar, narrowed by the search field.
function paintAdminNav() {
  const q = $('#admin-search').value.trim().toLowerCase();
  const hit = (x) => !q || `${x.label} ${x.about} ${x.keywords || ''}`.toLowerCase().includes(q);
  const groups = ADMIN_SECTIONS.map(([group, items]) => [group, items.filter((x) => adminOpen(x) && hit(x))]).filter(([, items]) => items.length);
  $('#admin-nav').replaceChildren(...groups.map(([group, items]) => h('div', { class: 'admin-group' },
    h('div', { class: 'admin-group-label' }, group),
    items.map((x) => h('button', { dataset: { tab: x.id }, class: x.id === S.tab ? 'active' : '', 'aria-current': x.id === S.tab ? 'page' : null },
      adminTile(x), h('span', null, x.label))))),
  groups.length ? '' : h('div', { class: 'faint admin-none' }, 'No settings match.'));
}

function openAdminSection(id) {
  S.tab = id;
  document.body.classList.add('show-admin-page');
  openIntegration = null;
  renderAdmin();
  syncUrl();
}

function renderAdmin({ enter = false } = {}) {
  if (!enter) paintAdminNav(); // opening the view: the list waits for the section, so both show up together
  const sec = adminSection(S.tab);
  const page = h('div', { class: 'admin-page' });
  const tab = S.tab;
  const show = () => {
    if (S.tab !== tab) return; // another section was opened meanwhile
    if (enter) paintAdminNav();
    $('#admin-body').replaceChildren(
      backTo('Admin', 'show-admin-page', () => { syncUrl(); $('#admin-nav button.active')?.scrollIntoView({ block: 'nearest' }); }),
      h('header', { class: 'admin-head' }, h('div', null, h('h1', null, sec.label), h('p', { class: 'dim' }, sec.about))),
      page);
  };
  const el = page;
  // A section that needs data paints once, when it has all of it: no "Loading…" that is replaced a moment later.
  const later = (load) => load.catch((e) => el.replaceChildren(problemBox(e))).then(show);
  if (S.tab === 'settings') { el.replaceChildren(settingsView()); show(); return; }
  if (S.tab === 'integrations') return later(exportSinks().then((sinks) => el.replaceChildren(integrationsView(sinks))));
  const iamTabs = { 'alert-silences': renderSilences, users: renderUsers, groups: renderGroups, 'service-accounts': renderServiceAccounts, roles: renderRoles, providers: renderProviders, access: renderRootAccess };
  if (iamTabs[S.tab]) return later(iamTabs[S.tab](el));
  show();
  const a = ADMIN[S.tab];
  const reload = async () => { await loadCatalogs(); renderAdmin(); };
  const rows = a.list().map((x) => h('tr', null,
    a.cols.map(([, f, cls]) => h('td', { class: cls || '' }, f(x))),
    h('td', { class: 'r' },
      S.tab === 'hyperscalers' ? h('button', {
        class: 'btn small', onclick: async () => {
          try { await api('PATCH', `${a.base}/${x.slug}`, { enabled: !x.enabled }, { rev: x.revision }); await reload(); }
          catch (e) { toast(e.message, true); }
        },
      }, x.enabled ? 'Disable' : 'Enable') : null,
      h('button', { class: 'btn small', onclick: () => openForm({
        title: `Edit ${a.noun} ${x.slug}`, fields: a.fields(x),
        submit: async (v) => {
          const patch = body(v, x);
          if (Object.keys(patch).length) await api('PATCH', `${a.base}/${x.slug}`, patch, { rev: x.revision });
          await reload();
          await loadTree();
        },
      }) }, 'Edit'),
      // A catalog entry in use cannot be deleted; say why instead of failing later.
      h('button', { class: 'btn small danger', disabled: !!(x.org_count || x.usage_count),
        title: x.org_count || x.usage_count ? `In use by ${x.org_count || x.usage_count}; move those first` : null,
        onclick: () => undoable(`${a.base}/${x.slug}`, `${a.noun} ${x.slug}`, async () => {
        await api('DELETE', `${a.base}/${x.slug}`, undefined, { rev: x.revision });
        await reload();
      }) }, 'Delete'))));
  el.replaceChildren(
    h('div', { class: 'toolbar' }, h('span', { class: 'grow' }),
      h('button', { class: 'btn primary', onclick: () => openForm({
        title: `New ${a.noun}`, fields: a.fields(), submitLabel: 'Create',
        submit: async (v) => { await api('POST', a.base, v); toast(`created ${v.slug}`); await reload(); },
      }) }, `New ${a.noun}`)),
    cards(h('table', null, h('thead', null, h('tr', null, a.cols.map(([t, , cls]) => h('th', { class: cls || '' }, t)), h('th'))), h('tbody', null, rows))));
}

function settingsView() {
  const s = S.settings;
  const f = {
    warn: h('input', { type: 'number', step: '0.01', min: 0.01, max: 0.99, value: s.utilization_warning_threshold }),
    crit: h('input', { type: 'number', step: '0.01', min: 0.01, max: 1, value: s.utilization_critical_threshold }),
    interval: h('input', { type: 'number', min: 10, max: 3600, value: s.alert_eval_interval_seconds }),
    retention: h('input', { type: 'number', min: 0, max: 3650, value: s.audit_retention_days }),
    trash: h('input', { type: 'number', min: 0, max: 3650, value: s.trash_retention_days }),
    reuse: h('input', { type: 'number', min: 0, max: 365, value: s.reuse_delay_days }),
    protect: h('input', { type: 'checkbox', checked: s.protect_new_blocks }),
    mfa: h('input', { type: 'checkbox', checked: s.require_mfa_local_admins }),
    capacity: h('input', { type: 'number', min: 0, max: 3650, value: s.capacity_exhaustion_alert_days }),
    invite: h('input', { type: 'number', min: 1, max: 720, value: s.invite_valid_hours }),
    secondary: h('select', null, [['warn', 'Allow and alert'], ['reject', 'Refuse']].map(([v, t]) => h('option', { value: v, selected: v === s.secondary_range_overlap }, t))),
    accepted: h('textarea', { rows: 3, spellcheck: 'false', placeholder: '172.31.0.0/16' }, (s.accepted_overlap_ranges || []).join('\n')),
  };
  const fieldOf = { warn: 'utilization_warning_threshold', crit: 'utilization_critical_threshold', interval: 'alert_eval_interval_seconds', retention: 'audit_retention_days', trash: 'trash_retention_days', protect: 'protect_new_blocks', mfa: 'require_mfa_local_admins', capacity: 'capacity_exhaustion_alert_days', invite: 'invite_valid_hours', accepted: 'accepted_overlap_ranges', secondary: 'secondary_range_overlap', reuse: 'reuse_delay_days' };
  for (const [key, el] of Object.entries(f)) { el.name = key; el.readOnly = isManaged(fieldOf[key]); if (el.type === 'checkbox' || el.tagName === 'SELECT') el.disabled = el.readOnly; }
  const err = h('div');
  const row = (label, el, help) => h('div', { class: 'field' }, labelFor(el, label), h('div', { class: 'ctl' }, el, h('div', { class: 'help' }, managedHelp(el.readOnly, help))));
  return h('form', {
    class: 'settings-form',
    onsubmit: async (e) => {
      e.preventDefault();
      err.replaceChildren();
      try {
        await api('PATCH', '/v1/settings', {
          utilization_warning_threshold: Number(f.warn.value),
          utilization_critical_threshold: Number(f.crit.value),
          alert_eval_interval_seconds: Number(f.interval.value),
          audit_retention_days: Number(f.retention.value),
          protect_new_blocks: f.protect.checked,
          require_mfa_local_admins: f.mfa.checked,
          trash_retention_days: Number(f.trash.value),
          capacity_exhaustion_alert_days: Number(f.capacity.value),
          invite_valid_hours: Number(f.invite.value),
          accepted_overlap_ranges: f.accepted.value.split(/[\s,;]+/).filter(Boolean),
          secondary_range_overlap: f.secondary.value,
          reuse_delay_days: Number(f.reuse.value),
        }, { rev: s.revision });
        await loadCatalogs();
        toast('Global settings saved');
        renderAdmin();
        renderTree();
      } catch (ex) { err.replaceChildren(problemBox(ex)); }
    },
  },
  h('p', { class: 'faint' }, `Applies to everyone · revision ${s.revision} · updated ${ago(s.updated_at)}`),
  err,
  row('Warning at', f.warn, 'utilization ratio (0–1) that raises IpamCapacityWarning'),
  row('Critical at', f.crit, 'utilization ratio that raises IpamCapacityCritical; must exceed warning'),
  row('Check interval', f.interval, 'seconds between alert evaluations'),
  row('Forecast alert', f.capacity, 'days: raise IpamCapacityExhaustionSoon when a block or stage is forecast to be full within this time; 0 = off'),
  row('Accepted overlaps', f.accepted, 'one CIDR per line: ranges that several orgs may use, such as the default network of a cloud. Overlaps inside them raise no alert'),
  row('Secondary ranges', f.secondary, 'what happens when a secondary range overlaps another subnetwork of its block, or a secondary range of one'),
  h('div', { class: 'field' }, labelFor(f.protect, 'Protect new blocks'), h('div', { class: 'ctl' }, h('label', { class: 'check' }, f.protect, 'on'), h('div', { class: 'help' }, managedHelp(f.protect.disabled, 'new blocks refuse deletion until protection is turned off; a create can override it')))),
  h('div', { class: 'field' }, labelFor(f.mfa, 'Require MFA'), h('div', { class: 'ctl' }, h('label', { class: 'check' }, f.mfa, 'on'), h('div', { class: 'help' }, managedHelp(f.mfa.disabled, 'local super admins must set up an authenticator before they can use anything else')))),
  row('Invitations valid', f.invite, 'hours a new user has to set a password with the mailed link, 1 to 720'),
  row('Keep deleted', f.trash, 'days a deleted org, block, stage or subnetwork can be restored from the Trash in Activity; 0 deletes at once'),
  row('Reuse after', f.reuse, 'days before auto-allocation hands out the range of a deleted subnetwork again, so old firewall rules and DNS records do not hit a new network; 0 = at once'),
  row('Keep history', f.retention, 'days to keep audit events; 0 keeps them forever. Waits for every enabled log export (Integrations)'),
  defaultDashboardRow(err),
  h('div', { class: 'd-actions' }, h('button', { class: 'btn primary', type: 'submit', disabled: Object.values(f).every((el) => el.readOnly || el.disabled) }, 'Save')));
}

// defaultDashboardRow shows whose layout people without their own get, and
// lets a super admin make theirs the default, unless the deployment sets it.
function defaultDashboardRow(err) {
  const s = S.settings;
  const managed = isManaged('dashboard_default_layout');
  const set = async (layout, msg) => {
    err.replaceChildren();
    try {
      await api('PATCH', '/v1/settings', { dashboard_default_layout: layout }, { rev: s.revision });
      await loadCatalogs();
      dashLayoutUser = null; // reload the default with the dashboard
      toast(msg);
      renderAdmin();
    } catch (ex) { err.replaceChildren(problemBox(ex)); }
  };
  const mine = async () => {
    dashLayoutUser = null;
    await loadDashLayout();
    if (!dashLayout) { toast('Arrange your dashboard first: Edit on the dashboard, then come back.', true); return; }
    set(dashLayout.map(({ id, x, y, w, h: ht }) => ({ panel: id, x, y, w, h: ht })), 'Your dashboard is now the default');
  };
  const n = s.dashboard_default_layout?.length;
  return h('div', { class: 'field' }, h('label', null, 'Default dashboard'), h('div', { class: 'ctl' },
    h('div', null, n ? `custom, ${n} panel${n === 1 ? '' : 's'}` : 'built-in'),
    managed ? null : h('div', { class: 'd-actions' },
      h('button', { class: 'btn small', type: 'button', onclick: mine }, 'Use my dashboard'),
      n ? h('button', { class: 'btn small', type: 'button', onclick: () => set(null, 'The built-in dashboard is the default again') }, 'Use built-in') : null),
    h('div', { class: 'help' }, managedHelp(managed, 'what people see until they arrange their own; saved layouts stay as they are'))));
}

// Fields the deployment sets (IPAM_MANAGED_SETTINGS) are shown read-only.
const isManaged = (key) => (S.settings.managed_fields || []).includes(key);
const managedTag = () => h('span', { class: 'tag', title: 'Set in the deployment (Helm values); change it there.' }, 'managed by the deployment');
const managedHelp = (managed, help) => managed ? [h('span', { class: 'tag' }, 'managed by the deployment'), ' ', help] : help;

// Each integration is a connection to one outside service, configured on its
// own page. An empty URL switches it off. Elastic and Splunk share the log
// export batch size and interval, so both pages show them.
const EXPORT_PACE = [
  { key: 'log_export_batch_size', label: 'Batch size', help: 'events per request (1–5000); shared by Elastic and Splunk', num: true, min: 1, max: 5000 },
  { key: 'log_export_interval_seconds', label: 'Export interval', help: 'seconds between rounds; after a failure the wait doubles, up to 5 minutes; shared by Elastic and Splunk', num: true, min: 1, max: 3600 },
];
const REQ = h('span', { class: 'accent', 'aria-hidden': 'true' }, ' *');
const star = () => REQ.cloneNode(true);

// testButton checks the saved settings of an integration and reports in result.
function testButton(id, result, disabled, label = 'Test connection') {
  return h('button', { class: label === 'Test connection' ? 'btn' : 'btn small', type: 'button', disabled, 'data-tip': 'Checks the saved settings, not unsaved edits.', onclick: async (e) => {
    e.target.disabled = true;
    result.replaceChildren(h('span', { class: 'faint' }, 'Testing…'));
    try {
      const r = await api('POST', `/v1/settings/integrations/${id}/test`);
      result.replaceChildren(h('span', { class: r.ok ? 'ok' : 'crit' }, r.ok ? 'Test passed: connected' : `Test failed: ${r.message}`));
    } catch (ex) { result.replaceChildren(problemBox(ex)); }
    e.target.disabled = false;
  } }, label);
}

const INTEGRATIONS = [
  { id: 'alertmanager', name: 'Alertmanager', url: 'alertmanager_url', about: 'Push capacity and overlap alerts.', fields: [
    { key: 'alertmanager_url', label: 'URL', help: 'base URL; alerts are pushed to /api/v2/alerts. empty = off', placeholder: 'http://alertmanager:9093' },
  ] },
  { id: 'elastic', name: 'Elastic', url: 'elastic_url', about: 'Ship the audit log to Elasticsearch.', fields: [
    { key: 'elastic_url', label: 'URL', help: 'base URL; events go to /_bulk. empty = off', placeholder: 'https://elasticsearch:9200' },
    { key: 'elastic_index', label: 'Index', help: 'index or data stream; the audit id is the document _id; empty uses cloudipam-audit', def: 'cloudipam-audit' },
    { key: 'elastic_api_key_env', label: 'API key variable', help: 'name of the server variable holding the API key (IPAM_LOG_EXPORT_…); empty sends no credentials', placeholder: 'IPAM_LOG_EXPORT_ELASTIC_API_KEY' },
    ...EXPORT_PACE] },
  { id: 'splunk', name: 'Splunk', url: 'splunk_hec_url', about: 'Ship the audit log to the Splunk HTTP Event Collector.', fields: [
    { key: 'splunk_hec_url', label: 'HEC URL', help: 'HTTP Event Collector base URL; events go to /services/collector/event. empty = off', placeholder: 'https://splunk:8088' },
    { key: 'splunk_token_env', label: 'HEC token variable', help: 'name of the server variable holding the HEC token (IPAM_LOG_EXPORT_…); required with a HEC URL', needs: true, placeholder: 'IPAM_LOG_EXPORT_SPLUNK_TOKEN' },
    { key: 'splunk_index', label: 'Index', help: 'empty uses the token\'s default index' },
    { key: 'splunk_sourcetype', label: 'Sourcetype', help: 'Splunk sourcetype of the events', def: 'cloudipam:audit' },
    ...EXPORT_PACE] },
  { id: 'webhooks', name: 'Webhooks and email', about: 'Notify Slack, Teams, a JSON endpoint or people by email of alerts and changes.', fields: [], custom: true },
];
let openIntegration = null;
let hookEdit = null; // 'new', or the name of the webhook target being edited

function integrationsView(sinks) {
  const s = S.settings;
  const cur = INTEGRATIONS.find((x) => x.id === openIntegration);
  if (!cur) {
    const state = {};
    const cards = INTEGRATIONS.map((x) => {
      const on = x.custom ? (s.webhooks || []).filter((w) => w.enabled).length : s[x.url];
      state[x.id] = h('div', { class: 'help' }, on ? (x.custom ? `${on} on` : 'on') : h('span', { class: 'faint' }, 'off'));
      return h('button', { class: 'integ-card', type: 'button', onclick: () => { openIntegration = x.id; renderAdmin(); } },
        h('strong', null, x.name), h('span', { class: 'dim' }, x.about), state[x.id]);
    });
    paintExportState(state, sinks);
    return h('div', { class: 'integ-grid' }, cards);
  }
  if (cur.custom) return webhooksView(() => { openIntegration = null; hookEdit = null; renderAdmin(); });
  const f = Object.fromEntries(cur.fields.map((d) => [d.key, h('input', {
    name: d.key, value: s[d.key] ?? '', placeholder: d.placeholder || d.def || '', spellcheck: 'false', readOnly: isManaged(d.key),
    ...(d.num ? { type: 'number', min: d.min, max: d.max } : {}) })]));
  const allManaged = cur.fields.every((d) => isManaged(d.key));
  const err = h('div');
  const testResult = h('div', { class: 'help', role: 'status' });
  const state = { [cur.id]: h('div', { class: 'help' }) };
  paintExportState(state, sinks);
  const close = () => { openIntegration = null; renderAdmin(); };
  // A field with `needs` is required only while the integration is on, that is while its URL is set.
  const stars = Object.fromEntries(cur.fields.filter((d) => d.needs).map((d) => [d.key, star()]));
  const sync = () => {
    const on = !!f[cur.url].value.trim();
    for (const d of cur.fields.filter((x) => x.needs)) { f[d.key].required = on; stars[d.key].hidden = !on; }
  };
  f[cur.url].addEventListener('input', sync);
  sync();
  return h('form', {
    class: 'settings-form',
    onsubmit: async (e) => {
      e.preventDefault();
      err.replaceChildren();
      const body = Object.fromEntries(cur.fields.map((d) => {
        const v = f[d.key].value.trim();
        return [d.key, d.num ? Number(v) : v || d.def || null];
      }));
      // Switching off also drops the token name, which Splunk forbids without a URL.
      if (cur.id === 'splunk' && !body.splunk_hec_url) body.splunk_token_env = null;
      try {
        await api('PATCH', '/v1/settings', body, { rev: s.revision });
        await loadCatalogs();
        toast(`${cur.name} saved`);
        close();
      } catch (ex) { err.replaceChildren(problemBox(ex)); }
    },
  },
  h('div', { class: 'd-actions' }, h('button', { class: 'btn', type: 'button', onclick: close }, '← All integrations')),
  h('h2', { class: 'settings-group' }, cur.name),
  state[cur.id],
  err,
  testResult,
  ...cur.fields.map((d) => h('div', { class: 'field' }, labelFor(f[d.key], d.label, stars[d.key]), h('div', { class: 'ctl' }, f[d.key], h('div', { class: 'help' }, managedHelp(isManaged(d.key), d.help))))),
  h('div', { class: 'd-actions' }, h('button', { class: 'btn primary', type: 'submit', disabled: allManaged }, 'Save'),
    testButton(cur.id, testResult)));
}

const WEBHOOK_KINDS = { slack: 'Slack', teams: 'Microsoft Teams', json: 'Generic JSON, signed', email: 'Email' };
const WEBHOOK_EVENTS = { 'alert.firing': 'Alert firing', 'alert.resolved': 'Alert resolved', 'alert.silenced': 'Alert silenced', 'alert.unsilenced': 'Silence ended', 'overlap.detected': 'Overlap detected',
  'node.created': 'Node created', 'node.deleted': 'Node deleted' };

// webhooksView lists the notification targets. The URL and the signing secret
// stay in server variables; a target holds only their names.
function webhooksView(close) {
  const s = S.settings;
  const managedPrivate = isManaged('webhook_allow_private_targets');
  const managedHooks = isManaged('webhooks');
  const err = h('div');
  const result = h('div', { class: 'help', role: 'status' });
  const plain = () => (S.settings.webhooks || []).map(({ status, ...w }) => w);
  const patch = async (body, msg) => {
    err.replaceChildren();
    try {
      await api('PATCH', '/v1/settings', body, { rev: S.settings.revision });
      await loadCatalogs();
      toast(msg);
      hookEdit = null;
      renderAdmin();
    } catch (ex) { err.replaceChildren(problemBox(ex)); }
  };
  const statusLine = (w) => {
    const st = w.status || {};
    if (!w.enabled) return h('span', { class: 'faint' }, 'off');
    if (!st.url_configured) return h('span', { class: 'crit' }, `missing ${w.kind === 'email' ? 'IPAM_SMTP_HOST' : w.url_env}`);
    if (w.secret_env && !st.secret_configured) return h('span', { class: 'crit' }, `missing ${w.secret_env}`);
    const parts = [];
    if (st.last_error) parts.push(h('span', { class: 'crit', title: st.last_error }, `failing since ${ago(st.last_error_at)} (${st.consecutive_failures}×): ${st.last_error}`));
    else parts.push(st.last_success_at ? h('span', { class: 'ok' }, `working · last event ${ago(st.last_success_at)}`) : h('span', { class: 'faint' }, 'waiting for the first event'));
    if (st.failed_total) parts.push(h('span', { class: 'faint' }, ` · ${st.failed_total} given up`));
    return h('span', null, ...parts);
  };
  const form = () => {
    const w = hookEdit === 'new' ? { name: '', kind: 'slack', url_env: '', secret_env: null, events: [], enabled: true } : (s.webhooks || []).find((x) => x.name === hookEdit);
    if (!w) return null;
    const f = {
      name: h('input', { name: 'name', required: true, value: w.name, readOnly: hookEdit !== 'new', spellcheck: 'false', placeholder: 'ops-slack', autocapitalize: 'off' }),
      kind: h('select', { name: 'kind' }, Object.entries(WEBHOOK_KINDS).map(([k, v]) => h('option', { value: k, selected: k === w.kind }, v))),
      url: h('input', { name: 'url_env', required: true, value: w.url_env, spellcheck: 'false', placeholder: 'IPAM_WEBHOOK_SLACK_URL', autocapitalize: 'off' }),
      secret: h('input', { name: 'secret_env', value: w.secret_env || '', spellcheck: 'false', placeholder: 'IPAM_WEBHOOK_SIGNING_SECRET', autocapitalize: 'off' }),
      to: h('textarea', { name: 'recipients', rows: 3, spellcheck: 'false', placeholder: 'netops@example.com', autocapitalize: 'off' }, (w.recipients || []).join('\n')),
      digest: h('input', { type: 'checkbox', name: 'digest', checked: !!w.digest }),
      enabled: h('input', { type: 'checkbox', name: 'enabled', checked: w.enabled }),
    };
    const secretStar = star();
    const events = Object.entries(WEBHOOK_EVENTS).map(([k, label]) => [k, h('input', { type: 'checkbox', checked: w.events.includes(k) }), label]);
    const rows = {
      url: h('div', { class: 'field' }, labelFor(f.url, 'URL variable', star()), h('div', { class: 'ctl' }, f.url, h('div', { class: 'help' }, 'name of the server variable holding the URL (IPAM_WEBHOOK_…); the URL itself is never stored'))),
      secret: h('div', { class: 'field' }, labelFor(f.secret, 'Secret variable', secretStar), h('div', { class: 'ctl' }, f.secret, h('div', { class: 'help' }, 'name of the variable holding the signing secret; required for Generic JSON, whose requests carry X-IPAM-Signature'))),
      to: h('div', { class: 'field' }, labelFor(f.to, 'Recipients', star()), h('div', { class: 'ctl' }, f.to, h('div', { class: 'help' }, 'one email address per line; they see each other. Needs a mail server on the server (IPAM_SMTP_HOST)'))),
      digest: h('div', { class: 'field' }, labelFor(f.digest, 'Digest'), h('div', { class: 'ctl' }, h('label', { class: 'check' }, f.digest, 'on'), h('div', { class: 'help' }, 'one mail for everything new instead of one mail per event'))),
    };
    const byKind = () => {
      const email = f.kind.value === 'email';
      rows.url.hidden = rows.secret.hidden = email;
      rows.to.hidden = rows.digest.hidden = !email;
      f.url.required = !email;
      f.to.required = email;
      f.secret.required = f.kind.value === 'json';
      secretStar.hidden = !f.secret.required;
    };
    f.kind.addEventListener('change', () => {
      byKind();
      // Every created network as a mail is too much for most people, so a new email target starts with the alerts.
      if (f.kind.value === 'email' && !events.some(([, i]) => i.checked)) for (const [k, i] of events) i.checked = ['alert.firing', 'alert.resolved', 'overlap.detected'].includes(k);
    });
    byKind();
    return h('form', {
      class: 'hook-form',
      onsubmit: (e) => {
        e.preventDefault();
        const target = f.kind.value === 'email' ? { recipients: f.to.value.split(/[\s,;]+/).filter(Boolean), digest: f.digest.checked }
          : { url_env: f.url.value.trim(), secret_env: f.secret.value.trim() || null };
        const next = { name: f.name.value.trim(), kind: f.kind.value, ...target,
          events: events.filter(([, i]) => i.checked).map(([k]) => k), enabled: f.enabled.checked };
        const list = plain().filter((x) => x.name !== (hookEdit === 'new' ? next.name : hookEdit));
        patch({ webhooks: [...list, next].sort((a, b) => a.name.localeCompare(b.name)) }, `Webhook ${next.name} saved`);
      },
    },
    h('h3', null, hookEdit === 'new' ? 'New webhook' : `Edit ${w.name}`),
    h('div', { class: 'field' }, labelFor(f.name, 'Name', star()), h('div', { class: 'ctl' }, f.name, h('div', { class: 'help' }, 'lower case; cannot be changed later'))),
    h('div', { class: 'field' }, labelFor(f.kind, 'Kind'), h('div', { class: 'ctl' }, f.kind)),
    rows.url, rows.secret, rows.to, rows.digest,
    h('div', { class: 'field' }, h('label', null, 'Events'), h('div', { class: 'ctl' },
      events.map(([, i, label]) => h('label', { class: 'check' }, i, label)), h('div', { class: 'help' }, 'none selected sends every event'))),
    h('div', { class: 'field' }, labelFor(f.enabled, 'Enabled'), h('div', { class: 'ctl' }, h('label', { class: 'check' }, f.enabled, 'on'))),
    h('div', { class: 'd-actions' }, h('button', { class: 'btn primary', type: 'submit' }, 'Save'),
      h('button', { class: 'btn', type: 'button', onclick: () => { hookEdit = null; renderAdmin(); } }, 'Cancel')));
  };
  const targets = (s.webhooks || []).map((w) => h('div', { class: 'hook' },
    h('div', { class: 'hook-head' }, h('strong', null, w.name), h('span', { class: 'tag' }, WEBHOOK_KINDS[w.kind])),
    w.kind === 'email' ? h('div', { class: 'help' }, `to ${(w.recipients || []).join(', ')}${w.digest ? ', as a digest' : ''}`) : null,
    h('div', { class: 'help' }, w.events.length ? w.events.map((e) => WEBHOOK_EVENTS[e]).join(', ') : 'every event'),
    h('div', { class: 'help' }, statusLine(w)),
    h('div', { class: 'd-actions' },
      h('button', { class: 'btn keep', type: 'button', 'data-tip': 'Sends a test event to the saved target.', onclick: async (e) => {
        e.target.disabled = true;
        result.replaceChildren(h('span', { class: 'faint' }, `Testing ${w.name}…`));
        try {
          const r = await api('POST', `/v1/settings/integrations/webhook:${w.name}/test`);
          result.replaceChildren(h('span', { class: r.ok ? 'ok' : 'crit' }, r.ok ? `${w.name}: test ${r.message}` : `${w.name}: test failed: ${r.message}`));
        } catch (ex) { result.replaceChildren(problemBox(ex)); }
        e.target.disabled = false;
      } }, 'Test'),
      managedHooks ? null : h('button', { class: 'btn keep', type: 'button', onclick: () => { hookEdit = w.name; renderAdmin(); } }, 'Edit'),
      managedHooks ? null : h('button', { class: 'btn danger keep', type: 'button', onclick: () => patch({ webhooks: plain().filter((x) => x.name !== w.name) }, `Webhook ${w.name} deleted`) }, 'Delete'))));
  const priv = h('input', { type: 'checkbox', checked: s.webhook_allow_private_targets, disabled: managedPrivate,
    onchange: () => patch({ webhook_allow_private_targets: priv.checked }, 'Saved') });
  return h('div', { class: 'settings-form' },
    h('div', { class: 'd-actions' }, h('button', { class: 'btn', type: 'button', onclick: close }, '← All integrations')),
    h('h2', { class: 'settings-group' }, 'Webhooks and email'),
    h('p', { class: 'help' }, 'Notify Slack, Microsoft Teams, any HTTPS endpoint or people by email when an alert starts or ends, blocks overlap, or a node is created or deleted. Failed deliveries are retried for 24 hours.'),
    err, result,
    managedHooks ? h('p', { class: 'help' }, managedHelp(true, 'the targets are set in the deployment; Test still works'))
      : hookEdit ? form() : h('div', { class: 'd-actions' }, h('button', { class: 'btn primary', type: 'button', onclick: () => { hookEdit = 'new'; renderAdmin(); } }, 'Add webhook')),
    targets.length ? h('div', { class: 'hooks' }, targets) : h('div', { class: 'faint' }, 'No webhooks yet.'),
    h('div', { class: 'field' }, labelFor(priv, 'Private targets'), h('div', { class: 'ctl' }, h('label', { class: 'check' }, priv, 'allow'),
      h('div', { class: 'help' }, managedHelp(managedPrivate, 'off blocks private, loopback and link-local addresses, so a target cannot probe the internal network; does not apply to email')))));
}

// exportSinks reads the log export sinks' connection state; none when it cannot be read.
async function exportSinks() {
  try { return (await api('GET', '/v1/settings/log-export')).sinks; } catch { return []; }
}

// paintExportState fills in each log export sink's connection state.
function paintExportState(state, sinks) {
  for (const x of sinks) {
    const el = state[x.sink];
    if (!el) continue;
    if (!x.enabled) { el.replaceChildren(h('span', { class: 'faint' }, 'off')); continue; }
    const parts = [];
    if (!x.token_configured) parts.push(h('span', { class: 'crit', title: `Set ${x.token_env} on the server` }, `missing ${x.token_env}`));
    else if (x.last_error) parts.push(h('span', { class: 'crit', title: x.last_error }, `failing since ${ago(x.last_error_at)} (${x.consecutive_failures}×): ${x.last_error}`));
    else if (x.last_success_at) parts.push(h('span', { class: 'ok' }, `connected · last delivery ${ago(x.last_success_at)}`));
    else parts.push(h('span', { class: 'faint' }, 'waiting for the first delivery'));
    const pending = x.pending >= 100000 ? 'over 100000' : String(x.pending);
    parts.push(h('span', { class: 'faint' }, ` · ${x.exported_total} sent${x.skipped_total ? ` · ${x.skipped_total} skipped` : ''} · ${pending} pending`));
    el.replaceChildren(...parts);
  }
}


// ─── Identity & access ──────────────────────────────────────────────────────

const PLURAL = { org: 'orgs', block: 'blocks', stage: 'stages', subnetwork: 'subnetworks', secondary_range: 'secondaryRanges' };
const perm = (kind, action) => `ipam.${PLURAL[kind]}.${action}`;
const BINDABLE = new Set(['org', 'block', 'stage', 'subnetwork']);

// can checks a permission on the selected node (filled by renderDetail).
const can = (p) => !!S.me?.is_super_admin || S.perms.has(p);
const canCreateOrg = () => !!S.me?.is_super_admin || S.rootPerms.has('ipam.orgs.create');

async function loadMe() {
  const me = await api('GET', '/v1/auth/session');
  // can_silence_alerts sits beside the user; it decides the Silence buttons and the Admin view.
  S.me = me?.user ? { ...me.user, can_silence_alerts: !!me.can_silence_alerts, demo: !!me.demo } : null;
  return !!S.me;
}

// loginStep shows one form of the sign-in card; the other ways to sign in go with the first one.
function loginStep(id, title) {
  for (const f of ['login-form', 'mfa-form', 'forgot-form', 'reset-form']) $(`#${f}`).hidden = f !== id;
  $('.login-card h1').textContent = title;
  $('#login-federated').hidden = $('#login-divider').hidden = id !== 'login-form';
  $('#login-error').hidden = $('#login-note').hidden = true;
  $(`#${id} input`).focus();
}

function loginMessage(err) {
  const box = $('#login-error');
  box.hidden = false;
  box.textContent = err.problem?.errors?.[0]?.message || err.message;
}

// bindPasswordReset wires "Forgot password?" and the form a mailed link opens.
let resetToken = null, invited = false; // invited: the link came with an invitation
function bindPasswordReset() {
  $('#forgot').addEventListener('click', () => {
    const email = $('#login-form').email.value;
    loginStep('forgot-form', 'Reset your password');
    $('#forgot-form').email.value = email;
  });
  for (const b of document.querySelectorAll('.login-back')) b.addEventListener('click', () => showLogin());
  $('#forgot-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    try {
      await api('POST', '/v1/auth/password-reset', { email: e.target.email.value.trim() });
      await showLogin();
      $('#login-note').textContent = 'Check your inbox. If a local account exists for this email, a link is on its way. It works for one hour.';
      $('#login-note').hidden = false;
    } catch (err) { loginMessage(err); }
  });
  $('#reset-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.target;
    try {
      await api('POST', '/v1/auth/password-reset/confirm', { token: resetToken, new_password: f.new_password.value });
      f.new_password.value = '';
      resetToken = null;
      await showLogin();
      $('#login-note').textContent = invited ? 'Your password is set. Sign in with it.' : 'Your password is changed. Sign in with the new one.';
      $('#login-note').hidden = false;
    } catch (err) { loginMessage(err); }
  });
}

async function showLogin(error) {
  document.documentElement.classList.add('signed-out');
  store.set('ipam.me', '');
  store.set('ipam.alerts', '');
  if (modal.open) modal.close();
  $('#user-menu').hidden = true;
  $('#login-screen').hidden = false;
  loginStep('login-form', 'Sign in');
  const box = $('#login-error');
  box.hidden = !error;
  box.textContent = error || '';
  let providers = [{ id: 'local', kind: 'local' }];
  try { providers = (await api('GET', '/v1/auth/providers')).items; } catch { /* keep the local form */ }
  const demo = providers.some((p) => p.kind === 'demo');
  const federated = providers.filter((p) => p.kind !== 'local' && p.kind !== 'demo');
  const local = providers.some((p) => p.kind === 'local');
  const mark = { google: 'G', entra: 'M', okta: 'O', auth0: 'A', keycloak: 'K', gitlab: 'GL', oidc: '→' };
  $('#login-federated').replaceChildren(...(demo ? [h('button', { type: 'button', class: 'btn primary', onclick: openDemo }, 'Open the demo')] : []), ...federated.map((p) => h('a', {
    class: 'btn', href: `${p.login_url}?redirect=${encodeURIComponent(location.pathname)}`,
  }, h('span', { class: `idp-mark idp-${p.kind}` }, mark[p.kind] || '→'), `Continue with ${p.display_name}`)));
  $('#login-divider').hidden = !((demo || federated.length) && local);
  $('#login-form').hidden = !local;
  $('#forgot').hidden = !providers.some((p) => p.password_reset);
  (local && !demo ? $('#login-form input[name=email]') : $('#login-federated .btn'))?.focus();
}

async function openDemo() {
  try {
    await api('POST', '/v1/auth/demo');
    await startApp();
  } catch (err) {
    const box = $('#login-error');
    box.hidden = false;
    box.textContent = err.message;
  }
}

// drawDemoBar says under the top bar what the shared demo account (IPAM_DEMO) is.
function drawDemoBar() {
  $('.demo-bar.shared')?.remove();
  if (!S.me.demo) return;
  $('main').before(h('aside', { class: 'demo-bar shared', 'aria-label': 'About this demo' },
    h('span', null, 'Demo: look around, nothing can be changed.', h('span', { class: 'long' }, ' Everyone shares this account.')),
    h('button', { type: 'button', class: 'btn small', onclick: () => openSettings({ section: 'tokens' }) }, 'Use the API')));
}

function initials(u) {
  const parts = (u.display_name || u.email).split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  return ((parts[0] || '?')[0] + (parts[1]?.[0] || '')).toUpperCase();
}

function renderUserButton() {
  const b = $('#user-btn');
  b.textContent = initials(S.me);
  store.set('ipam.me', b.textContent);
  b.dataset.tip = `Signed in as ${S.me.display_name || S.me.email} (${S.me.email}). API tokens, password, sign out.`;
}

// Plays the exit animation, then hides; without motion there is no animationend, so hide at once.
function closeMenu(m) {
  if (m.hidden || m.classList.contains('out')) return;
  if (getComputedStyle(m).animationName === 'none') { m.hidden = true; return; }
  m.classList.add('out');
  m.addEventListener('animationend', () => { m.hidden = true; m.classList.remove('out'); }, { once: true });
}

function toggleUserMenu() {
  const m = $('#user-menu');
  if (!m.hidden && !m.classList.contains('out')) { closeMenu(m); return; }
  m.classList.remove('out');
  const u = S.me;
  const item = (label, fn) => h('button', { role: 'menuitem', onclick: () => { closeMenu(m); fn(); } }, label);
  m.replaceChildren(...[
    h('div', { class: 'who' }, h('b', null, u.display_name || u.email), h('span', null, `${u.email} · ${u.provider}`),
      u.is_super_admin ? h('div', { style: { marginTop: '6px' } }, h('span', { class: 'badge' }, 'Super admin')) : null),
    // Phones have no room for the top bar's Zen switch, so it is here, on the same views.
    $('#view-switch').hidden ? null : h('button', { class: 'view-switch phone-only', role: 'menuitemcheckbox', 'aria-checked': String(prefs.view === 'zen'),
      onclick: () => { closeMenu(m); $('#view-switch').click(); } }, 'Zen mode', h('span', { class: 'track', 'aria-hidden': 'true' }, h('span', { class: 'thumb' }))),
    item('Settings', () => openSettings()),
    item('Help', openHelp),
    item('System status', openSystemStatus),
    item('Sign out', signOut),
  ].filter(Boolean));
  m.hidden = false;
}

async function signOut() {
  try { await api('POST', '/v1/auth/logout'); } catch { /* already gone */ }
  S.me = null;
  showLogin();
}

function passwordPanel() {
  const cur = h('input', { name: 'current_password', type: 'password', autocomplete: 'current-password' });
  const next = h('input', { name: 'new_password', type: 'password', autocomplete: 'new-password' });
  const err = h('div');
  return h('div', null,
    h('div', { class: 'field' }, labelFor(cur, 'current password'), h('div', { class: 'ctl' }, cur)),
    h('div', { class: 'field' }, labelFor(next, 'new password'), h('div', { class: 'ctl' }, next), h('div', { class: 'help' }, PASSWORD_RULE)),
    err,
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        await api('POST', '/v1/auth/password', { current_password: cur.value, new_password: next.value });
        cur.value = next.value = ''; err.replaceChildren(); toast('Password changed');
      } catch (e) { err.replaceChildren(problemBox(e)); }
    } }, 'Change password'));
}

// securityPanel sets up an authenticator app. forced: the policy asks for it
// and nothing else works before, so the dialog comes back until onDone runs.
async function securityPanel({ forced = false, onDone }) {
  const body = h('div');
  const paint = async (codes) => {
    let st;
    try { st = await api('GET', '/v1/auth/mfa'); } catch (e) { body.replaceChildren(problemBox(e)); return; }
    if (codes) {
      body.replaceChildren(
        h('p', null, 'Two-factor sign-in is on. Save these recovery codes now; each works once and they are not shown again.'),
        h('pre', { class: 'secret', style: { whiteSpace: 'pre-wrap' } }, codes.join('\n')),
        h('button', { class: 'btn', onclick: () => copy(codes.join('\n')) }, 'Copy codes'),
        h('button', { class: 'btn primary', onclick: () => { onDone(); if (forced) location.reload(); } }, 'I saved them'));
      return;
    }
    if (st.enabled) {
      body.replaceChildren(h('p', null, `Two-factor sign-in is on. ${st.recovery_codes_left} recovery code${st.recovery_codes_left === 1 ? '' : 's'} left.`),
        h('p', { class: 'dim' }, 'Lost your device? A super admin can reset it under Admin → Users.'));
      return;
    }
    if (!st.available) {
      body.replaceChildren(h('p', null, 'Two-factor sign-in is off on this server: it has no IPAM_MFA_KEY. Ask the person who runs it.'));
      return;
    }
    body.replaceChildren(h('p', null, 'Use an authenticator app such as 1Password, Authy or Google Authenticator.'),
      h('button', { class: 'btn primary', onclick: async () => {
        try { showSetup(await api('POST', '/v1/auth/mfa/totp')); } catch (e) { body.replaceChildren(problemBox(e)); }
      } }, 'Set up authenticator'));
  };
  const showSetup = (setup) => {
    const code = h('input', { name: 'code', inputmode: 'numeric', autocomplete: 'one-time-code', spellcheck: 'false', placeholder: '123456' });
    const err = h('div');
    body.replaceChildren(
      h('p', null, 'Add this account in your app: open the link on a phone with the app, or type the secret.'),
      h('div', { class: 'secret', style: { margin: '6px 0' } }, setup.secret),
      h('p', null, h('a', { href: setup.uri }, 'Open in authenticator app'), ' · ', h('button', { class: 'btn small', onclick: () => copy(setup.secret) }, 'Copy secret')),
      err,
      h('div', { class: 'field' }, labelFor(code, 'Code from the app'), h('div', { class: 'ctl' }, code)),
      h('button', { class: 'btn primary', onclick: async () => {
        try { paint((await api('POST', '/v1/auth/mfa/totp/confirm', { code: code.value.trim() })).recovery_codes); } catch (e) { err.replaceChildren(problemBox(e)); }
      } }, 'Turn on'));
    code.focus();
  };
  await paint(); // the state is read before the panel is drawn
  return body;
}

async function openTokens(base, { title = 'API tokens', intro = 'Tokens act as you. ' } = {}) {
  let p;
  try { p = await tokensPanel(base, intro); } catch (e) { toast(e.message, true); return; }
  openModal({ side: true, title, wide: true, guard: p.guard, body: [p.el] });
  p.focus();
}

// tokensPanel reads the tokens first, so the panel is drawn with its list.
async function tokensPanel(base = '/v1/iam/tokens', intro = 'Tokens act as you. ') {
  const list = h('div');
  const name = h('input', { name: 'token-name', 'aria-label': 'Token name', placeholder: 'ci-pipeline', autocomplete: 'off' });
  let create;
  const days = h('input', { name: 'token-days', 'aria-label': 'Valid for days', type: 'number', min: 1, max: S.me.demo ? 1 : 365, value: S.me.demo ? 1 : 90, style: { width: '84px' } });
  const paint = async (created) => show((await api('GET', base)).items, created);
  const show = (items, created) => {
    list.replaceChildren(...[
      created ? h('div', { class: 'notice' },
        h('div', null, `Copy “${created.name}” now. It will not be shown again.`),
        h('div', { class: 'secret', style: { margin: '6px 0' } }, created.token),
        h('button', { class: 'btn small', onclick: () => copy(created.token) }, 'Copy token')) : null,
      items.length ? cards(h('table', null,
        h('thead', null, h('tr', null, ['Name', 'Created', 'Expires', 'Last used', ''].map((t) => h('th', null, t)))),
        h('tbody', null, items.map((t) => h('tr', null,
          h('td', null, t.name), h('td', { class: 'dim' }, ago(t.created_at)),
          h('td', { class: 'dim' }, new Date(t.expires_at).toLocaleDateString()),
          h('td', { class: 'dim' }, t.last_used_at ? ago(t.last_used_at) : 'never'),
          h('td', { class: 'r' }, h('button', {
            class: 'btn small danger', onclick: async () => { await api('DELETE', `${base}/${t.id}`); toast(`Revoked ${t.name}`); paint(); },
          }, 'Revoke')))))))
        : h('div', { class: 'faint' }, 'No API tokens yet.'),
    ].filter(Boolean));
  };
  const el = h('div', null,
      h('p', { class: 'dim', style: { marginTop: 0 } }, intro, 'Send them as ', h('code', null, 'Authorization: Bearer <token>'), '.'),
      h('div', { class: 'toolbar wrap' }, name, h('span', { class: 'dim' }, 'valid for'), days, h('span', { class: 'dim' }, 'days'),
        create = h('button', {
          class: 'btn primary', onclick: async () => {
            try {
              const t = await api('POST', base, { name: name.value.trim(), expires_in_days: Number(days.value) });
              name.value = '';
              paint(t);
            } catch (e) { toast(e.message, true); }
          },
        }, 'Create token')),
      list);
  show((await api('GET', base)).items);
  return { el, focus: () => name.focus(), guard: { dirty: () => name.value.trim() !== '', save: () => create.click(), saveLabel: 'Create token' } };
}

// ── Access (IAM policy) on a node ──

const roleTitle = (id) => S.roles.find((r) => r.id === id)?.title || id;

async function accessSection(node) {
  const host = h('div', { class: 'access' });
  try {
    paintAccess(host, { kind: node.kind, id: node.id, name: node.name }, await api('GET', `/v1/iam/policy?resource_kind=${node.kind}&resource_id=${node.id}`), can('ipam.iam.setPolicy'));
  } catch (e) {
    host.replaceChildren(problemBox(e));
  }
  return [h('h2', null, 'Access', h('span', { class: 'faint' }, 'roles granted here also apply to everything below')), host];
}

const memberName = (m) => m.display || m.id;
const memberKey = (m) => `${m.type}:${m.id}`;
const fromText = (f) => (f.kind === 'root' ? 'inherited from global access' : `inherited from ${f.kind} ${f.name}`);

// principalsOf lists each user or group once, with the roles it holds on the
// resource directly and those it inherits from above, like the principals
// view of a cloud console's permissions tab.
function principalsOf(pol) {
  const out = new Map();
  const at = (m) => {
    if (!out.has(memberKey(m))) out.set(memberKey(m), { m, direct: [], inherited: [] });
    return out.get(memberKey(m));
  };
  for (const b of pol.bindings) for (const m of b.members) at(m).direct.push(b.role);
  for (const b of pol.inherited) for (const m of b.members) at(m).inherited.push({ role: b.role, from: b.from });
  return [...out.values()].sort((x, y) => x.m.type.localeCompare(y.m.type) || memberName(x.m).localeCompare(memberName(y.m)));
}

// withRoles returns the direct bindings after giving each of members the
// roles: on top of what they hold, or instead of it with replace.
function withRoles(pol, members, roles, { replace = false } = {}) {
  const keys = new Set(members.map(memberKey));
  const out = pol.bindings.map((b) => ({ role: b.role, members: b.members.filter((m) => !replace || !keys.has(memberKey(m))) }));
  for (const role of roles) {
    let b = out.find((x) => x.role === role);
    if (!b) { b = { role, members: [] }; out.push(b); }
    for (const m of members) if (!b.members.some((x) => memberKey(x) === memberKey(m))) b.members.push(m);
  }
  return out.filter((b) => b.members.length).map((b) => ({ role: b.role, members: b.members.map((m) => ({ type: m.type, id: m.id })) }));
}

function paintAccess(host, res, pol, editable) {
  const save = async (bindings) => {
    const next = await api('PUT', '/v1/iam/policy', { resource: { kind: res.kind, id: res.id }, etag: pol.etag, bindings });
    toast('Access updated');
    paintAccess(host, res, next, editable);
  };
  const list = principalsOf(pol);
  const rows = list.map((p) => h('tr', { dataset: { member: memberKey(p.m) } },
    h('td', null, h('div', { class: 'principal' }, h('span', { class: 'badge muted' }, p.m.type), h('span', null, memberName(p.m)))),
    h('td', { class: 'wrap' }, h('div', { class: 'roles' },
      p.direct.map((r) => h('div', { 'data-tip': S.roles.find((x) => x.id === r)?.description }, h('b', null, roleTitle(r)))),
      p.inherited.map((x) => h('div', { class: 'dim' }, roleTitle(x.role), ' ', h('span', { class: 'from' }, fromText(x.from)))))),
    h('td', { class: 'r' }, editable ? h('button', {
      class: 'icon edit', 'aria-label': `Edit access for ${memberName(p.m)}`,
      'data-tip': `Edit the roles ${memberName(p.m)} holds here`,
      onclick: () => openAccessPanel(res, pol, save, p),
    }, icon('pencil')) : null)));
  host.replaceChildren(...[
    editable ? h('div', null, h('button', { class: 'btn', onclick: () => openAccessPanel(res, pol, save, null) }, 'Grant access')) : null,
    list.length
      ? h('table', { class: 'plain access-table' },
        h('thead', null, h('tr', null, h('th', null, 'Principal'), h('th', null, 'Roles'), h('th'))),
        h('tbody', null, rows))
      : h('div', { class: 'faint' }, 'No one has access here yet.'),
  ].filter(Boolean));
}

// roleRows edits a list of roles: one select per role, a bin to drop it and
// a button to add another, with the role's description under each select.
function roleRows(initial) {
  const box = h('div', { class: 'role-rows' });
  const add = (value = '') => {
    const help = h('div', { class: 'help' });
    const sel = h('select', { name: 'role', 'aria-label': 'Role' },
      h('option', { value: '' }, 'Select a role…'),
      S.roles.map((r) => h('option', { value: r.id, selected: r.id === value }, r.title)));
    const describe = () => { help.textContent = S.roles.find((r) => r.id === sel.value)?.description || ''; };
    sel.addEventListener('change', describe);
    describe();
    const row = h('div', { class: 'role-row' }, h('div', null, sel, help),
      h('button', { class: 'icon', type: 'button', 'aria-label': 'Remove this role', 'data-tip': 'Remove this role', onclick: () => row.remove() }, icon('trash')));
    box.append(row);
    return sel;
  };
  (initial.length ? initial : ['']).forEach((r) => add(r));
  return {
    el: h('div', null, box, h('button', { class: 'btn small', type: 'button', onclick: () => add().focus() }, '+ Add another role')),
    get: () => [...new Set([...box.querySelectorAll('select')].map((x) => x.value).filter(Boolean))],
  };
}

// openAccessPanel grants roles to new principals (p is null) or edits the
// roles one principal holds directly on the resource.
async function openAccessPanel(res, pol, save, p) {
  const where = res.kind === 'root' ? 'everything' : `${res.kind} ${res.name}`;
  const roles = roleRows(p ? p.direct : []);
  const err = h('div');
  const chosen = new Map();
  let who;
  if (p) {
    who = h('div', { class: 'principal' }, h('span', { class: 'badge muted' }, p.m.type), h('b', null, memberName(p.m)));
  } else {
    const [users, groups, accounts] = await Promise.all([api('GET', '/v1/iam/users?limit=500'), api('GET', '/v1/iam/groups'),
      api('GET', '/v1/iam/service-accounts?limit=200').catch(() => ({ items: [] }))]);
    const candidates = [
      ...groups.items.map((g) => ({ type: 'group', id: g.id, label: g.display_name || g.name, sub: `${g.members.length} member(s)` })),
      ...users.items.map((u) => ({ type: 'user', id: u.id, label: u.display_name || u.email, sub: `${u.email} · ${u.provider}` })),
      ...accounts.items.map((a) => ({ type: 'serviceAccount', id: a.id, label: a.name, sub: a.disabled ? 'disabled' : 'service account' })),
    ];
    const filter = h('input', { name: 'member-filter', 'aria-label': 'Filter users, groups and service accounts', type: 'search', placeholder: 'Filter users, groups, service accounts' });
    const picker = h('div', { class: 'picker' });
    const chips = h('div', { class: 'members' });
    const paint = () => {
      const q = filter.value.trim().toLowerCase();
      chips.replaceChildren(...[...chosen.values()].map((c) => h('span', { class: 'member' }, h('span', { class: 'faint' }, c.type), c.label,
        h('button', { class: 'x', type: 'button', 'aria-label': `Remove ${c.label}`, onclick: () => { chosen.delete(memberKey(c)); paint(); } }, '×'))));
      picker.replaceChildren(...candidates
        .filter((c) => !q || `${c.label} ${c.sub}`.toLowerCase().includes(q))
        .map((c) => h('label', null,
          h('input', { name: 'member', type: 'checkbox', checked: chosen.has(memberKey(c)), onchange: (e) => { if (e.target.checked) chosen.set(memberKey(c), c); else chosen.delete(memberKey(c)); paint(); } }),
          h('span', { class: 'badge muted' }, c.type), h('span', null, c.label), h('span', { class: 'faint' }, c.sub))));
    };
    filter.addEventListener('input', paint);
    paint();
    who = h('div', null, filter, picker, chips);
    setTimeout(() => filter.focus());
  }
  const inherited = p?.inherited.length ? h('div', { class: 'field' }, h('span', { class: 'lbl' }, 'Inherited'), h('div', { class: 'ctl roles' },
    p.inherited.map((x) => h('div', { class: 'dim' }, roleTitle(x.role), ' ', h('span', { class: 'from' }, fromText(x.from)))),
    h('div', { class: 'help' }, 'Change these where they are granted.'))) : null;
  const submit = h('button', {
    class: 'btn primary', onclick: async () => {
      const picked = roles.get();
      const members = p ? [p.m] : [...chosen.values()];
      if (!members.length) { err.replaceChildren(h('div', { class: 'problem' }, 'Pick at least one user, group or service account.')); return; }
      if (!p && !picked.length) { err.replaceChildren(h('div', { class: 'problem' }, 'Pick at least one role.')); return; }
      submit.disabled = true;
      try {
        await save(withRoles(pol, members, picked, { replace: !!p }));
        modal.close();
      } catch (e) {
        err.replaceChildren(problemBox(e));
      } finally {
        submit.disabled = false;
      }
    },
  }, p ? 'Save' : 'Grant');
  const initialRoles = JSON.stringify(roles.get());
  openModal({
    side: true,
    title: `${p ? 'Edit' : 'Grant'} access to ${where}`,
    guard: {
      dirty: () => chosen.size > 0 || JSON.stringify(roles.get()) !== initialRoles,
      save: () => submit.click(),
      saveLabel: p ? 'Save' : 'Grant',
    },
    body: [err,
      h('p', { class: 'dim' }, 'Roles apply to ', h('b', null, where), res.kind === 'root' ? '.' : ' and everything below it.'),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, p ? 'Principal' : 'New principals'), h('div', { class: 'ctl' }, who)),
      h('div', { class: 'field' }, h('span', { class: 'lbl' }, p ? 'Roles here' : 'Roles'), h('div', { class: 'ctl' }, roles.el,
        p ? h('div', { class: 'help' }, 'Remove every role to take away the access granted here.') : null)),
      inherited],
    foot: [h('button', { class: 'btn', onclick: () => requestClose() }, 'Cancel'), submit],
  });
  if (p) modal.querySelector('.role-rows select')?.focus();
}

// ── Admin: users, groups, identity providers, global access ──

const PASSWORD_RULE = 'At least 12 characters, with three of these: lower case, upper case, digits, other characters. From 20 characters on, any mix will do.';
const hoursText = (n) => (n === 1 ? '1 hour' : n > 24 && n % 24 === 0 ? `${n / 24} days` : `${n} hours`);

async function renderUsers(el) {
  const [page, providers, signIn] = await Promise.all([api('GET', '/v1/iam/users?limit=500'), api('GET', '/v1/iam/identity-providers'), api('GET', '/v1/auth/providers')]);
  const canInvite = signIn.items.some((p) => p.password_reset); // local sign-in is on and the server sends mail
  const expired = (u) => new Date(u.invite_expires_at) < Date.now();
  // The new user dialog shows only the fields that fit the choices made.
  const fitNewUser = (_, v) => {
    const show = (key, on) => { const el = modal.querySelector(`[name=${key}]`); if (el) el.closest('.field').hidden = !on; };
    show('first', v.provider === 'local');
    show('password', v.provider === 'local' && v.first !== 'invite');
  };
  const reload = () => renderUsers(el);
  const rows = page.items.map((u) => h('tr', null,
    h('td', null, u.display_name || h('span', { class: 'faint' }, '—')),
    h('td', { class: 'mono' }, u.email),
    h('td', null, h('span', { class: 'badge muted' }, u.provider)),
    h('td', null, u.is_super_admin ? h('span', { class: 'badge' }, 'Super admin') : null, ' ', u.disabled ? h('span', { class: 'badge warn' }, 'Disabled') : null, ' ', u.mfa_enabled ? h('span', { class: 'badge muted' }, '2FA') : null,
      u.invite_expires_at ? h('span', { class: `badge ${expired(u) ? 'warn' : 'muted'}`, title: `The link ${expired(u) ? 'expired' : 'is valid until'} ${new Date(u.invite_expires_at).toLocaleString()}` }, expired(u) ? 'Invitation expired' : 'Invited') : null),
    h('td', { class: 'dim' }, u.groups.map((g) => g.name).join(', ')),
    h('td', { class: 'dim' }, u.last_login_at ? ago(u.last_login_at) : 'never'),
    h('td', { class: 'r' },
      u.invite_expires_at && canInvite && !u.disabled ? h('button', { class: 'btn small', title: 'Mail a new link; the old one stops working',
        onclick: async (e) => {
          e.target.disabled = true;
          try { await api('POST', `/v1/iam/users/${u.id}/invite`); toast(`Invited ${u.email} again`); reload(); } catch (ex) { toast(ex.message, true); e.target.disabled = false; }
        } }, 'Invite again') : null,
      u.mfa_enabled ? h('button', { class: 'btn small', title: 'Remove their authenticator, for a lost device',
        onclick: async () => { try { await api('DELETE', `/v1/iam/users/${u.id}/mfa`); toast(`Reset two-factor for ${u.email}`); reload(); } catch (e) { toast(e.message, true); } } }, 'Reset 2FA') : null,
      h('button', {
        class: 'btn small', onclick: () => openForm({
          title: `Edit ${u.email}`,
          fields: [
            { key: 'display_name', label: 'display name', value: u.display_name },
            { key: 'is_super_admin', label: 'super admin', type: 'checkbox', value: u.is_super_admin },
            { key: 'disabled', label: 'disabled', type: 'checkbox', value: u.disabled, help: 'Disabling signs the user out everywhere.' },
            u.provider === 'local' ? { key: 'password', label: 'new password', type: 'password', help: `Leave empty to keep the current password. ${PASSWORD_RULE}` } : null,
          ].filter(Boolean),
          submit: async (v) => {
            const patch = {};
            if (v.display_name !== u.display_name) patch.display_name = v.display_name;
            if (v.is_super_admin !== u.is_super_admin) patch.is_super_admin = v.is_super_admin;
            if (v.disabled !== u.disabled) patch.disabled = v.disabled;
            if (v.password) patch.password = v.password;
            if (!Object.keys(patch).length) return;
            await api('PATCH', `/v1/iam/users/${u.id}`, patch, { rev: u.revision });
            toast(`Updated ${u.email}`);
            reload();
          },
        }),
      }, 'Edit'),
      h('button', {
        class: 'btn small danger', title: 'Also removes their access and API tokens',
        onclick: () => undoable(u.id, u.email, async () => { await api('DELETE', `/v1/iam/users/${u.id}`); reload(); }),
      }, 'Delete'))));
  el.replaceChildren(
    h('div', { class: 'toolbar' }, h('span', { class: 'grow' }),
      h('button', {
        class: 'btn primary', onclick: () => { openForm({
          title: 'New user',
          submitLabel: 'Create',
          fields: [
            { key: 'provider', label: 'signs in with', type: 'select', value: 'local', options: providers.items.map((p) => ({ value: p.id, label: p.display_name })), onchange: canInvite ? fitNewUser : null },
            { key: 'email', label: 'email', required: true },
            { key: 'display_name', label: 'display name' },
            canInvite ? { key: 'first', label: 'first password', type: 'select', value: 'invite', onchange: fitNewUser, help: `An invitation mails a link that is valid for ${hoursText(S.settings.invite_valid_hours)}. The user sets the password with it.`,
              options: [{ value: 'invite', label: 'Mail an invitation' }, { value: 'password', label: 'Set a password now' }] } : null,
            { key: 'password', label: 'password', type: 'password', help: `Local users only. ${PASSWORD_RULE} Federated users are linked when they first sign in.` },
            { key: 'is_super_admin', label: 'super admin', type: 'checkbox' },
          ].filter(Boolean),
          submit: async (v) => {
            const invite = v.provider === 'local' && v.first === 'invite';
            const body = { provider: v.provider, email: v.email, display_name: v.display_name, is_super_admin: v.is_super_admin };
            if (invite) body.invite = true; else if (v.provider === 'local') body.password = v.password;
            await api('POST', '/v1/iam/users', body);
            toast(`${invite ? 'Invited' : 'Created'} ${v.email}`);
            reload();
          },
        }); if (canInvite) fitNewUser(null, { provider: 'local', first: 'invite' }); },
      }, 'New user')),
    h('p', { class: 'dim' }, 'At least one active super admin must always exist. The server refuses changes that would remove the last one.'),
    cards(h('table', null, h('thead', null, h('tr', null, ['Name', 'Email', 'Provider', 'Role', 'Groups', 'Last sign-in', ''].map((t) => h('th', null, t)))), h('tbody', null, rows))));
}

// refreshRoles reloads the roles the access dialog offers.
async function refreshRoles() { S.roles = (await api('GET', '/v1/iam/roles')).items; }

// openRole shows one role; custom roles can be created and edited, built-in
// ones are read-only. Permissions are grouped by what they act on.
async function openRole(role, done) {
  const { items: perms } = await api('GET', '/v1/iam/permissions');
  const readOnly = !!role?.builtin;
  const have = new Set(role?.permissions || []);
  const name = h('input', { name: 'name', placeholder: 'subnet-allocator', autocomplete: 'off', spellcheck: 'false', value: role ? role.id.replace('roles/custom.', '') : '', disabled: !!role });
  const title = h('input', { name: 'title', value: role?.title || '', disabled: readOnly, autocomplete: 'off' });
  const desc = h('textarea', { name: 'description', disabled: readOnly }, role?.description || '');
  const err = h('div');
  const groups = new Map();
  for (const p of perms) {
    const g = p.name.split('.')[1] || 'other';
    if (!groups.has(g)) groups.set(g, []);
    groups.get(g).push(p);
  }
  const boxes = [];
  const grid = [...groups].map(([g, list]) => h('fieldset', { class: 'perm-group' }, h('legend', null, g.replaceAll('_', ' ')),
    list.map((p) => {
      const box = h('input', { type: 'checkbox', name: 'permission', value: p.name, checked: have.has(p.name), disabled: readOnly });
      boxes.push(box);
      return h('label', { class: 'check', 'data-tip': p.name }, box, p.description);
    })));
  const save = h('button', { class: 'btn primary', onclick: async () => {
    err.replaceChildren();
    const permissions = boxes.filter((b) => b.checked).map((b) => b.value);
    save.disabled = true;
    try {
      if (role) await api('PATCH', `/v1/iam/roles/${encodeURIComponent(role.id)}`, { title: title.value.trim(), description: desc.value, permissions });
      else await api('POST', '/v1/iam/roles', { name: name.value.trim(), title: title.value.trim(), description: desc.value, permissions });
      modal.close();
      toast(role ? `Updated ${title.value}` : `Created ${title.value}`);
      done();
    } catch (e) { err.replaceChildren(problemBox(e)); } finally { save.disabled = false; }
  } }, role ? 'Save' : 'Create');
  openModal({ side: true, title: role ? `${readOnly ? 'Role' : 'Edit role'} ${role.title}` : 'New role',
    guard: readOnly ? null : { dirty: () => true, save: () => save.click(), saveLabel: role ? 'Save' : 'Create' },
    body: [err,
      h('div', { class: 'field' }, labelFor(name, 'id'), h('div', { class: 'ctl' }, name, h('div', { class: 'help' }, role ? 'Fixed.' : 'Becomes roles/custom.<id>; lower-case letters, digits and dashes.'))),
      h('div', { class: 'field' }, labelFor(title, 'title'), h('div', { class: 'ctl' }, title)),
      h('div', { class: 'field' }, labelFor(desc, 'description'), h('div', { class: 'ctl' }, desc)),
      h('div', { class: 'perm-groups' }, grid)],
    foot: readOnly ? [h('button', { class: 'btn', onclick: () => modal.close() }, 'Close')]
      : [h('button', { class: 'btn', onclick: () => requestClose() }, 'Cancel'), save] });
}

async function renderRoles(el) {
  await refreshRoles();
  const reload = () => refreshRoles().then(() => renderRoles(el)).catch((e) => el.replaceChildren(problemBox(e)));
  const rows = S.roles.map((r) => h('tr', null,
    h('td', null, h('b', null, r.title), ' ', r.builtin ? h('span', { class: 'badge muted' }, 'built-in') : null, h('div', { class: 'faint' }, r.description)),
    h('td', { class: 'mono dim' }, r.id),
    h('td', { class: 'dim' }, `${r.permissions.length} permission${r.permissions.length === 1 ? '' : 's'}`),
    h('td', { class: 'r' },
      h('button', { class: 'btn small', onclick: () => openRole(r, reload).catch((e) => toast(e.message, true)) }, r.builtin ? 'View' : 'Edit'),
      r.builtin ? null : h('button', { class: 'btn small danger', title: 'Refused while bindings use it',
        onclick: async () => {
          try { await api('DELETE', `/v1/iam/roles/${encodeURIComponent(r.id)}`); toast(`Deleted ${r.title}`); reload(); } catch (e) { toast(e.message, true); }
        } }, 'Delete'))));
  el.replaceChildren(
    h('div', { class: 'toolbar' }, h('span', { class: 'grow' }),
      h('button', { class: 'btn primary', onclick: () => openRole(null, reload).catch((e) => toast(e.message, true)) }, 'New role')),
    cards(h('table', null, h('thead', null, h('tr', null, ['Role', 'Id', 'Permissions', ''].map((t) => h('th', null, t)))), h('tbody', null, rows))));
}

async function renderServiceAccounts(el) {
  const { items } = await api('GET', '/v1/iam/service-accounts?limit=200');
  const reload = () => renderServiceAccounts(el).catch((e) => el.replaceChildren(problemBox(e)));
  const rows = items.map((a) => h('tr', null,
    h('td', null, h('b', null, a.name), a.managed ? [' ', managedTag()] : null),
    h('td', null, a.disabled ? h('span', { class: 'badge muted' }, 'disabled') : h('span', { class: 'ok' }, 'active')),
    h('td', { class: 'dim' }, ago(a.created_at)),
    h('td', { class: 'r' },
      h('button', { class: 'btn small', onclick: () => openTokens(`/v1/iam/service-accounts/${a.id}/tokens`, {
        title: `Tokens of ${a.name}`, intro: `Tokens act as ${a.name}, with the roles granted to it. ` }) }, 'Tokens'),
      a.managed ? null : h('button', { class: 'btn small', onclick: async () => {
        try { await api('PATCH', `/v1/iam/service-accounts/${a.id}`, { disabled: !a.disabled }, { rev: a.revision }); reload(); } catch (e) { toast(e.message, true); }
      } }, a.disabled ? 'Enable' : 'Disable'),
      a.managed ? null : h('button', { class: 'btn small danger', title: 'Also removes its role bindings and tokens',
        onclick: () => undoable(a.id, `service account ${a.name}`, async () => { await api('DELETE', `/v1/iam/service-accounts/${a.id}`); reload(); }) }, 'Delete'))));
  el.replaceChildren(
    h('div', { class: 'toolbar' }, h('span', { class: 'grow' }),
      h('button', { class: 'btn primary', onclick: () => openForm({
        title: 'New service account', submitLabel: 'Create',
        fields: [{ key: 'name', label: 'name', required: true, placeholder: 'sa-terraform', help: 'Starts with sa-; lower-case letters, digits and dashes.' }],
        submit: async (v) => { await api('POST', '/v1/iam/service-accounts', v); toast(`Created ${v.name}`); reload(); },
      }) }, 'New service account')),
    items.length
      ? cards(h('table', null, h('thead', null, h('tr', null, ['Name', 'State', 'Created', ''].map((t) => h('th', null, t)))), h('tbody', null, rows)))
      : h('div', { class: 'empty' }, 'No service accounts yet. Create one, grant it a role under Global access or on a node, then add a token for your pipeline.'));
}

async function renderGroups(el) {
  const [groups, users, providers] = await Promise.all([
    api('GET', '/v1/iam/groups'), api('GET', '/v1/iam/users?limit=500'), api('GET', '/v1/iam/identity-providers')]);
  const reload = () => renderGroups(el);
  const fed = providers.items.filter((p) => p.kind !== 'local').map((p) => p.id);
  const fields = (g = {}) => [
    { key: 'name', label: 'name', required: true, value: g.name, placeholder: 'netops' },
    { key: 'display_name', label: 'display name', value: g.display_name },
    { key: 'description', label: 'description', type: 'textarea', value: g.description },
    { key: 'members', label: 'members', type: 'textarea', placeholder: 'alice@acme.com',
      value: (g.members || []).filter((m) => m.source === 'manual').map((m) => m.email).join('\n'),
      help: 'One email per line. Members synced from an identity provider are managed there.' },
    { key: 'mappings', label: 'identity provider groups', type: 'textarea', placeholder: 'google: netops@acme.com\nentra: 3f1c…',
      value: (g.mappings || []).map((m) => `${m.provider}: ${m.external_group}`).join('\n'),
      help: `provider: group per line. Google uses the group email, Entra the group object id. Providers: ${fed.join(', ') || 'none configured'}.` },
  ];
  const toBody = (v) => {
    const byEmail = new Map(users.items.map((u) => [u.email.toLowerCase(), u.id]));
    const members = v.members.split('\n').map((x) => x.trim()).filter(Boolean).map((e) => {
      const id = byEmail.get(e.toLowerCase());
      if (!id) throw new Error(`Unknown user ${e}`);
      return id;
    });
    const mappings = v.mappings.split('\n').map((x) => x.trim()).filter(Boolean).map((l) => {
      const i = l.indexOf(':');
      if (i <= 0) throw new Error(`“${l}” must look like provider: group`);
      return { provider: l.slice(0, i).trim(), external_group: l.slice(i + 1).trim() };
    });
    return { name: v.name, display_name: v.display_name, description: v.description, members, mappings };
  };
  const rows = groups.items.map((g) => h('tr', null,
    h('td', null, h('b', null, g.name), g.display_name ? h('span', { class: 'faint' }, ` ${g.display_name}`) : null, g.managed ? [' ', managedTag()] : null),
    h('td', { class: 'dim' }, g.members.map((m) => m.email + (m.source !== 'manual' ? ` (${m.source})` : '')).join(', ') || '—'),
    h('td', { class: 'dim mono' }, g.mappings.map((m) => `${m.provider}: ${m.external_group}`).join(', ') || '—'),
    h('td', { class: 'r' }, g.managed ? null : [
      h('button', {
        class: 'btn small', onclick: () => openForm({
          title: `Edit group ${g.name}`, fields: fields(g),
          submit: async (v) => { await api('PATCH', `/v1/iam/groups/${g.id}`, toBody(v), { rev: g.revision }); toast(`Updated ${g.name}`); reload(); },
        }),
      }, 'Edit'),
      h('button', {
        class: 'btn small danger', title: 'Also removes its role bindings',
        onclick: () => undoable(g.id, `group ${g.name}`, async () => { await api('DELETE', `/v1/iam/groups/${g.id}`); reload(); }),
      }, 'Delete')])));
  el.replaceChildren(
    h('div', { class: 'toolbar' }, h('span', { class: 'grow' }),
      h('button', {
        class: 'btn primary', onclick: () => openForm({
          title: 'New group', submitLabel: 'Create', fields: fields(),
          submit: async (v) => { await api('POST', '/v1/iam/groups', toBody(v)); toast(`Created ${v.name}`); reload(); },
        }),
      }, 'New group')),
    groups.items.length
      ? cards(h('table', null, h('thead', null, h('tr', null, ['Group', 'Members', 'Identity provider groups', ''].map((t) => h('th', null, t)))), h('tbody', null, rows)))
      : h('div', { class: 'empty' }, 'No groups yet. Groups let you grant roles to teams, and can be filled from Google or Entra ID group claims.'));
}

// IDP_KINDS are the kinds an admin can add, one provider each. issuer: shown
// with this example; issuerOptional: the server derives it when empty.
const IDP_KINDS = {
  google: { label: 'Google', name: 'Google Workspace', client: '1234.apps.googleusercontent.com',
    domainsHelp: 'Workspace domains, checked against the hd claim. Empty allows any Google account.' },
  entra: { label: 'Microsoft Entra ID', name: 'Microsoft Entra ID', tenant: true },
  okta: { label: 'Okta', issuer: 'https://acme.okta.com', issuerHelp: 'Your Okta org URL, or an authorization server such as https://acme.okta.com/oauth2/default.' },
  auth0: { label: 'Auth0', issuer: 'https://acme.eu.auth0.com/', issuerHelp: 'Your Auth0 tenant domain as an https URL, with the trailing slash.' },
  keycloak: { label: 'Keycloak', issuer: 'https://sso.acme.com/realms/acme', issuerHelp: 'The realm URL. Add a groups mapper to the client to sync groups.' },
  gitlab: { label: 'GitLab', issuer: 'https://gitlab.example.com', issuerOptional: true, groups: 'groups_direct',
    issuerHelp: 'Leave empty for gitlab.com; enter the URL of a self-managed instance otherwise.' },
  oidc: { label: 'Generic OpenID Connect', issuer: 'https://idp.example.com', issuerHelp: 'Any provider with OpenID Connect discovery.' },
};

async function renderProviders(el) {
  const { items } = await api('GET', '/v1/iam/identity-providers');
  const reload = () => renderProviders(el);
  const free = Object.keys(IDP_KINDS).filter((k) => !items.some((p) => p.kind === k));
  // fields(p, kind): p is the provider being edited, or {} plus values carried over when the kind changes.
  const fields = (p, kind = p.kind) => {
    if (kind === 'local') return [{ key: 'display_name', label: 'display name', required: true, value: p.display_name }];
    const k = IDP_KINDS[kind] || IDP_KINDS.oidc;
    const upper = kind.toUpperCase();
    return [
      p.revision ? null : { key: 'kind', label: 'type', type: 'select', value: kind, options: free.map((x) => ({ value: x, label: IDP_KINDS[x].label })),
        onchange: (next, v) => addForm(next, { ...v, id: undefined, display_name: undefined, client_secret_env: undefined, issuer: undefined, groups_claim: undefined }, true) },
      p.revision ? null : { key: 'id', label: 'id', required: true, value: p.id ?? kind, help: 'Short slug used in the callback URL.' },
      { key: 'display_name', label: 'display name', required: true, value: p.display_name ?? k.name ?? k.label, help: 'Shown on the sign-in button.' },
      k.tenant ? { key: 'tenant_id', label: 'tenant id', required: true, value: p.tenant_id, placeholder: '8f2c…', help: 'The directory (tenant) id.' } : null,
      k.issuer ? { key: 'issuer', label: 'issuer', required: !k.issuerOptional, value: p.issuer, placeholder: k.issuer, help: k.issuerHelp } : null,
      { key: 'client_id', label: 'client id', required: true, value: p.client_id, placeholder: k.client || '' },
      { key: 'client_secret_env', label: 'secret env var', required: true, value: p.client_secret_env ?? `IPAM_OIDC_${upper}_SECRET`,
        help: 'Name of the server environment variable holding the client secret. The secret is never stored.' },
      { key: 'allowed_domains', label: 'allowed domains', value: (p.allowed_domains || []).join(', '),
        help: k.domainsHelp || 'Comma separated email domains; empty allows any.' },
      { key: 'groups_claim', label: 'groups claim', value: p.groups_claim || k.groups || 'groups' },
      { key: 'auto_provision', label: 'create users on first sign-in', type: 'checkbox', value: p.auto_provision ?? true },
      { key: 'enabled', label: 'enabled', type: 'checkbox', value: p.enabled ?? true },
    ].filter(Boolean);
  };
  const toBody = (v) => {
    if (!('client_id' in v)) return v;
    const b = { ...v, allowed_domains: (v.allowed_domains || '').split(',').map((x) => x.trim()).filter(Boolean) };
    for (const key of ['tenant_id', 'issuer']) if (key in b) b[key] = b[key] || null;
    return b;
  };
  const addForm = (kind, carried = {}, changed = false) => openForm({
    title: 'Add identity provider', submitLabel: 'Save', fields: fields(carried, kind), changed,
    submit: async (v) => { const c = await api('POST', '/v1/iam/identity-providers', toBody(v)); toast(`Added ${c.display_name}. Register ${c.redirect_uri} at the provider.`); reload(); },
  });
  const testResult = h('div', { class: 'help', role: 'status' });
  const rows = items.map((p) => h('tr', null,
    h('td', null, h('b', null, p.display_name), h('div', { class: 'faint mono' }, p.id), p.managed ? h('div', null, managedTag()) : null),
    h('td', null, h('span', { class: 'badge muted' }, IDP_KINDS[p.kind]?.label || p.kind)),
    h('td', null, p.kind === 'local' ? h('span', { class: 'faint' }, '—')
      : p.secret_configured ? h('span', { class: 'ok' }, 'configured') : h('span', { class: 'crit', title: `Set ${p.client_secret_env} on the server` }, `missing ${p.client_secret_env}`)),
    h('td', { class: 'mono dim' }, p.redirect_uri ? h('span', { title: 'Click to copy', style: { cursor: 'copy' }, onclick: () => copy(p.redirect_uri) }, p.redirect_uri) : '—'),
    h('td', { class: 'r' }, p.user_count),
    h('td', null, p.enabled ? h('span', { class: 'ok' }, 'Yes') : h('span', { class: 'faint' }, 'No')),
    h('td', { class: 'r' },
      p.managed ? null : h('button', {
        class: 'btn small', onclick: () => openForm({
          title: `Edit ${p.display_name}`, fields: fields(p),
          submit: async (v) => { await api('PATCH', `/v1/iam/identity-providers/${p.id}`, toBody(v), { rev: p.revision }); toast(`Updated ${p.display_name}`); reload(); },
        }),
      }, 'Edit'),
      p.kind === 'local' ? null : testButton(p.kind, testResult, false, 'Test'),
      p.kind === 'local' || p.managed ? null : h('button', {
        class: 'btn small danger',
        onclick: () => undoable(p.id, p.display_name, async () => { await api('DELETE', `/v1/iam/identity-providers/${p.id}`); reload(); }),
      }, 'Delete'))));
  el.replaceChildren(
    h('div', { class: 'toolbar' }, h('span', { class: 'grow' }),
      h('button', {
        class: 'btn primary', disabled: !free.length, title: free.length ? null : 'Every kind is configured; there is one provider per kind.',
        onclick: () => addForm(free[0]),
      }, 'Add provider')),
    h('p', { class: 'dim' }, 'Local accounts are always available, so super admins can sign in even if a federated provider is down. There is one provider per kind; Test fetches its discovery document.'),
    testResult,
    cards(h('table', null, h('thead', null, h('tr', null, ['Provider', 'Type', 'Client secret', 'Redirect URI', 'Users', 'Enabled', ''].map((t) => h('th', null, t)))), h('tbody', null, rows))));
}

async function renderRootAccess(el) {
  const pol = await api('GET', '/v1/iam/policy?resource_kind=root');
  const host = h('div', { class: 'access' });
  el.replaceChildren(
    h('p', { class: 'dim' }, 'For example, grant Editor here to let a team create orgs. Super admins always have full access and are managed under Users.'),
    host);
  paintAccess(host, { kind: 'root', name: 'everything' }, pol, true);
}


// ─── Activity (audit history) ───────────────────────────────────────────────

const VERB = {
  create: 'created', update: 'changed', delete: 'deleted', sign_in: 'signed in', sign_in_failed: 'failed to sign in',
  sign_out: 'signed out', token_created: 'created an API token', token_revoked: 'revoked an API token', mfa_enabled: 'turned on two-factor sign-in', mfa_reset: 'removed two-factor sign-in', password_reset: 'set their password by mail',
};
const KIND_LABEL = {
  org: 'org', block: 'block', stage: 'stage', subnetwork: 'subnetwork', secondary_range: 'secondary range',
  iam_binding: 'access', user: 'user', group: 'group', group_member: 'group membership', group_mapping: 'group mapping',
  identity_provider: 'identity provider', hyperscaler: 'hyperscaler', stage_type: 'stage type', subnet_type: 'subnet type',
  settings: 'settings',
};
const SECURITY = new Set(['sign_in', 'sign_in_failed', 'sign_out', 'token_created', 'token_revoked', 'mfa_enabled', 'mfa_reset', 'password_reset']);

S.act = { q: '', kind: '', action: '', actor: '', since: '7d', resource: null, request_id: '' };

const nameOf = (id) => (id && S.byId.get(id)?.name) || (id ? id.slice(0, 8) : '');

// eventSentence renders "alice changed subnetwork web" style summaries.
function eventSentence(e) {
  if (SECURITY.has(e.action)) return [h('b', null, e.actor), ' ', h('span', { class: `verb-${e.action}` }, VERB[e.action])];
  if (e.resource.kind === 'iam_binding') {
    const verb = e.action === 'create' ? 'granted' : e.action === 'delete' ? 'revoked' : 'changed';
    return [h('b', null, e.actor), ' ', h('span', { class: `verb-${e.action}` }, verb), ' ', roleTitle(e.resource.name),
      e.member ? [e.action === 'delete' ? ' from ' : ' to ', h('b', null, e.member)] : null];
  }
  if (e.resource.kind === 'group_member' && e.resource.name?.includes(' / ')) {
    const [group, user] = e.resource.name.split(' / ');
    return [h('b', null, e.actor), ' ', h('span', { class: `verb-${e.action}` }, e.action === 'delete' ? 'removed' : 'added'), ' ',
      h('b', null, user), e.action === 'delete' ? ' from group ' : ' to group ', h('b', null, group)];
  }
  return [h('b', null, e.actor), ' ', h('span', { class: `verb-${e.action}` }, VERB[e.action] || e.action), ' ',
    KIND_LABEL[e.resource.kind] || e.resource.kind, ' ', h('b', null, e.resource.name || e.resource.id)];
}

function eventWhere(e) {
  const p = e.path || {};
  const ids = [p.org_id, p.block_id, p.stage_id, p.subnetwork_id].filter(Boolean);
  const own = e.resource.kind === 'iam_binding' || e.resource.kind === 'secondary_range' ? ids : ids.slice(0, -1);
  if (e.resource.kind === 'iam_binding') {
    return own.length ? `on ${own.map(nameOf).join(' › ')}` : 'on global access';
  }
  return own.map(nameOf).join(' › ');
}

const fmtValue = (v) => (v === null || v === undefined ? '—' : typeof v === 'object' ? JSON.stringify(v) : String(v));

function eventRow(e, { compact = false } = {}) {
  const t = new Date(e.occurred_at);
  const where = eventWhere(e);
  const open = { tabindex: 0, onclick: () => openEvent(e.id), onkeydown: (ev) => { if (ev.key === 'Enter') openEvent(e.id); } };
  if (compact) {
    return h('div', { class: 'event', ...open },
      h('span', { class: 'time', title: t.toLocaleString() }, Date.now() - t < 864e5 ? ago(t) : t.toLocaleDateString()),
      h('div', null, h('div', { class: 'what' }, eventSentence(e)), where ? h('div', { class: 'where' }, where) : null),
      h('span', { class: 'fields' }, e.changes.map((c) => c.field).join(', ')));
  }
  return h('div', { class: 'event', ...open },
    h('span', { class: `ev-avatar verb-${e.action}`, 'aria-hidden': 'true' }, initials({ email: e.actor.split('@')[0] })),
    h('div', { class: 'ev-main' },
      h('div', { class: 'what' }, eventSentence(e)),
      where || e.changes.length ? h('div', { class: 'where' }, where ? h('span', null, where) : null,
        e.changes.map((c) => h('span', { class: 'field-tag' }, c.field))) : null),
    h('span', { class: 'time', title: t.toLocaleString() }, t.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })));
}

// dayLabel names a day group: "Today", "Yesterday" or the date.
function dayLabel(t) {
  const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(t).setHours(0, 0, 0, 0)) / 864e5);
  const date = t.toLocaleDateString(undefined, { weekday: 'long', month: 'long', day: 'numeric',
    ...(t.getFullYear() !== new Date().getFullYear() ? { year: 'numeric' } : {}) });
  return days === 0 ? ['Today', date] : days === 1 ? ['Yesterday', date] : [date, ''];
}

async function openEvent(id) {
  let e;
  try { e = await api('GET', `/v1/audit/${id}`); } catch (err) { toast(err.message, true); return; }
  const rows = e.action === 'update'
    ? e.changes.map((c) => h('tr', null, h('td', null, c.field), h('td', { class: 'old' }, fmtValue(c.old)), h('td', { class: 'new' }, fmtValue(c.new))))
    : Object.entries(e.after || e.before || {}).filter(([k]) => !['revision', 'updated_at'].includes(k)).map(([k, v]) =>
      h('tr', null, h('td', null, k), h('td', { class: e.action === 'delete' ? 'old' : 'new', colspan: '2' }, fmtValue(v))));
  openModal({
    side: true,
    title: 'Change',
    wide: true,
    body: [
      h('div', { class: 'what', style: { fontSize: '15px', marginBottom: '4px' } }, eventSentence(e)),
      h('div', { class: 'd-meta' },
        h('span', null, new Date(e.occurred_at).toLocaleString()),
        h('span', null, `event ${e.id}`),
        e.request_id ? h('span', { title: 'Click to copy', onclick: () => copy(e.request_id) }, `request ${e.request_id}`) : null),
      eventWhere(e) ? h('p', { class: 'dim' }, eventWhere(e)) : null,
      rows.length ? h('table', { class: 'diff' },
        h('thead', null, h('tr', null, h('th', null, 'Field'), ...(e.action === 'update' ? [h('th', null, 'Before'), h('th', null, 'After')] : [h('th', { colspan: '2' }, 'Value')]))),
        h('tbody', null, rows)) : h('div', { class: 'faint' }, 'No details recorded.'),
    ],
    foot: [
      e.request_id ? h('button', {
        class: 'btn', onclick: () => {
          modal.close();
          Object.assign(S.act, { request_id: e.request_id, resource: null, kind: '', action: '', actor: '', q: '', since: 'all' });
          setView('activity');
        },
      }, 'Other changes in this request') : null,
      h('button', { class: 'btn primary', onclick: () => requestClose() }, 'Close'),
    ].filter(Boolean),
  });
}

function auditParams(extra = {}) {
  const a = S.act;
  const p = new URLSearchParams();
  if (a.resource) {
    p.set('resource_kind', a.resource.kind);
    if (a.resource.id) p.set('resource_id', a.resource.id);
  }
  if (a.q) p.set('q', a.q);
  if (a.kind) p.set('kind', a.kind);
  if (a.action) p.set('action', a.action);
  if (a.actor) p.set('actor', a.actor);
  if (a.request_id) p.set('request_id', a.request_id);
  const days = { '24h': 1, '7d': 7, '30d': 30, '90d': 90 }[a.since];
  if (days) p.set('since', new Date(Date.now() - days * 864e5).toISOString());
  for (const [k, v] of Object.entries(extra)) p.set(k, v);
  return p;
}

// renderActivityFilters draws the sidebar lists (as in Admin) and the chips
// above the list. The two text fields are static, so typing keeps focus.
function renderActivityFilters() {
  const a = S.act;
  for (const [id, key] of [['#activity-search', 'q'], ['#activity-actor', 'actor']]) {
    if (document.activeElement !== $(id)) $(id).value = a[key];
  }
  const group = (key, label, options) => h('div', { class: 'admin-group', role: 'group', 'aria-label': label },
    h('div', { class: 'admin-group-label' }, label),
    options.map(([v, l]) => h('button', { dataset: { key, value: v }, class: a[key] === v ? 'active' : '', 'aria-pressed': String(a[key] === v) },
      key === 'action' ? h('span', { class: `act-dot verb-${v}`, 'aria-hidden': 'true' }) : null, h('span', null, l))));
  const admin = !!S.me?.is_super_admin;
  $('#activity-nav').replaceChildren(
    group('since', 'Time range', [['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days'], ['90d', 'Last 90 days'], ['all', 'All time']]),
    group('action', 'Action', [['', 'All actions'], ['create', 'Created'], ['update', 'Changed'], ['delete', 'Deleted'],
      ...(admin ? [['sign_in', 'Signed in'], ['sign_in_failed', 'Failed sign-ins'], ['token_created', 'Tokens created']] : [])]),
    group('kind', 'Kind', [['', 'All kinds'], ['org', 'Orgs'], ['block', 'Blocks'], ['stage', 'Stages'], ['subnetwork', 'Subnetworks'],
      ['secondary_range', 'Secondary ranges'], ['iam_binding', 'Access'],
      ...(admin ? [['user', 'Users & sign-ins'], ['group', 'Groups'], ['identity_provider', 'Identity providers'],
        ['hyperscaler', 'Hyperscalers'], ['settings', 'Settings']] : [])]));
  const actFilter = () => { renderActivity(); syncUrl('replace'); };
  $('#activity-filters').replaceChildren(...[
    a.resource ? h('span', { class: 'chip' }, `in ${a.resource.kind === 'root' ? 'global access' : `${a.resource.kind} ${a.resource.name}`}`,
      h('button', { title: 'Show everything', onclick: () => { a.resource = null; actFilter(); } }, '×')) : null,
    a.request_id ? h('span', { class: 'chip' }, `request ${a.request_id.slice(0, 10)}…`,
      h('button', { title: 'Clear', onclick: () => { a.request_id = ''; actFilter(); } }, '×')) : null,
    h('button', { type: 'button', class: 'btn small act-filters-btn', onclick: () => document.body.classList.add('show-filters') }, 'Filters'),
    // Phones keep the sidebar filters in a sheet; what is set shows here, each removable.
    ...[['q', 'search'], ['actor', 'person'], ['action', 'action'], ['kind', 'kind']].filter(([k]) => a[k]).map(([k, l]) => h('span', { class: 'pchip' },
      `${l}: ${a[k]}`, h('button', { title: 'Clear', 'aria-label': `Clear ${l}`, onclick: () => { a[k] = ''; actFilter(); } }, '×'))),
    a.since !== '7d' ? h('span', { class: 'pchip' }, `since: ${a.since}`,
      h('button', { title: 'Clear', 'aria-label': 'Clear time range', onclick: () => { a.since = '7d'; actFilter(); } }, '×')) : null,
    h('button', { type: 'button', class: 'btn small', onclick: openTrash }, 'Trash'),
    h('a', { class: 'btn small', href: `/v1/audit/export?${auditParams()}`, download: 'ipam-audit.ndjson', title: 'Download as NDJSON' }, 'Export'),
  ].filter(Boolean));
}

// openTrash lists deleted orgs, blocks, stages and subnetworks that can still be restored.
async function openTrash() {
  const list = h('div');
  const paint = async () => {
    let items;
    try { ({ items } = await api('GET', '/v1/trash')); } catch (e) { list.replaceChildren(problemBox(e)); return; }
    const act = (label, cls, run) => h('button', { class: `btn small ${cls}`, onclick: async (ev) => {
      ev.target.disabled = true;
      try { await run(); } catch (e) { toast(e.message, true); }
      paint();
    } }, label);
    list.replaceChildren(items.length ? cards(h('table', null,
      h('thead', null, h('tr', null, ['Deleted', 'Name', 'Range', 'By', 'Kept until', ''].map((t) => h('th', null, t)))),
      h('tbody', null, items.map((t) => h('tr', null,
        h('td', { class: 'dim' }, h('span', { class: 'badge muted' }, t.kind)),
        h('td', null, h('b', null, t.name), t.parent ? h('div', { class: 'faint' }, t.parent) : null),
        h('td', { class: 'mono' }, t.cidr || '—'),
        h('td', { class: 'dim' }, `${t.deleted_by} · ${ago(t.deleted_at)}`),
        h('td', { class: 'dim' }, new Date(t.expires_at).toLocaleDateString()),
        h('td', { class: 'r' },
          act('Restore', '', async () => { await api('POST', `/v1/trash/${t.id}/restore`); toast(`Restored ${t.name}`); await loadTree(); }),
          act('Delete now', 'danger', async () => { await api('DELETE', `/v1/trash/${t.id}`); toast(`Deleted ${t.name} for good`); })))))))
      : h('div', { class: 'faint' }, 'The trash is empty.'));
  };
  await paint(); // the list is read before the dialog opens
  openModal({ side: true, wide: true, title: 'Trash',
    body: [h('p', { class: 'dim', style: { marginTop: 0 } }, 'Deleted orgs, blocks, stages and subnetworks come back with everything below them. A restore fails if the range was allocated again meanwhile.'), list] });
}

let activitySeq = 0;

// enter: the view was just opened, so the filters wait for the list and both show up together.
async function renderActivity({ append = false, enter = false } = {}) {
  const body = $('#activity-body');
  if (!append) {
    if (!enter) renderActivityFilters(); // the list stays as it is until the new page arrives, then is replaced in one go
    S.actCursor = null;
    S.actDay = null;
  }
  const seq = ++activitySeq;
  if (!append) body.classList.toggle('enter', enter); // only the opening of the view fades the rows in, not a reload
  let page;
  try {
    page = await api('GET', `/v1/audit?${auditParams({ limit: 50, ...(append && S.actCursor ? { cursor: S.actCursor } : {}) })}`);
  } catch (e) {
    if (enter) renderActivityFilters();
    body.replaceChildren(problemBox(e));
    return;
  }
  if (seq !== activitySeq) return;
  if (enter) renderActivityFilters();
  if (!append) body.replaceChildren();
  body.querySelector('.load-more')?.remove();
  if (!page.items.length && !append) {
    body.append(h('div', { class: 'empty' }, h('h3', null, 'No activity'),
      h('p', null, 'Nothing matches these filters. Try a longer time range.')));
    return;
  }
  let list = body.lastElementChild?.querySelector('.events');
  for (const e of page.items) {
    const t = new Date(e.occurred_at);
    if (t.toDateString() !== S.actDay) {
      S.actDay = t.toDateString();
      const [name, date] = dayLabel(t);
      list = h('div', { class: 'events' });
      body.append(h('section', { class: 'act-day' }, h('h2', { class: 'day' }, name, date ? h('span', null, date) : null), list));
    }
    list.append(eventRow(e));
  }
  S.actCursor = page.next_cursor;
  if (page.next_cursor) {
    body.append(h('div', { class: 'load-more' },
      h('button', { class: 'btn', onclick: () => renderActivity({ append: true }) }, 'Load older activity')));
  }
}

// History section on the detail pane: the latest changes in this subtree.
async function historySection(node) {
  const host = h('div', { class: 'history' });
  const all = h('button', {
    class: 'btn small', onclick: () => {
      Object.assign(S.act, { resource: { kind: node.kind, id: node.id, name: node.name }, request_id: '', kind: '', action: '', actor: '', q: '', since: 'all' });
      setView('activity');
    },
  }, 'View all');
  const p = new URLSearchParams({ resource_kind: node.kind, resource_id: node.id, limit: 8 });
  try {
    const page = await api('GET', `/v1/audit?${p}`);
    host.replaceChildren(...(page.items.length ? page.items.map((e) => eventRow(e, { compact: true }))
      : [h('div', { class: 'faint' }, 'No recorded changes.')]));
  } catch (e) {
    host.replaceChildren(h('div', { class: 'faint' }, e.status === 403 ? 'You cannot see the history of this node.' : e.message));
  }
  return [h('h2', null, 'History', h('span', { class: 'faint' }, node.kind === 'secondary_range' ? 'changes to this range' : 'latest changes here and below'), ' ', all), host];
}

// ─── Dashboard (the "status" view) ──────────────────────────────────────────
// Each panel renders its own section state, so one unavailable source does
// not blank the page. (renderStatus is the status bar.)

let statusTimer = null;
let statusSeq = 0;

function stopStatusPolling() {
  clearTimeout(statusTimer);
  statusTimer = null;
}

// Polls every evaluation interval while the view is open and the tab visible.
function scheduleStatus(seconds) {
  stopStatusPolling();
  if (S.view !== 'status' || document.hidden || !S.me) return;
  statusTimer = setTimeout(renderStatusView, Math.max(10, seconds || 60) * 1000);
}

document.addEventListener('visibilitychange', () => {
  if (S.view !== 'status') return;
  if (document.hidden) stopStatusPolling();
  else renderStatusView();
});

// The dashboard combines three caller-scoped sources: /v1/status (alerts,
// closest to full, freshness), /v1/tree (live hierarchy and the figures the
// caller may count) and /v1/audit (recent changes). A source that fails
// blanks only its own panels.
let dashSel = null; // { id, kind } of the hierarchy node the allocation map shows; null = everything in view

function selectDash(n) {
  dashSel = n ? { id: n.id, kind: n.kind } : null;
  renderStatusView();
}
let dashOrg = (() => { try { return localStorage.getItem('dash.org') || ''; } catch { return ''; } })(); // '' = all orgs

function setDashOrg(id) {
  dashOrg = id;
  dashSel = null;
  S.growStatus = true; // new figures, so the bars fill again
  try { if (id) localStorage.setItem('dash.org', id); else localStorage.removeItem('dash.org'); } catch { /* per-viewer convenience only */ }
  renderStatusView();
}

// ── Panel layout. Panels sit on a 12-column grid, as in Grafana: drag a
// panel by its title bar to move it and by its corner to resize it. Panels in
// the way move down, and every panel floats up into free space above it.
// Controls show only in edit mode. Each user's layout is saved with the
// account on the server (/v1/auth/dashboard), so it follows them to any
// browser; null is the default layout: the deployment's
// (dashboard_default_layout), else the built-in one below.
const DASH_COLS = 12, DASH_ROW = 56, DASH_GAP = 16; // row pitch and gap in px; keep in step with .status-grid in app.css

// The panels a viewer may show. Those with x and y are on the default
// dashboard; the rest are offered by "Add panel".
const kpiTile = (label) => ({ id: label, w: 3, h: 3, render: (c) => (c.kpis ||= dashKpis(c.roots, c.s.alerts, c.live))[label] });
const DASH_PANELS = [
  { ...kpiTile('Total capacity'), x: 0, y: 0 },
  { ...kpiTile('IPv4 utilization'), x: 3, y: 0 },
  { ...kpiTile('IPv6 utilization'), x: 6, y: 0 },
  { ...kpiTile('Active alerts'), x: 9, y: 0 },
  // What needs attention comes first, then where the space is, then what changed.
  { id: 'Closest to full', x: 0, y: 3, w: 12, h: 8, render: (c) => statusClosest(c.s.capacity) },
  { id: 'Allocation map', x: 0, y: 11, w: 8, h: 9, render: (c) => dashMap(c.roots, c.live, c.subnets) },
  { id: 'Alerts', x: 8, y: 11, w: 4, h: 9, render: (c) => statusAlerts(c.s.alerts) },
  { id: 'Recent changes', x: 0, y: 20, w: 8, h: 7, render: (c) => dashActivity(c.audit) },
  { id: 'Stage utilization by type', x: 8, y: 20, w: 4, h: 7, render: (c) => dashStageTypes(c.roots, c.live) },
  { id: 'Links', x: 0, y: 27, w: 4, h: 3, when: (c) => c.s.links, render: (c) => statusLinks(c.s.links) },
  { id: 'Running out soonest', w: 12, h: 6, render: (c) => statusRunningOut(c.s.capacity) },
  { id: 'Utilization by org', w: 6, h: 6, render: (c) => dashOrgs(c.roots, c.live) },
  { id: 'Most free space', w: 12, h: 6, render: (c) => dashFreest(c.roots, c.live) },
  { id: 'Utilization by hyperscaler', w: 6, h: 6, render: (c) => dashHyperscalers(c.roots, c.live) },
  { id: 'Busiest stages', w: 6, h: 6, render: (c) => dashBusiest(c.roots, c.live) },
  { id: 'Stages without subnetworks', w: 6, h: 6, render: (c) => dashEmpty(c.roots, c.live, 'stage') },
  { id: 'Blocks without stages', w: 6, h: 6, render: (c) => dashEmpty(c.roots, c.live, 'block') },
  { id: 'Most active people', w: 4, h: 6, render: (c) => dashActors(c.audit) },
  { id: 'Sign-ins and tokens', w: 6, h: 6, render: (c) => dashSecurity(c.audit) },
];

let dashLayout; // undefined until loaded
let dashDefault = null; // the deployment's default layout; null: the built-in one
let dashLayoutUser = null;
let dashEdit = false;
let dashShown = []; // the layout on screen
let dashDragging = null; // the panel being moved or resized; polling waits until it is dropped
let dashAddOpen = false; // the "Add panel" drawer
let dashAddScroll = 0;

const dashNarrow = () => matchMedia('(max-width: 860px)').matches; // panels stack in one column there

// fit makes a stored or dragged position whole and keeps it on the grid.
function fit({ id, x, y, w, h: ht }) {
  w = Math.min(DASH_COLS, Math.max(2, Math.round(w) || 4));
  return { id, x: Math.min(DASH_COLS - w, Math.max(0, Math.round(x) || 0)), y: Math.max(0, Math.round(y) || 0), w, h: Math.max(2, Math.round(ht) || 4) };
}

const overlap = (a, b) => a.id !== b.id && a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

// settle places panels in reading order: each floats up until it meets one
// already placed, then moves down past any it overlaps. fixed keeps its place.
function settle(items, fixed) {
  const out = fixed ? [fixed] : [];
  for (const it of [...items].sort((a, b) => a.y - b.y || a.x - b.x)) {
    if (it.id === fixed?.id) continue;
    const n = { ...it };
    while (n.y > 0 && !out.some((o) => overlap(o, { ...n, y: n.y - 1 }))) n.y--;
    while (out.some((o) => overlap(o, n))) n.y++;
    out.push(n);
  }
  return out;
}

// arrange puts moved where it was asked to go, moves the others out of its
// way, then lets everything float up.
const arrange = (items, moved) => settle(settle(items, moved));

const sameLayout = (a, b) => a.length === b.length && a.every((n) => {
  const o = b.find((x) => x.id === n.id);
  return o && o.x === n.x && o.y === n.y && o.w === n.w && o.h === n.h;
});

async function loadDashLayout() {
  if (dashLayoutUser === S.me.id) return;
  dashLayoutUser = S.me.id;
  let r = {};
  try { r = await api('GET', '/v1/auth/dashboard'); } catch { /* the built-in layout */ }
  const ids = (l) => l?.map(({ panel, ...rest }) => ({ id: panel, ...rest })) || null;
  dashLayout = ids(r.layout);
  dashDefault = ids(r.default);
}

function saveDashLayout(items) {
  dashLayout = items;
  api('PUT', '/v1/auth/dashboard', { layout: (items || []).map(({ id, x, y, w, h: ht }) => ({ panel: id, x, y, w, h: ht })) })
    .catch((e) => toast(`Could not save the dashboard layout: ${e.message}`, true));
}

function toggleDashEdit(e) {
  dashEdit = !dashEdit;
  if (!dashEdit) dashAddOpen = false;
  $('#status-body').classList.toggle('editing', dashEdit);
  $('#status-body').classList.toggle('adding', dashAddOpen);
  e.currentTarget.textContent = dashEdit ? 'Done' : 'Edit';
  e.currentTarget.setAttribute('aria-pressed', String(dashEdit));
}

function toggleDashAdd(open = !dashAddOpen) {
  dashAddOpen = open;
  $('#status-body').classList.toggle('adding', open);
  $('.dash-add').setAttribute('aria-expanded', String(open));
  if (open) $('.dash-drawer').dispatchEvent(new Event('open'));
}

function resetDashLayout() {
  const cancel = h('button', { class: 'btn', onclick: () => requestClose() }, 'Cancel');
  openModal({
    title: 'Reset layout',
    body: h('p', null, dashDefault
      ? 'This restores the default layout set for this deployment and removes the panels you added. Your layout cannot be restored afterwards.'
      : 'This puts the default panels back in their default places and removes the panels you added. Your layout cannot be restored afterwards.'),
    foot: [cancel, h('button', { class: 'btn danger solid', onclick: () => { modal.close(); saveDashLayout(null); renderStatusView(); } }, 'Reset layout')],
  });
  cancel.focus();
}

function removeDashPanel(id) {
  if (dashShown.length < 2) { toast('Keep at least one panel on the dashboard.', true); return; }
  saveDashLayout(dashShown.filter((it) => it.id !== id));
  renderStatusView();
}

function addDashPanel(p) {
  saveDashLayout([...dashShown, fit({ ...p, x: 0, y: Math.max(0, ...dashShown.map((it) => it.y + it.h)) })]);
  renderStatusView();
}

function place(el, it) {
  for (const k of ['x', 'y', 'w', 'h']) el.style.setProperty(`--${k}`, it[k]);
}

const ARROWS = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };

function dashGrid(ctx) {
  const avail = DASH_PANELS.filter((p) => !p.when || p.when(ctx));
  const byId = new Map(avail.map((p) => [p.id, p]));
  // Panels this viewer or this UI version does not know are skipped.
  let items = settle((dashLayout || dashDefault || avail.filter((p) => p.y != null)).filter((it) => byId.has(it.id)).map(fit));
  dashShown = items;
  const els = new Map(items.map((it) => [it.id, byId.get(it.id).render(ctx)]));
  const grid = h('div', { class: 'status-grid' });
  const show = (list, skip) => {
    for (const it of list) if (it.id !== skip) place(els.get(it.id), it);
    grid.style.setProperty('--rows', Math.max(0, ...list.map((it) => it.y + it.h)));
  };
  // DOM order follows the layout, so Tab and the stacked phone view read it top to bottom.
  const commit = (next) => {
    items = dashShown = next;
    show(items);
    grid.append(...[...items].sort((a, b) => a.y - b.y || a.x - b.x).map((it) => els.get(it.id)));
    saveDashLayout(items);
    $('.dash-reset').hidden = false;
  };
  grid.append(...[...items].sort((a, b) => a.y - b.y || a.x - b.x).map((it) => els.get(it.id)));
  show(items);

  grid.addEventListener('pointerdown', (e) => {
    const el = e.target.closest('.status-panel');
    const corner = e.target.closest('.resize');
    if (!el || !dashEdit || e.button !== 0 || dashNarrow()) return; // the controls show only in edit mode (#status-body.editing)
    if (!corner && (!e.target.closest('h2') || e.target.closest('a, button:not(.grip), select, .info'))) return;
    e.preventDefault();
    const id = el.dataset.panel, start = items.find((it) => it.id === id);
    const step = (grid.clientWidth + DASH_GAP) / DASH_COLS;
    const box = { left: el.offsetLeft, top: el.offsetTop, width: el.offsetWidth, height: el.offsetHeight };
    const ghost = h('div', { class: 'dash-ghost' });
    place(ghost, start);
    grid.append(ghost);
    el.classList.add('moving');
    dashDragging = el;
    let next = items;
    const move = (ev) => {
      const dx = ev.clientX - e.clientX, dy = ev.clientY - e.clientY;
      let want;
      if (corner) {
        Object.assign(el.style, { width: `${Math.max(2 * step - DASH_GAP, box.width + dx)}px`, height: `${Math.max(2 * DASH_ROW - DASH_GAP, box.height + dy)}px` });
        want = fit({ ...start, w: Math.min(DASH_COLS - start.x, (box.width + dx + DASH_GAP) / step), h: (box.height + dy + DASH_GAP) / DASH_ROW });
      } else {
        Object.assign(el.style, { left: `${box.left + dx}px`, top: `${Math.max(0, box.top + dy)}px` });
        want = fit({ ...start, x: (box.left + dx) / step, y: (box.top + dy) / DASH_ROW });
      }
      next = arrange(items, want);
      show(next, id);
      place(ghost, next.find((it) => it.id === id));
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', up);
      ghost.remove();
      el.classList.remove('moving');
      for (const k of ['left', 'top', 'width', 'height']) el.style[k] = '';
      dashDragging = null;
      if (sameLayout(next, items)) show(items);
      else commit(next);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', up);
  });

  // On a phone the panels stack in layout order; the arrows swap a panel with its neighbour.
  grid.addEventListener('click', (e) => {
    const b = e.target.closest('.mv');
    if (!b) return;
    const order = [...items].sort((p, q) => p.y - q.y || p.x - q.x);
    const i = order.findIndex((it) => it.id === b.closest('.status-panel').dataset.panel), j = i + Number(b.dataset.dir);
    if (!order[j]) return;
    const [a, c] = [order[i], order[j]];
    commit(arrange(items.map((it) => (it.id === c.id ? fit({ ...c, x: a.x, y: a.y }) : it)), fit({ ...a, x: c.x, y: c.y })));
    $(`.status-panel[data-panel="${CSS.escape(a.id)}"] .mv[data-dir="${b.dataset.dir}"]`)?.focus();
  });

  // On the grip, the arrow keys move the panel and Shift+arrows resize it. A
  // panel that would float straight back keeps going until it passes the next one.
  grid.addEventListener('keydown', (e) => {
    const d = ARROWS[e.key];
    if (!d || !e.target.classList.contains('grip')) return;
    e.preventDefault();
    const grip = e.target, it = items.find((x) => x.id === grip.closest('.status-panel').dataset.panel);
    let next = items;
    for (let k = 1; k <= 64 && sameLayout(next, items); k++) {
      next = arrange(items, fit(e.shiftKey
        ? { ...it, w: Math.min(DASH_COLS - it.x, it.w + d[0] * k), h: it.h + d[1] * k }
        : { ...it, x: it.x + d[0] * k, y: it.y + d[1] * k }));
      if (d[0]) break; // sideways every step shows, or the edge was reached
    }
    if (sameLayout(next, items)) return;
    commit(next);
    grip.focus();
  });

  return [grid, dashDrawer(ctx, avail.filter((p) => !items.some((it) => it.id === p.id)), grid, () => items, show, commit, els)];
}

// The "Add panel" drawer slides in from the right with a live preview of each
// panel that is not on the dashboard. Drag one onto the grid to place it, or
// click it to add it at the bottom. The previews are drawn when it opens.
function dashDrawer(ctx, hidden, grid, shown, show, commit, els) {
  const fresh = { ...ctx, kpis: null }; // the headline tiles are cached per render; a preview needs its own
  const list = h('div', { class: 'dash-add-list', onscroll: (e) => { dashAddScroll = e.currentTarget.scrollTop; } });
  const empty = () => h('div', { class: 'faint' }, 'Every panel is on the dashboard.');
  const fill = () => {
    list.replaceChildren(...(hidden.length ? hidden.map((p) => {
      const view = p.render(fresh);
      view.removeAttribute('data-panel'); // the selectors for the real panel must not find the preview
      const preview = h('div', { class: 'dash-add-preview', inert: '', 'aria-hidden': 'true' }, view);
      preview.style.setProperty('--h', p.h);
      return h('button', { type: 'button', class: 'dash-add-item', 'data-add': p.id, onclick: () => addDashPanel(p) },
        h('b', null, p.id), h('span', { class: 'faint' }, PANEL_TIPS[p.id]), preview);
    }) : [empty()]));
    queueMicrotask(() => { list.scrollTop = dashAddScroll; });
  };
  const drawer = h('aside', { class: 'dash-drawer', 'aria-label': 'Add panel' },
    h('div', { class: 'm-head' }, h('span', { class: 't' }, 'Add panel'),
      h('button', { type: 'button', class: 'icon x', title: 'Close', 'aria-label': 'Close', onclick: () => toggleDashAdd(false) }, '×')),
    h('p', { class: 'faint' }, dashNarrow() ? 'Tap a panel to add it at the bottom.' : 'Drag a panel onto the dashboard, or click it to add it at the bottom.'),
    list);
  drawer.addEventListener('open', () => { if (!list.firstChild) fill(); });
  if (dashAddOpen) fill();

  // Dragging a card shows where it would land in the grid, as moving a panel does.
  list.addEventListener('pointerdown', (e) => {
    const card = e.target.closest('.dash-add-item');
    if (!card || e.button !== 0 || dashNarrow()) return;
    const p = hidden.find((x) => x.id === card.dataset.add), r = card.getBoundingClientRect();
    const ghost = h('div', { class: 'dash-ghost' }), items = shown();
    let fly = null, next = null;
    const move = (ev) => {
      const dx = ev.clientX - e.clientX, dy = ev.clientY - e.clientY;
      if (!fly) {
        if (Math.hypot(dx, dy) < 5) return; // a click, not a drag
        fly = card.cloneNode(true);
        fly.classList.add('dash-fly');
        Object.assign(fly.style, { width: `${r.width}px` });
        document.body.append(fly);
        dashDragging = fly;
      }
      Object.assign(fly.style, { left: `${r.left + dx}px`, top: `${r.top + dy}px` });
      const g = grid.getBoundingClientRect(), step = (grid.clientWidth + DASH_GAP) / DASH_COLS;
      if (ev.clientX < g.left || ev.clientX > g.right || ev.clientY < g.top) {
        next = null;
        ghost.remove();
        show(items);
        return;
      }
      // The pointer holds the panel by the middle of its title bar.
      const want = fit({ ...p, x: (ev.clientX - g.left) / step - p.w / 2, y: (ev.clientY - g.top) / DASH_ROW - 0.5 });
      next = arrange([...items, want], want);
      show(next, p.id);
      place(ghost, next.find((it) => it.id === p.id));
      if (!ghost.isConnected) grid.append(ghost);
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', up);
      if (!fly) return;
      fly.remove();
      ghost.remove();
      dashDragging = null;
      // The click that ends a drag must not also add the panel at the bottom.
      const eat = (c) => c.stopPropagation();
      window.addEventListener('click', eat, true);
      setTimeout(() => window.removeEventListener('click', eat, true));
      if (!next) { show(items); return; }
      els.set(p.id, p.render(fresh));
      hidden = hidden.filter((x) => x !== p);
      card.remove();
      if (!hidden.length) list.append(empty());
      commit(next);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', up);
  });
  return drawer;
}

// The org picker lists the orgs in the caller's tree; the status and audit
// requests are narrowed on the server, the tree on the client.
function dashOrgPick(orgs) {
  if (orgs.length < 2) return null;
  return h('label', { class: 'org-pick' }, h('span', { class: 'faint' }, 'Org'),
    h('select', { name: 'org', 'aria-label': 'Org', onchange: (e) => setDashOrg(e.target.value) },
      h('option', { value: '', selected: !dashOrg }, `All orgs (${orgs.length})`),
      orgs.map((o) => h('option', { value: o.id, selected: o.id === dashOrg }, o.name))));
}

async function renderStatusView() {
  stopStatusPolling();
  if (dashDragging) { scheduleStatus(10); return; }
  const body = $('#status-body');
  body.classList.toggle('editing', dashEdit);
  body.classList.toggle('adding', dashAddOpen);
  const seq = ++statusSeq;
  await loadDashLayout();
  if (seq !== statusSeq) return;
  const org = dashOrg;
  const q = org ? encodeURIComponent(org) : '';
  const [st, tree, audit, subnets] = await Promise.allSettled([
    api('GET', org ? `/v1/status?org_id=${q}` : '/v1/status'),
    api('GET', '/v1/tree?depth=3'),
    api('GET', org ? `/v1/audit?limit=30&resource_kind=org&resource_id=${q}` : '/v1/audit?limit=30'),
    // A selected stage is mapped by its subnetworks, which the tree does not carry.
    dashSel?.kind === 'stage' ? api('GET', `/v1/stages/${encodeURIComponent(dashSel.id)}/subnetworks?limit=500`) : null,
  ]);
  if (seq !== statusSeq || S.view !== 'status') return;
  if (dashDragging) { scheduleStatus(10); return; }
  // An org that is gone or no longer visible falls back to all orgs.
  if (org && tree.status === 'fulfilled' && !tree.value.nodes.some((n) => n.id === org)) { setDashOrg(''); return; }
  if (st.status === 'rejected') {
    const e = st.reason;
    body.replaceChildren(e.status === 404
      ? h('div', { class: 'empty' }, h('h3', null, 'The dashboard is not available on this server yet'),
        h('p', null, 'An older release answered this request. Try again in a minute.'))
      : problemBox(e));
    scheduleStatus(60);
    return;
  }
  const s = st.value;
  const allRoots = tree.status === 'fulfilled' ? tree.value.nodes : null;
  const roots = allRoots && org ? allRoots.filter((n) => n.id === org) : allRoots;
  const cap = s.capacity;
  const nothing = !(roots || []).length && !cap.closest_to_full.ipv4.length && !cap.closest_to_full.ipv6.length && !s.alerts.items.length;
  const live = { state: roots ? 'ok' : 'unavailable' };
  body.replaceChildren(
    h('div', { class: 'dash-head' }, h('div', { class: 'dash-title' }, h('h1', null, 'Dashboard'), dashOrgPick(allRoots || [])),
      statusFreshness(s.evaluation),
      h('span', { class: 'dash-tools' },
        h('button', { type: 'button', class: 'btn small dash-reset', 'data-tip': 'Put the default panels back in their default places.', hidden: !dashLayout, onclick: resetDashLayout }, 'Reset layout'),
        h('button', { type: 'button', class: 'btn small dash-add', 'aria-expanded': String(dashAddOpen), 'data-tip': 'Pick panels that are not on the dashboard yet.', onclick: () => toggleDashAdd() }, '+ Add panel'),
        S.me.demo ? null : h('button', { type: 'button', class: 'btn small dash-edit', 'aria-pressed': String(dashEdit), 'data-tip': 'Rearrange the dashboard: move, resize, remove and add panels.', onclick: toggleDashEdit }, dashEdit ? 'Done' : 'Edit'))),
    ...(nothing && s.evaluation.state !== 'unavailable'
      ? [h('div', { class: 'empty' }, h('h3', null, 'Nothing to show'), h('p', null, 'You have no access to blocks or stages yet.'))]
      : [
        ...dashGrid({ roots, live, subnets, audit, s }),
      ]));
  if (S.growStatus) { S.growStatus = false; growIn(body); }
  pollAlerts();
  scheduleStatus(s.evaluation.interval_seconds);
}

function statusFreshness(ev) {
  const replica = ev.replica_name ? `${ev.replica_name} (${ev.replica})` : ev.replica;
  const notes = [];
  if (ev.state === 'stale') notes.push('These figures are stale: the evaluator has not succeeded for more than three intervals.');
  if (ev.state === 'unavailable') notes.push('No evaluation has completed yet. Figures appear after the first run.');
  if (ev.last_run_failed) notes.push(`The last evaluation failed${ev.last_error ? `: ${ev.last_error}` : '.'} Showing the previous result.`);
  return h('div', { class: `status-fresh state-${ev.state}` },
    h('div', { 'data-tip': `Evaluated on replica ${replica}, every ${ev.interval_seconds}s.` }, h('span', { class: 'dot' }),
      ev.evaluated_at ? `Evaluated ${ago(ev.evaluated_at)}` : 'Not evaluated yet'),
    notes.map((n) => h('div', { class: 'status-note' }, n)));
}

const PANEL_TIPS = {
  'Total capacity': 'Addresses in all IP blocks you can see, per address family.',
  'IPv4 utilization': 'Share of IPv4 block space given to stages, with the free space left.',
  'IPv6 utilization': 'Share of IPv6 block space given to stages, with the free space left.',
  'Active alerts': 'How many critical and warning alerts are active, and how many subnetworks and stages you can see.',
  'Allocation map': 'Each tile is drawn at its share of the parent\'s addresses, in address order. The fill is how much of a stage its subnetworks use. Click a block\'s name to zoom in, a stage to see its subnetworks, a subnetwork to open it in the Explorer; the path above the map zooms back out.',
  'Stage utilization by type': 'All stages of one type (prod, dev, …) added up per address family: how much of them subnetworks use.',
  'Recent changes': 'The latest recorded changes you may see. Click one for the details.',
  'Closest to full': 'The ten fullest blocks and stages per address family, from the latest evaluation.',
  Alerts: 'Active alerts from the latest evaluation that concern what you can see.',
  Links: 'Shortcuts for super admins.',
  'Utilization by org': 'Per org and address family: how much of its block space is given to stages.',
  'Most free space': 'The ten blocks with the most free addresses per address family: good places for a new stage.',
  'Utilization by hyperscaler': 'Orgs added up per hyperscaler and address family: how much of their block space is given to stages.',
  'Busiest stages': 'The ten stages with the most subnetworks, with how much of each the subnetworks use.',
  'Stages without subnetworks': 'Stages nothing is allocated in yet: ready to use, or candidates to clean up.',
  'Blocks without stages': 'Blocks with no stage in them yet: unused space, or candidates to clean up.',
  'Most active people': 'Who made the most changes among the latest recorded events. Click a name to see their activity.',
  'Sign-ins and tokens': 'Sign-ins, sign-outs and API token changes among the latest recorded events.',
};
// The title bar moves the panel and the corner resizes it (see dashGrid); the
// grip does both from the keyboard.
function statusPanel(title, section, ...content) {
  const tip = PANEL_TIPS[title];
  return h('section', { class: `status-panel state-${section.state}`, 'data-panel': title },
    h('h2', null, h('button', { type: 'button', class: 'grip', 'aria-label': `Move ${title}`,
      'data-tip': 'Drag the title bar to move this panel and its corner to resize it. Arrow keys move it; Shift+arrow keys resize it.' }), title,
      tip ? h('span', { class: 'info', tabIndex: 0, role: 'img', 'aria-label': tip, 'data-tip': tip }) : null,
      section.state !== 'ok' ? h('span', { class: `state-chip ${section.state}`, 'data-tip': section.state === 'stale'
        ? 'The evaluator has not succeeded for more than three intervals; these figures may be out of date.'
        : 'This part could not be loaded.' }, section.state) : null,
      h('button', { type: 'button', class: 'mv', 'aria-label': `Move ${title} up`, 'data-dir': '-1' }, '↑'),
      h('button', { type: 'button', class: 'mv', 'aria-label': `Move ${title} down`, 'data-dir': '1' }, '↓'),
      h('button', { type: 'button', class: 'remove', 'aria-label': `Remove ${title}`, 'data-tip': 'Remove this panel. "Add panel" brings it back.', onclick: () => removeDashPanel(title) })),
    h('div', { class: 'panel-body' }, ...content),
    h('span', { class: 'resize', 'aria-hidden': 'true' }));
}

function utilBar(u, kind) {
  const sev = sevOf(u, kind);
  return [h('span', { class: `bar ${sev}` }, h('i', { style: { width: `${Math.min(100, u * 100).toFixed(1)}%` } })),
    h('span', { class: 'pct ' + sev }, pct(u))];
}

// utilRing is the headline tiles' gauge: a ring filled to the share used.
// The circle's circumference is 100, so the dash length is the percentage.
function utilRing(u, kind) {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 36 36');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', `ring ${sevOf(u, kind)}`);
  // No arc at 0%: its round caps would still draw a dot that reads as usage.
  for (const [cls, len] of [['track', 100], ...(u > 0 ? [['val', Math.min(100, u * 100)]] : [])]) {
    const c = document.createElementNS(NS, 'circle');
    for (const [k, v] of Object.entries({ cx: 18, cy: 18, r: 15.9155, class: cls, 'stroke-dasharray': `${len.toFixed(2)} 100` })) c.setAttribute(k, v);
    svg.append(c);
  }
  return svg;
}

// IPv6 free space reads better in /64 subnets; the API sends exact addresses.
function freeText(c) {
  const n = BigInt(c.available);
  if (n === 0n) return 'full';
  if (c.family !== 'ipv6') return `${fmtCount(c.available)} free`;
  const n64 = n >> 64n;
  return n64 > 0n ? `${fmtCount(n64.toString())} /64 subnets free` : `less than one /64 subnet free (${fmtCount(c.available)} addresses)`;
}

const FAMILIES = [['ipv4', 'IPv4'], ['ipv6', 'IPv6']];
const plural = (n, word) => `${n.toLocaleString('en-US')} ${word}${n === 1 ? '' : 's'}`;

// countable walks the tree and keeps, per family, the topmost nodes that
// carry figures: an org the caller reads in full counts once, otherwise its
// visible blocks, otherwise their visible stages. Nothing is counted twice
// and nothing the caller may not count is added in.
function countable(roots) {
  const sums = { ipv4: null, ipv6: null };
  const add = (c) => {
    const s = sums[c.family] || (sums[c.family] = { family: c.family, total: 0n, allocated: 0n });
    s.total += BigInt(c.total);
    s.allocated += BigInt(c.allocated);
  };
  const walk = (n) => {
    if (n.capacity_by_family) FAMILIES.forEach(([f]) => n.capacity_by_family[f] && add(n.capacity_by_family[f]));
    else if (n.capacity) add(n.capacity);
    else n.children.forEach(walk);
  };
  roots.forEach(walk);
  for (const f of Object.keys(sums)) {
    const s = sums[f];
    if (!s) continue;
    const avail = s.total - s.allocated;
    sums[f] = { family: f, total: s.total.toString(), allocated: s.allocated.toString(), available: avail.toString(),
      utilization: s.total ? Number((s.allocated * 1000000n) / s.total) / 1e6 : 0 };
  }
  return sums;
}

function nodesOf(roots, kind) {
  const out = [];
  const walk = (n) => { if (n.kind === kind) out.push(n); n.children.forEach(walk); };
  (roots || []).forEach(walk);
  return out;
}

const KPI_TIPS = {
  'Total capacity': 'Addresses in all IP blocks you can see, per address family. IPv4 and IPv6 are never added together.',
  'IPv4 utilization': 'Share of IPv4 block space given to stages. Free is block space outside every stage.',
  'IPv6 utilization': 'Share of IPv6 block space given to stages. Free space is counted in /64 subnets, the usual IPv6 subnet size.',
  'Active alerts': 'From the latest evaluation: blocks and stages over the warning or critical threshold, and blocks that overlap another org.',
};
function kpi(label, value, sub, extra) {
  return h('div', { class: 'kpi', 'data-tip': KPI_TIPS[label] || null }, h('div', { class: 'k' }, label), h('div', { class: 'v' }, value), extra || null,
    sub ? h('div', { class: 'sub faint' }, sub) : null);
}

// The headline tiles, keyed by title; each is a panel of its own, so it can be
// moved, resized and removed.
function dashKpis(roots, alerts, live) {
  const none = '—';
  const tile = (label, ...k) => statusPanel(label, live, ...k);
  if (!roots) {
    return Object.fromEntries(['Total capacity', 'IPv4 utilization', 'IPv6 utilization', 'Active alerts']
      .map((l) => [l, tile(l, kpi(l, none, 'The inventory could not be loaded.'))]));
  }
  const sums = countable(roots);
  const fam = (f, label) => {
    const c = sums[f];
    if (!c) return tile(`${label} utilization`, kpi(`${label} utilization`, none, `No ${label} space you may count.`));
    return tile(`${label} utilization`, kpi(`${label} utilization`, h('span', { class: sevOf(c.utilization, 'block') }, pct(c.utilization)),
      `${fmtCount(c.allocated)} of ${fmtCount(c.total)} in stages · ${freeText(c)}`, utilRing(c.utilization, 'block')));
  };
  const blocks = nodesOf(roots, 'block');
  const stages = nodesOf(roots, 'stage');
  const subnets = stages.reduce((n, s) => n + s.child_count, 0);
  // One tile, one sub-tile per family: the two are never added up, and
  // IPv6 also reads in /64 subnets, the unit its subnets are cut in.
  const famTotal = (f, label) => {
    const c = sums[f];
    const n = blocks.filter((b) => (b.cidr || '').includes(':') === (f === 'ipv6')).length;
    const sub = !c ? `No ${label} blocks` : [plural(n, 'block'),
      f === 'ipv6' && BigInt(c.total) >> 64n > 0n ? `${fmtCount((BigInt(c.total) >> 64n).toString())} /64 subnets` : null].filter(Boolean).join(' · ');
    return h('div', { class: 'fam' + (c ? '' : ' empty'), 'data-family': f },
      h('div', { class: 'fk' }, label), h('div', { class: 'fv' }, c ? fmtCount(c.total) : none), h('div', { class: 'sub faint' }, sub));
  };
  return {
    // No footer line: the sub-tiles count the blocks, and a 3-row tile has no room for more.
    'Total capacity': tile('Total capacity', kpi('Total capacity', h('div', { class: 'fams' }, ...FAMILIES.map(([f, label]) => famTotal(f, label))))),
    'IPv4 utilization': fam('ipv4', 'IPv4'),
    'IPv6 utilization': fam('ipv6', 'IPv6'),
    'Active alerts': tile('Active alerts', kpi('Active alerts',
      h('span', { class: 'alert-counts' },
        h('span', { class: alerts.counts.critical ? 'crit' : '' }, alerts.counts.critical, h('small', null, ' critical')),
        h('span', { class: alerts.counts.warning ? 'warn' : '' }, alerts.counts.warning, h('small', null, ' warning'))),
      `${plural(subnets, 'subnetwork')} in ${plural(stages.length, 'stage')}`)),
  };
}

// dashPath returns the nodes from a root down to id, or null.
function dashPath(roots, id) {
  for (const n of roots) {
    if (n.id === id) return [n];
    const rest = dashPath(n.children, id);
    if (rest) return [n, ...rest];
  }
  return null;
}

// ── Allocation map: a parent's address space laid out like a buddy
// allocator. Each region is split in halves (across its longer side) until it
// is exactly one child, holds no child, or gets too small to draw, so a
// tile's area is proportional to its share of the parent and its position
// follows the addresses.
const MAP_W = 300, MAP_H = 100, MAP_MIN = 3; // keep MAP_W / MAP_H in step with .block-map's aspect-ratio

function mapTiles(cidr, children) {
  const p = parseCidr(cidr);
  const items = children.filter((c) => c.cidr).map((c) => ({ node: c, ...parseCidr(c.cidr) }));
  const tiles = [];
  const go = (n, len, x, y, w, hh, inside) => {
    const exact = inside.find((s) => s.len === len && s.n === n);
    if (exact) return tiles.push({ type: 'item', s: exact, x, y, w, h: hh });
    if (!inside.length) return tiles.push({ type: 'gap', len, x, y, w, h: hh });
    if (w < MAP_MIN || hh < MAP_MIN || len >= p.bits) return tiles.push({ type: 'mixed', count: inside.length, len, x, y, w, h: hh });
    const half = 1n << BigInt(p.bits - len - 1);
    const lo = inside.filter((s) => s.n < n + half), hi = inside.filter((s) => s.n >= n + half);
    if (w >= hh) {
      go(n, len + 1, x, y, w / 2, hh, lo);
      go(n + half, len + 1, x + w / 2, y, w / 2, hh, hi);
    } else {
      go(n, len + 1, x, y, w, hh / 2, lo);
      go(n + half, len + 1, x, y + hh / 2, w, hh / 2, hi);
    }
  };
  go(p.n, p.len, 0, 0, MAP_W, MAP_H, items);
  return tiles;
}

// blockMap draws one parent (a block with its stages, or a stage with its
// subnetworks). Without the parent's figures the caller may not see every
// child, so the gaps are unknown rather than free. scale is the share of the
// panel's width the map gets, so labels appear only where they fit.
function blockMap(parent, children, scale) {
  const gap = parent.capacity ? 'free' : 'unknown';
  const word = parent.kind === 'stage' ? 'subnetwork' : 'stage';
  const box = (t) => ({ left: `${(t.x / MAP_W) * 100}%`, top: `${(t.y / MAP_H) * 100}%`, width: `${(t.w / MAP_W) * 100}%`, height: `${(t.h / MAP_H) * 100}%` });
  const big = (t) => t.w * scale >= 36 && t.h * scale >= 24;
  return h('div', { class: 'block-map' }, mapTiles(parent.cidr, children).map((t) => {
    if (t.type === 'gap') {
      return h('div', { class: `tile ${gap}`, style: box(t), title: `${gap === 'free' ? 'Free' : 'Not visible to you'}: a /${t.len}` },
        big(t) ? h('span', { class: 'tl' }, gap === 'free' ? `free /${t.len}` : 'not visible') : null);
    }
    if (t.type === 'mixed') {
      return h('div', { class: 'tile mixed', style: box(t), title: `${plural(t.count, `small ${word}`)} in a /${t.len}` });
    }
    const n = t.s.node, c = n.capacity, sev = c ? sevOf(c.utilization) : '';
    const zoom = n.kind === 'stage';
    const go = zoom ? () => selectDash(n) : () => openInExplorer(n.id);
    const what = zoom ? 'show its subnetworks' : 'open in Explorer';
    return h('div', {
      class: `tile stage ${word === 'subnetwork' ? 'subnet' : ''} ${sev}`, style: box(t), tabIndex: 0, role: 'button',
      title: `${n.name}  ${n.cidr}${c ? `  ${pct(c.utilization)} in subnetworks` : ''} — ${what}`,
      'aria-label': `${n.name} ${n.cidr}${c ? `, ${pct(c.utilization)} in subnetworks` : ''}: ${what}`,
      onclick: go,
      onkeydown: (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); go(); } },
    }, c ? h('i', { class: 'fill', style: { height: `${Math.min(100, c.utilization * 100).toFixed(1)}%` } }) : null,
    big(t) ? h('span', { class: 'tl' }, h('b', null, n.name), h('span', null, n.cidr), c ? h('span', null, pct(c.utilization)) : null) : null);
  }));
}

function mapSummary(n) {
  return n.capacity ? h('span', { class: 'faint' }, `${pct(n.capacity.utilization)} in ${n.kind === 'stage' ? 'subnetworks' : 'stages'} · ${freeText(n.capacity)}`) : null;
}

// The map follows the hierarchy selection: a stage shows its subnetworks, a
// block its stages, an org (or nothing selected) every block in it, each
// as a small map of its own since blocks need not be adjacent.
function dashMap(roots, live, subnets) {
  if (!roots) return statusPanel('Allocation map', live, h('div', { class: 'faint' }, 'The inventory could not be loaded.'));
  const path = dashSel ? dashPath(roots, dashSel.id) : null;
  if (!path) dashSel = null;
  const sel = path ? path[path.length - 1] : null;
  // The map is its own navigation: the path zooms back out, a block's name or
  // a stage tile zooms in.
  const crumb = (label, n) => h('a', { class: 'crumb', href: '#', onclick: (e) => { e.preventDefault(); selectDash(n); } }, label);
  const head = h('div', { class: 'map-head' },
    h('span', { class: 'map-title' }, sel
      ? [crumb('Everything', null), path.map((n, i) => [' / ', i < path.length - 1 ? crumb(n.name, n) : h('b', null, n.name)])]
      : 'Everything in view',
    sel?.cidr ? h('span', { class: 'cidr faint' }, ` ${sel.cidr}`) : null),
    sel ? mapSummary(sel) : null,
    sel ? h('a', { class: 'more', onclick: () => openInExplorer(sel.id) }, 'Open in Explorer →') : null);
  let content, unknown = sel && !sel.capacity;
  if (sel?.kind === 'stage') {
    if (subnets.status === 'rejected' || !subnets.value) {
      content = h('div', { class: 'faint' }, subnets.status === 'rejected' ? subnets.reason.message : 'Loading…');
    } else {
      const items = subnets.value.items.map((x) => ({ id: x.id, name: x.name, cidr: x.cidr }));
      content = items.length ? blockMap(sel, items, 1) : h('div', { class: 'faint' }, 'This stage has no subnetworks yet.');
    }
  } else if (sel?.kind === 'block') {
    content = blockMap(sel, sel.children, 1);
  } else {
    const blocks = nodesOf(sel ? [sel] : roots, 'block').filter((b) => b.cidr);
    unknown = blocks.some((b) => !b.capacity);
    content = blocks.length
      ? h('div', { class: 'map-multi' }, blocks.map((b) => h('div', { class: 'map-cell' },
        h('a', { class: 'map-cell-head', title: 'Show this block', onclick: () => selectDash(b) },
          h('b', null, b.name), h('span', { class: 'cidr faint' }, ` ${b.cidr}`), b.capacity ? h('span', { class: `pct ${sevOf(b.capacity.utilization, 'block')}` }, pct(b.capacity.utilization)) : null),
        blockMap(b, b.children, 0.5))))
      : h('div', { class: 'faint' }, 'No blocks you can see.');
  }
  const legend = h('div', { class: 'map-legend faint' },
    h('span', null, h('i', { class: 'sw stage' }), sel?.kind === 'stage' ? 'subnetwork' : 'stage (fill = used by subnetworks)'),
    !sel || sel.capacity ? h('span', { 'data-tip': 'Space in the parent that no child uses yet.' }, h('i', { class: 'sw free' }), 'free') : null,
    unknown ? h('span', { 'data-tip': 'Space whose use you may not see, because your access starts below this level.' }, h('i', { class: 'sw unknown' }), 'not visible to you') : null,
    h('span', { 'data-tip': 'Warning threshold (Admin → Global settings).' }, h('i', { class: 'sw warn' }), `≥ ${pct(S.warn)}`),
    h('span', { 'data-tip': 'Critical threshold (Admin → Global settings).' }, h('i', { class: 'sw crit' }), `≥ ${pct(S.crit)}`));
  return statusPanel('Allocation map', live, head, content, legend);
}

// Stage utilization summed per stage type and family, over the stages whose
// figures the caller may count.
function dashStageTypes(roots, live) {
  const by = new Map();
  for (const s of nodesOf(roots, 'stage')) {
    if (!s.capacity) continue;
    const key = `${s.name}\u0000${s.capacity.family}`;
    const a = by.get(key) || { type: s.name, family: s.capacity.family, total: 0n, allocated: 0n, n: 0 };
    a.total += BigInt(s.capacity.total);
    a.allocated += BigInt(s.capacity.allocated);
    a.n++;
    by.set(key, a);
  }
  const bars = [...by.values()].sort((a, b) => a.type.localeCompare(b.type) || a.family.localeCompare(b.family)).map((a) => {
    const u = a.total ? Number((a.allocated * 1000000n) / a.total) / 1e6 : 0;
    const sev = sevOf(u);
    return h('div', { class: 'vbar', title: `${a.type} (${a.family === 'ipv4' ? 'IPv4' : 'IPv6'}): ${a.n} stage${a.n === 1 ? '' : 's'}, ${pct(u)} in subnetworks` },
      h('span', { class: `pct ${sev}` }, pct(u)),
      h('span', { class: 'col' }, h('i', { class: sev, style: { height: `${Math.max(1, Math.min(100, u * 100)).toFixed(1)}%` } })),
      h('span', { class: 'lbl' }, a.type), h('span', { class: 'lbl faint' }, a.family === 'ipv4' ? 'IPv4' : 'IPv6'));
  });
  return statusPanel('Stage utilization by type', live,
    bars.length ? h('div', { class: 'vbars' }, bars) : h('div', { class: 'faint' }, 'No stages you may count.'));
}

// eventRows lists audit events for a panel, or null when there are none.
function eventRows(items, where) {
  return items.length ? h('div', { class: 'dash-activity' }, items.map((e) => h('a', { class: 'status-row link', onclick: () => openEvent(e.id) },
    h('span', { class: 'when faint', title: new Date(e.occurred_at).toLocaleString() }, ago(e.occurred_at)),
    h('span', { class: 'name' }, eventSentence(e)),
    where ? h('span', { class: 'where faint' }, eventWhere(e)) : null,
    h('span', { class: `act-chip verb-${e.action}` }, e.action.replace(/_/g, ' '))))) : null;
}

function dashActivity(audit) {
  if (audit.status === 'rejected') {
    return statusPanel('Recent changes', { state: 'unavailable' }, h('div', { class: 'faint' }, audit.reason.message));
  }
  // Sign-ins and tokens are in Activity; this panel is about changes.
  const items = audit.value.items.filter((e) => !SECURITY.has(e.action)).slice(0, 8);
  return statusPanel('Recent changes', { state: 'ok' }, eventRows(items, true) || h('div', { class: 'faint' }, 'Nothing recorded yet.'),
    h('a', { class: 'more', onclick: () => setView('activity') }, 'All activity →'));
}

function statusAlerts(sec) {
  const rank = { critical: 0, warning: 1 };
  const items = [...sec.items].sort((a, b) => (rank[a.labels.severity] ?? 2) - (rank[b.labels.severity] ?? 2));
  return statusPanel('Alerts', sec,
    h('div', { class: 'status-counts' }, h('span', { class: 'crit' }, `${sec.counts.critical} critical`), ' · ',
      h('span', { class: 'warn' }, `${sec.counts.warning} warning`)),
    items.length ? items.map((a) => h('div', { class: 'status-row' },
      h('span', { class: a.labels.severity === 'critical' ? 'crit' : 'warn' }, a.labels.severity),
      h('span', { class: 'name dim', title: a.annotations.summary }, a.annotations.summary),
      h('span', { class: 'faint' }, ago(a.startsAt))))
      : h('div', { class: 'faint' }, 'No active alerts.'),
    sec.counts.critical + sec.counts.warning > items.length ? h('button', { class: 'btn small', type: 'button', onclick: openAlerts }, 'Show all alerts') : null);
}

function statusClosest(cap) {
  const list = (items) => (items.length ? items.map((it) => {
    const node = it.path[it.path.length - 1];
    return h('a', { class: 'status-row link', title: 'Open in Explorer', onclick: () => openInExplorer(node.id) },
      h('span', { class: `kind k-${it.level}` }, KINDS[it.level].badge),
      h('span', { class: 'name' }, h('span', { class: 'par' }, it.path.slice(0, -1).map((p) => `${p.name} / `).join('')), h('span', { class: 'last' }, node.name), ' ', h('span', { class: 'cidr faint' }, cidrText(node.cidr))),
      ...utilBar(it.capacity.utilization, it.level), h('span', { class: 'free faint' }, freeText(it.capacity)));
  }) : h('div', { class: 'faint' }, 'No blocks or stages.'));
  return statusPanel('Closest to full', cap,
    h('div', { class: 'status-cols' },
      h('div', null, h('h3', null, 'IPv4'), list(cap.closest_to_full.ipv4)),
      h('div', null, h('h3', null, 'IPv6'), list(cap.closest_to_full.ipv6))));
}

// statusRunningOut lists the nodes whose forecast ends soonest; it is empty
// until a block or stage has 14 days of history and a growing trend.
function statusRunningOut(cap) {
  const list = (items) => (items.length ? items.map((it) => {
    const node = it.path[it.path.length - 1];
    return h('a', { class: 'status-row link', title: 'Open in Explorer', onclick: () => openInExplorer(node.id) },
      h('span', { class: `kind k-${it.level}` }, KINDS[it.level].badge),
      h('span', { class: 'name' }, h('span', { class: 'par' }, it.path.slice(0, -1).map((p) => `${p.name} / `).join('')), h('span', { class: 'last' }, node.name), ' ', h('span', { class: 'cidr faint' }, cidrText(node.cidr))),
      h('span', { class: 'free faint' }, `full ${it.capacity.forecast.exhausts_at}`));
  }) : h('div', { class: 'faint' }, 'Nothing is forecast to fill up.'));
  return statusPanel('Running out soonest', cap,
    h('div', { class: 'status-cols' },
      h('div', null, h('h3', null, 'IPv4'), list(cap.running_out_soonest.ipv4)),
      h('div', null, h('h3', null, 'IPv6'), list(cap.running_out_soonest.ipv6))));
}

// Super admins only: the details live in views that already exist.
function statusLinks(links) {
  return statusPanel('Links', { state: 'ok' },
    h('a', { class: 'status-row link', href: links.failed_sign_ins }, h('span', { class: 'name' }, 'Failed sign-ins, last 24 hours'),
      h('span', { class: 'faint' }, 'Activity')),
    h('a', { class: 'status-row link', href: '/readyz', target: '_blank', rel: 'noopener' },
      h('span', { class: 'name' }, 'Readiness checks (database, migrations)'), h('span', { class: 'faint' }, '/readyz')));
}

// ── Panels not on the default dashboard ("Add panel").
const pathName = (roots, n) => (dashPath(roots, n.id) || [n]).map((p) => p.name).join(' / ');
const unloaded = (title) => statusPanel(title, { state: 'unavailable' }, h('div', { class: 'faint' }, 'The inventory could not be loaded.'));

// groupRows draws one utilization row per group and family; groups are
// [name, nodes, onclick] and each is counted with countable.
function groupRows(groups) {
  return groups.flatMap(([name, nodes, go]) => {
    const sums = countable(nodes);
    return FAMILIES.filter(([f]) => sums[f]).map(([f, label]) => h('a', { class: 'status-row link', title: go ? 'Open in Explorer' : null, onclick: go },
      h('span', { class: 'name' }, name, ' ', h('span', { class: 'faint' }, label)),
      ...utilBar(sums[f].utilization, 'block'), h('span', { class: 'free faint' }, freeText(sums[f]))));
  });
}

function dashOrgs(roots, live) {
  if (!roots) return unloaded('Utilization by org');
  const rows = groupRows(nodesOf(roots, 'org').map((o) => [o.name, [o], () => openInExplorer(o.id)]));
  return statusPanel('Utilization by org', live, rows.length ? rows : h('div', { class: 'faint' }, 'No org space you may count.'));
}

function dashHyperscalers(roots, live) {
  if (!roots) return unloaded('Utilization by hyperscaler');
  const by = Map.groupBy(nodesOf(roots, 'org'), (o) => o.tag || 'No hyperscaler');
  const rows = groupRows([...by].sort(([a], [b]) => a.localeCompare(b)).map(([tag, orgs]) => [tag, orgs, null]));
  return statusPanel('Utilization by hyperscaler', live, rows.length ? rows : h('div', { class: 'faint' }, 'No org space you may count.'));
}

function dashBusiest(roots, live) {
  if (!roots) return unloaded('Busiest stages');
  const top = nodesOf(roots, 'stage').filter((s) => s.child_count).sort((a, b) => b.child_count - a.child_count).slice(0, 10);
  return statusPanel('Busiest stages', live,
    top.length ? top.map((s) => h('a', { class: 'status-row link', title: 'Open in Explorer', onclick: () => openInExplorer(s.id) },
      h('span', { class: 'name' }, pathName(roots, s), ' ', h('span', { class: 'cidr faint' }, plural(s.child_count, 'subnetwork'))),
      ...(s.capacity ? utilBar(s.capacity.utilization, 'stage') : [])))
      : h('div', { class: 'faint' }, 'No stage you can see has subnetworks yet.'));
}

function dashFreest(roots, live) {
  if (!roots) return unloaded('Most free space');
  const blocks = nodesOf(roots, 'block').filter((b) => b.capacity);
  const list = (f) => {
    const top = blocks.filter((b) => b.capacity.family === f)
      .sort((a, b) => Number(BigInt(b.capacity.available) - BigInt(a.capacity.available))).slice(0, 10);
    return top.length ? top.map((b) => h('a', { class: 'status-row link', title: 'Open in Explorer', onclick: () => openInExplorer(b.id) },
      h('span', { class: 'kind k-block' }, KINDS.block.badge),
      h('span', { class: 'name' }, pathName(roots, b), ' ', h('span', { class: 'cidr faint' }, cidrText(b.cidr))),
      h('span', { class: 'free faint' }, freeText(b.capacity))))
      : h('div', { class: 'faint' }, 'No blocks you may count.');
  };
  return statusPanel('Most free space', live,
    h('div', { class: 'status-cols' }, FAMILIES.map(([f, label]) => h('div', null, h('h3', null, label), list(f)))));
}

// dashEmpty lists the blocks or stages nothing is allocated in yet. Limited
// nodes are left out: their children may just be hidden from the caller.
function dashEmpty(roots, live, kind) {
  const [title, none] = kind === 'stage'
    ? ['Stages without subnetworks', 'Every stage you can see has subnetworks.']
    : ['Blocks without stages', 'Every block you can see has stages.'];
  if (!roots) return unloaded(title);
  const empty = nodesOf(roots, kind).filter((n) => !n.child_count && !n.limited);
  return statusPanel(title, live,
    empty.length ? empty.map((n) => h('a', { class: 'status-row link', title: 'Open in Explorer', onclick: () => openInExplorer(n.id) },
      h('span', { class: `kind k-${kind}` }, KINDS[kind].badge),
      h('span', { class: 'name' }, pathName(roots, n), ' ', h('span', { class: 'cidr faint' }, n.cidr))))
      : h('div', { class: 'faint' }, none));
}

function dashActors(audit) {
  if (audit.status === 'rejected') {
    return statusPanel('Most active people', { state: 'unavailable' }, h('div', { class: 'faint' }, audit.reason.message));
  }
  const by = Map.groupBy(audit.value.items.filter((e) => !SECURITY.has(e.action)), (e) => e.actor);
  const top = [...by].sort((a, b) => b[1].length - a[1].length).slice(0, 8);
  return statusPanel('Most active people', { state: 'ok' },
    top.length ? top.map(([actor, evs]) => h('a', { class: 'status-row link', title: 'Show their activity',
      onclick: () => { S.act.actor = actor; setView('activity'); } },
    h('span', { class: 'name' }, actor), h('span', { class: 'faint' }, `${plural(evs.length, 'change')} · last ${ago(evs[0].occurred_at)}`)))
      : h('div', { class: 'faint' }, 'Nothing recorded yet.'));
}

function dashSecurity(audit) {
  if (audit.status === 'rejected') {
    return statusPanel('Sign-ins and tokens', { state: 'unavailable' }, h('div', { class: 'faint' }, audit.reason.message));
  }
  const items = audit.value.items.filter((e) => SECURITY.has(e.action)).slice(0, 8);
  return statusPanel('Sign-ins and tokens', { state: 'ok' }, eventRows(items, false) || h('div', { class: 'faint' }, 'None among the latest recorded events.'),
    h('a', { class: 'more', onclick: () => setView('activity') }, 'All activity →'));
}

function openInExplorer(id) {
  if (S.byId.has(id) || S.lazy) { select(id); return; }
  setView('tree');
  toast('That node is not loaded in Explorer yet; press r to refresh.', true);
}

// ─── Routing ────────────────────────────────────────────────────────────────
// Every view has a real path, so reloads, shared links and the browser's back
// and forward buttons land where you were:
//   /explorer/<kind>/<id>   /dashboard   /activity?<filters>   /admin/<tab>
//   /api   /api/op/<operationId>   /api/schema/<name>
// Keep the top-level paths in step with UIRoutes in internal/httpapi/server.go.

const ACT_SINCE = ['24h', '7d', '30d', '90d', 'all'];
const ACT_ACTIONS = ['create', 'update', 'delete'];
const ACT_ADMIN_ACTIONS = ['sign_in', 'sign_in_failed', 'token_created'];
const ACT_KEYS = ['q', 'kind', 'action', 'actor', 'request_id'];
const UI_PATH = /^\/(explorer|dashboard|activity|admin|api)(\/|$)/;

function routeOf() {
  switch (S.view) {
    case 'status': return '/dashboard';
    case 'admin': return narrow() && !document.body.classList.contains('show-admin-page') ? '/admin' : `/admin/${S.tab}`;
    case 'api':
      if (API.sel.type === 'op') return `/api/op/${encodeURIComponent(API.sel.id)}`;
      if (API.sel.type === 'schema') return `/api/schema/${encodeURIComponent(API.sel.name)}`;
      return '/api';
    case 'activity': {
      const a = S.act;
      const p = new URLSearchParams();
      for (const k of ACT_KEYS) if (a[k]) p.set(k, a[k]);
      if (a.since !== '7d') p.set('since', a.since);
      if (a.resource) {
        p.set('resource_kind', a.resource.kind);
        if (a.resource.id) p.set('resource_id', a.resource.id);
      }
      return p.size ? `/activity?${p}` : '/activity';
    }
    default: {
      const n = S.selected && S.byId.get(S.selected);
      const q = treeFilterQuery();
      return (n ? `/explorer/${n.kind.replace('_', '-')}/${n.id}` : '/explorer') + (q.size ? `?${q}` : '');
    }
  }
}

// syncUrl writes the current state to the address bar. 'push' adds a history
// entry (you went somewhere); 'replace' rewrites the current one (a filter,
// a keyboard step, or tidying up a path that was just opened).
function syncUrl(mode = 'push') {
  if (!S.routed) return;
  const url = routeOf();
  if (url !== location.pathname + location.search) history[mode === 'replace' ? 'replaceState' : 'pushState'](null, '', url);
}

function readActivityQuery(q) {
  const actions = S.me.is_super_admin ? [...ACT_ACTIONS, ...ACT_ADMIN_ACTIONS] : ACT_ACTIONS;
  const get = (k) => q.get(k) || '';
  Object.assign(S.act, {
    q: get('q'), kind: get('kind'), actor: get('actor'), request_id: get('request_id'),
    action: actions.includes(get('action')) ? get('action') : '',
    since: ACT_SINCE.includes(get('since')) ? get('since') : '7d',
    resource: null,
  });
  const kind = get('resource_kind'), id = get('resource_id');
  if (kind) S.act.resource = { kind, id: id || undefined, name: (id && S.byId.get(id)?.name) || id.slice(0, 8) };
}

// applyRoute shows what the address bar names. "/" and paths that name
// nothing the caller can see go home, to the dashboard.
function applyRoute() {
  // Links from before path routing used the hash: /#activity?… and /#api/….
  if (/^#(activity|api)\b/.test(location.hash)) history.replaceState(null, '', '/' + location.hash.slice(1));
  S.routed = true;
  const [top, a, b] = location.pathname.split('/').filter(Boolean).map((x) => { try { return decodeURIComponent(x); } catch { return x; } });
  if (top === 'dashboard') return setView('status', { url: 'replace' });
  else if (top === 'activity') { readActivityQuery(new URLSearchParams(location.search)); return setView('activity', { url: 'replace' }); }
  else if (top === 'admin' && canAdmin()) {
    if (adminIds().includes(a)) S.tab = a;
    document.body.classList.toggle('show-admin-page', adminIds().includes(a)); // a phone shows the list for /admin
    return setView('admin', { url: 'replace' });
  }
  else if (top === 'api') {
    API.sel = a === 'op' && b ? { type: 'op', id: b } : a === 'schema' && b ? { type: 'schema', name: b } : { type: 'overview' };
    document.body.classList.toggle('show-api-page', !!(a && b)); // a phone shows the list for /api
    return setView('api', { url: 'replace' });
  } else if (top === 'explorer' && S.byId.has(b)) return select(b, { url: 'replace' });
  else if (top === 'explorer') return setView('tree', { url: 'replace' });
  else return setView('status', { url: 'replace' }); // "/" and unknown paths: home is the dashboard
}

function navigate(url) {
  history.pushState(null, '', url);
  applyRoute();
}

// ─── API reference ──────────────────────────────────────────────────────────
// Renders /openapi.json: the endpoints grouped by tag, and every component
// schema, so scripts can be written against the same contract the UI uses.
// Each entry has its own path (/api/op/<operationId>, /api/schema/<name>).

const METHODS = ['get', 'post', 'put', 'patch', 'delete'];
const API = { spec: null, ops: [], sel: { type: 'overview' }, filter: '' };

// A small Markdown subset for the descriptions in the spec: headings, fenced
// code, tables, lists, paragraphs, and `code`, **bold** and *italic* inline.
function mdInline(text) {
  return text.split(/(`[^`]+`|\*\*[^*]+\*\*|\*[^*\s][^*]*\*)/).filter(Boolean).map((t) => {
    if (t.startsWith('`')) return h('code', null, t.slice(1, -1));
    if (t.startsWith('**')) return h('b', null, t.slice(2, -2));
    if (t.length > 2 && t.startsWith('*')) return h('i', null, t.slice(1, -1));
    return t;
  });
}

function md(text) {
  if (!text) return null;
  const lines = text.replace(/\s+$/, '').split('\n');
  const out = [];
  const cells = (l) => l.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, '|'));
  const isList = (l) => /^\s*([*-]|\d+\.)\s/.test(l);
  for (let i = 0; i < lines.length;) {
    const l = lines[i];
    if (!l.trim()) { i++; continue; }
    if (l.startsWith('```')) {
      const code = [];
      for (i++; i < lines.length && !lines[i].startsWith('```'); i++) code.push(lines[i]);
      i++;
      out.push(h('pre', { class: 'code' }, code.join('\n')));
    } else if (/^#{1,6}\s/.test(l)) {
      out.push(h('h4', { class: 'md-h' }, mdInline(l.replace(/^#+\s*/, ''))));
      i++;
    } else if (l.trim().startsWith('|') && /^\s*\|[-:| ]+\|\s*$/.test(lines[i + 1] || '')) {
      const head = cells(l);
      const rows = [];
      for (i += 2; i < lines.length && lines[i].trim().startsWith('|'); i++) rows.push(cells(lines[i]));
      out.push(h('div', { class: 'table-wrap' }, h('table', { class: 'md-table' },
        h('thead', null, h('tr', null, head.map((c) => h('th', null, mdInline(c))))),
        h('tbody', null, rows.map((r) => h('tr', null, r.map((c) => h('td', null, mdInline(c)))))))));
    } else if (isList(l)) {
      const ordered = /^\s*\d+\./.test(l);
      const items = [];
      for (; i < lines.length && (isList(lines[i]) || (lines[i].trim() && /^\s{2,}/.test(lines[i]) && items.length)); i++) {
        if (isList(lines[i])) items.push(lines[i].replace(/^\s*([*-]|\d+\.)\s+/, ''));
        else items[items.length - 1] += ' ' + lines[i].trim();
      }
      out.push(h(ordered ? 'ol' : 'ul', { class: 'md-list' }, items.map((t) => h('li', null, mdInline(t)))));
    } else {
      const para = [];
      for (; i < lines.length && lines[i].trim() && !lines[i].startsWith('```') && !/^#{1,6}\s/.test(lines[i]) && !isList(lines[i]) && !lines[i].trim().startsWith('|'); i++) para.push(lines[i].trim());
      out.push(h('p', null, mdInline(para.join(' '))));
    }
  }
  return h('div', { class: 'md' }, out);
}

function apiRef(ref) {
  let cur = API.spec;
  for (const part of ref.replace(/^#\//, '').split('/')) cur = cur?.[part.replace(/~1/g, '/').replace(/~0/g, '~')];
  return cur;
}
const deref = (x) => (x && x.$ref ? deref(apiRef(x.$ref)) : x);
const refName = (ref) => ref.split('/').pop();

async function loadSpec() {
  if (API.spec) return;
  const r = await fetch('/openapi.json', { headers: { Accept: 'application/json' } });
  if (!r.ok) throw new Error(`Could not load the API description (HTTP ${r.status}).`);
  API.spec = await r.json();
  API.ops = [];
  for (const [path, item] of Object.entries(API.spec.paths || {})) {
    for (const method of METHODS) {
      const op = item[method];
      if (!op) continue;
      API.ops.push({
        id: op.operationId || `${method}-${path}`, method, path, op,
        params: [...(item.parameters || []), ...(op.parameters || [])].map(deref),
        tag: (op.tags || ['other'])[0],
      });
    }
  }
}

function setApiSel(sel) {
  API.sel = sel;
  document.body.classList.add('show-api-page');
  syncUrl();
  paintApiNav();
  paintApiBody();
  $('#api-body').scrollTop = 0;
}

async function renderApiView() {
  const body = $('#api-body');
  try {
    await loadSpec();
  } catch (e) {
    body.replaceChildren(problemBox(e));
    return;
  }
  if (S.view !== 'api') return;
  paintApiNav();
  paintApiBody();
}

const methodBadge = (m) => h('span', { class: `method m-${m}` }, m.toUpperCase());

function paintApiNav() {
  const q = API.filter.trim().toLowerCase();
  const hit = (...xs) => !q || xs.some((x) => (x || '').toLowerCase().includes(q));
  const tags = [...(API.spec.tags || []).map((t) => t.name)];
  for (const o of API.ops) if (!tags.includes(o.tag)) tags.push(o.tag);
  const isSel = (type, key) => API.sel.type === type && (API.sel.id === key || API.sel.name === key);
  const groups = [];
  if (!q) {
    groups.push(h('a', { class: 'api-item' + (API.sel.type === 'overview' ? ' active' : ''), onclick: () => setApiSel({ type: 'overview' }) },
      h('span', { class: 'name' }, 'Overview')));
  }
  for (const tag of tags) {
    const ops = API.ops.filter((o) => o.tag === tag && hit(o.path, o.op.summary, o.id, o.method));
    if (!ops.length) continue;
    groups.push(h('div', { class: 'api-group' }, tag),
      ops.map((o) => h('a', { class: 'api-item' + (isSel('op', o.id) ? ' active' : ''), title: o.op.summary || '', onclick: () => setApiSel({ type: 'op', id: o.id }) },
        methodBadge(o.method), h('span', { class: 'name mono' }, o.path))));
  }
  const schemas = Object.keys(API.spec.components?.schemas || {}).filter((n) => hit(n));
  if (schemas.length) {
    groups.push(h('div', { class: 'api-group' }, `Schemas (${schemas.length})`),
      schemas.map((n) => h('a', { class: 'api-item' + (isSel('schema', n) ? ' active' : ''), onclick: () => setApiSel({ type: 'schema', name: n }) },
        h('span', { class: 'name mono' }, n))));
  }
  if (!groups.length) groups.push(h('div', { class: 'empty' }, `Nothing matches “${API.filter}”.`));
  $('#api-nav').replaceChildren(...groups.flat());
  const active = $('#api-nav .api-item.active');
  if (active) revealInNav(active);
}

// Keeps an entry visible by scrolling #api-nav only. scrollIntoView can also move the page and the main pane,
// and on iOS Safari that moved the whole API page the first time it opened on a phone (#82).
function revealInNav(item) {
  const nav = item.closest('#api-nav');
  if (!nav) return;
  const n = nav.getBoundingClientRect();
  const i = item.getBoundingClientRect();
  if (i.top < n.top) nav.scrollTop -= n.top - i.top;
  else if (i.bottom > n.bottom) nav.scrollTop += i.bottom - n.bottom;
}

function paintApiBody() {
  const sel = API.sel;
  const o = sel.type === 'op' && API.ops.find((x) => x.id === sel.id);
  const parts = o ? apiOperation(o)
    : sel.type === 'schema' && API.spec.components?.schemas?.[sel.name] ? apiSchemaPage(sel.name)
      : apiOverview();
  $('#api-body').replaceChildren(backTo('API', 'show-api-page'), ...parts.filter(Boolean));
}

const copyBtn = (label, text) => h('button', { class: 'btn small', onclick: () => copy(text) }, label);

function apiOverview() {
  const info = API.spec.info || {};
  const origin = location.origin;
  const schemes = API.spec.components?.securitySchemes || {};
  const call = `export IPAM_TOKEN=ipam_t_…\ncurl -s -H "Authorization: Bearer $IPAM_TOKEN" ${origin}/v1/tree?depth=2`;
  const gen = `npx @openapitools/openapi-generator-cli generate -i ${origin}/openapi.json -g python -o ./ipam-client`;
  const code = (text) => h('div', { class: 'code-block' }, h('pre', { class: 'code' }, text), copyBtn('Copy', text));
  const step = (title, text, ...rest) => h('li', null, h('div', null, h('h3', null, title), h('p', { class: 'dim' }, text), ...rest));
  const url = (label, value) => [h('dt', null, label), h('dd', { class: 'mono' }, value), h('dd', null, copyBtn('Copy', value))];
  return [
    h('div', { class: 'd-head' }, h('h1', null, info.title || 'API')),
    h('div', { class: 'd-meta' }, h('span', null, `v${info.version}`), h('span', null, `OpenAPI ${API.spec.openapi}`),
      h('span', null, plural(API.ops.length, 'endpoint')), h('span', null, plural(Object.keys(API.spec.components?.schemas || {}).length, 'schema'))),
    info.summary ? h('p', { class: 'dim api-lead' }, info.summary) : null,
    h('dl', { class: 'api-urls' }, url('Base URL', origin), url('Spec URL', `${origin}/openapi.json`)),
    h('div', { class: 'd-actions' },
      h('a', { class: 'btn primary', href: '/openapi.yaml', download: 'cloudipam-openapi.yaml' }, 'Download openapi.yaml'),
      h('a', { class: 'btn', href: '/openapi.json', download: 'cloudipam-openapi.json' }, 'Download openapi.json')),
    h('h2', null, 'Quick start'),
    h('ol', { class: 'api-steps' },
      step('Create an API token', 'Scripts send it as a bearer token. It acts with the roles of the user who created it.',
        h('button', { class: 'btn small', onclick: () => openSettings({ section: 'tokens' }) }, 'Manage my API tokens')),
      step('Call the API', 'Every request carries the token in the Authorization header.', code(call)),
      step('Generate a client', 'Any OpenAPI 3.1 generator works with the spec URL, for example:', code(gen))),
    h('h2', null, 'Authentication'),
    h('dl', { class: 'api-schemes' },
      Object.entries(schemes).map(([name, s]) => [
        h('dt', null, h('span', { class: 'mono' }, name), h('span', { class: 'faint' }, s.scheme || s.type)),
        h('dd', null, md(s.description))])),
    h('h2', null, 'About the API'),
    md(info.description),
  ];
}

// typeOf summarises a schema in one line; $refs become links to their page.
function typeOf(s) {
  if (!s) return 'any';
  if (s.$ref) return h('a', { class: 'schema-link', onclick: () => setApiSel({ type: 'schema', name: refName(s.$ref) }) }, refName(s.$ref));
  for (const k of ['oneOf', 'anyOf', 'allOf']) {
    if (s[k]) return joinTypes(s[k].map(typeOf), k === 'allOf' ? ' & ' : ' | ');
  }
  const types = Array.isArray(s.type) ? s.type : s.type ? [s.type] : [];
  const parts = types.map((t) => {
    if (t === 'array') return ['array of ', typeOf(s.items)];
    if (t === 'object' && s.additionalProperties && typeof s.additionalProperties === 'object') return ['map of ', typeOf(s.additionalProperties)];
    return s.format && t !== 'null' ? `${t} (${s.format})` : t;
  });
  if (!parts.length) return s.enum ? 'enum' : s.properties ? 'object' : 'any';
  return joinTypes(parts, ' | ');
}
const joinTypes = (parts, sep) => parts.flatMap((p, i) => (i ? [sep, p] : [p]));

const CONSTRAINTS = [['minLength', 'min length'], ['maxLength', 'max length'], ['minimum', 'min'], ['maximum', 'max'],
  ['minItems', 'min items'], ['maxItems', 'max items'], ['pattern', 'pattern'], ['default', 'default']];

function schemaNotes(s) {
  if (!s || s.$ref) return null;
  const notes = [];
  if (s.enum) notes.push(h('span', null, 'one of ', joinTypes(s.enum.map((v) => h('code', null, JSON.stringify(v))), ', ')));
  if (s.const !== undefined) notes.push(h('span', null, 'always ', h('code', null, JSON.stringify(s.const))));
  for (const [k, label] of CONSTRAINTS) if (s[k] !== undefined) notes.push(h('span', null, `${label} `, h('code', null, typeof s[k] === 'string' ? s[k] : JSON.stringify(s[k]))));
  if (s.readOnly) notes.push(h('span', null, 'read-only'));
  if (s.deprecated) notes.push(h('span', { class: 'warn' }, 'deprecated'));
  return notes.length ? h('div', { class: 'schema-notes' }, joinTypes(notes, ' · ')) : null;
}

// schemaTree renders a schema's fields. Named schemas stay links rather than
// being expanded, which keeps recursive types finite; inline objects nest.
function schemaTree(s, depth = 0) {
  if (!s) return null;
  // A body that is one named schema shows that schema's fields, under its name.
  if (s.$ref && depth === 0) return h('div', null, h('div', { class: 'schema-ref' }, typeOf(s)), schemaTree(apiRef(s.$ref), 1));
  if (s.$ref) return h('div', { class: 'schema-ref' }, 'See ', typeOf(s), '.');
  const parts = [];
  for (const k of ['allOf', 'oneOf', 'anyOf']) {
    if (!s[k]) continue;
    const label = { allOf: 'All of', oneOf: 'Exactly one of', anyOf: 'Any of' }[k];
    parts.push(h('div', { class: 'schema-comb' }, h('div', { class: 'faint' }, label),
      s[k].map((x) => h('div', { class: 'schema-alt' }, x.$ref || depth > 3 ? typeOf(x) : schemaTree(x, depth + 1)))));
  }
  const props = s.properties || (s.type === 'array' || (Array.isArray(s.type) && s.type.includes('array')) ? s.items?.properties : null);
  const owner = s.properties ? s : s.items;
  if (props) {
    const req = new Set(owner.required || []);
    parts.push(h('div', { class: 'schema-props' }, Object.entries(props).map(([name, p]) => h('div', { class: 'prop' },
      h('div', { class: 'prop-head' }, h('span', { class: 'mono prop-name' }, name),
        req.has(name) ? h('span', { class: 'req' }, 'required') : null,
        h('span', { class: 'prop-type' }, typeOf(p))),
      p.description ? h('div', { class: 'prop-desc' }, md(p.description)) : null,
      schemaNotes(p),
      depth < 3 && !p.$ref && (p.properties || p.items?.properties || p.oneOf || p.anyOf || p.allOf) ? h('div', { class: 'prop-nested' }, schemaTree(p, depth + 1)) : null))));
  }
  if (!parts.length) parts.push(h('div', null, h('span', { class: 'prop-type' }, typeOf(s)), schemaNotes(s)));
  return h('div', { class: 'schema' }, parts);
}

function curlFor(o) {
  const url = location.origin + o.path;
  const lines = [`curl -s -X ${o.method.toUpperCase()} '${url}'`, '  -H "Authorization: Bearer $IPAM_TOKEN"'];
  const rb = deref(o.op.requestBody);
  const [ctype, media] = Object.entries(rb?.content || {})[0] || [];
  if (media) {
    const ex = media.example ?? Object.values(media.examples || {})[0]?.value ?? deref(media.schema)?.example;
    lines.push(`  -H 'Content-Type: ${ctype}'`);
    lines.push(`  -d '${ex !== undefined ? JSON.stringify(ex) : '{}'}'`);
  }
  if (['patch', 'delete'].includes(o.method)) lines.push("  -H 'If-Match: \"<revision>\"'   # optional");
  return lines.join(' \\\n');
}

function apiOperation(o) {
  const { op } = o;
  const ext = Object.entries(op).filter(([k]) => k.startsWith('x-'));
  const rb = deref(op.requestBody);
  const curl = curlFor(o);
  const out = [
    h('div', { class: 'd-head' }, methodBadge(o.method), h('h1', { class: 'mono api-path' }, o.path),
      h('button', { class: 'btn small', onclick: () => copy(o.path) }, 'Copy path')),
    h('div', { class: 'd-meta' }, h('span', null, `operationId ${o.id}`), h('span', null, `tag ${o.tag}`),
      ext.map(([k, v]) => h('span', null, `${k} ${typeof v === 'string' ? v : JSON.stringify(v)}`))),
    op.summary ? h('p', { class: 'api-lead' }, op.summary) : null,
    md(op.description),
    op.deprecated ? h('div', { class: 'notice' }, 'This operation is deprecated.') : null,
  ];
  if (o.params.length) {
    out.push(h('h2', null, 'Parameters'), h('div', { class: 'table-wrap' }, h('table', { class: 'params' },
      h('thead', null, h('tr', null, ['Name', 'In', 'Type', 'Description'].map((t) => h('th', null, t)))),
      h('tbody', null, o.params.map((p) => h('tr', null,
        h('td', null, h('span', { class: 'mono' }, p.name), p.required ? h('span', { class: 'req' }, 'required') : null),
        h('td', { class: 'dim' }, p.in),
        h('td', null, typeOf(p.schema)),
        h('td', { class: 'wrap' }, md(p.description), schemaNotes(deref(p.schema)))))))));
  }
  if (rb) {
    out.push(h('h2', null, 'Request body', rb.required ? h('span', { class: 'faint' }, 'required') : null));
    if (rb.description) out.push(md(rb.description));
    for (const [ctype, media] of Object.entries(rb.content || {})) {
      out.push(h('div', { class: 'media' }, h('div', { class: 'media-type mono faint' }, ctype), schemaTree(media.schema)));
      const ex = media.example ?? Object.values(media.examples || {})[0]?.value;
      if (ex !== undefined) out.push(h('div', { class: 'code-block' }, h('pre', { class: 'code' }, JSON.stringify(ex, null, 2)), copyBtn('Copy', JSON.stringify(ex, null, 2))));
    }
  }
  out.push(h('h2', null, 'Responses'));
  for (const [code, raw] of Object.entries(op.responses || {})) {
    const r = deref(raw);
    const ok = /^2/.test(code);
    const contents = Object.entries(r?.content || {});
    out.push(h('details', { class: 'response', open: ok ? true : null },
      h('summary', null, h('span', { class: `status-code ${ok ? 'ok' : /^[45]/.test(code) || code === 'default' ? 'crit' : 'dim'}` }, code),
        h('span', { class: 'dim' }, r?.description || ''),
        raw?.$ref ? h('span', { class: 'faint mono' }, refName(raw.$ref)) : null),
      contents.map(([ctype, media]) => h('div', { class: 'media' }, h('div', { class: 'media-type mono faint' }, ctype), schemaTree(media.schema))),
      Object.keys(r?.headers || {}).length ? h('div', { class: 'faint resp-headers' }, 'Headers: ', joinTypes(Object.keys(r.headers).map((k) => h('code', null, k)), ', ')) : null));
  }
  out.push(h('h2', null, 'Try it with curl'), h('div', { class: 'code-block' }, h('pre', { class: 'code' }, curl), copyBtn('Copy', curl)));
  return out;
}

function apiSchemaPage(name) {
  const s = API.spec.components.schemas[name];
  const needle = `"#/components/schemas/${name}"`;
  const usedBy = API.ops.filter((o) => JSON.stringify(o.op).includes(needle));
  const inSchemas = Object.entries(API.spec.components.schemas).filter(([n, x]) => n !== name && JSON.stringify(x).includes(needle)).map(([n]) => n);
  const json = JSON.stringify(s, null, 2);
  return [
    h('div', { class: 'd-head' }, h('span', { class: 'badge muted' }, 'Schema'), h('h1', { class: 'mono' }, name),
      h('span', { class: 'prop-type' }, typeOf(s))),
    h('div', { class: 'd-meta' }, h('span', { title: 'Click to copy', onclick: () => copy(`#/components/schemas/${name}`) }, `#/components/schemas/${name}`)),
    md(s.description),
    schemaNotes(s),
    h('h2', null, 'Fields'),
    schemaTree(s),
    usedBy.length || inSchemas.length ? h('h2', null, 'Used by') : null,
    usedBy.length ? h('div', { class: 'used-by' }, usedBy.map((o) => h('a', { class: 'api-item', onclick: () => setApiSel({ type: 'op', id: o.id }) },
      methodBadge(o.method), h('span', { class: 'name mono' }, o.path), h('span', { class: 'faint' }, o.op.summary || '')))) : null,
    inSchemas.length ? h('div', { class: 'used-by chips' }, inSchemas.map((n) => h('a', { class: 'schema-link chip-link', onclick: () => setApiSel({ type: 'schema', name: n }) }, n))) : null,
    h('h2', null, 'JSON Schema'),
    h('details', { class: 'raw' }, h('summary', null, 'Show the definition as written in the spec'),
      h('div', { class: 'code-block' }, h('pre', { class: 'code' }, json), copyBtn('Copy', json))),
  ];
}

// ─── View switching, theme, keyboard ────────────────────────────────────────

function setView(v, { url = 'push' } = {}) {
  const tabs = [...document.querySelectorAll('.views [data-view]:not([hidden])')].map((b) => b.dataset.view); // Admin is hidden without the rights
  if (document.body.dataset.view && S.view !== v) document.body.dataset.dir = tabs.indexOf(v) > tabs.indexOf(S.view) ? 'fwd' : 'back';
  $('.views').style.setProperty('--i', Math.max(0, tabs.indexOf(v)));
  $('.views').style.setProperty('--n', tabs.length);
  S.view = v;
  document.body.classList.remove('show-filters');
  document.body.dataset.view = v; // the status bar's tree keys only show in the tree
  $('#view-switch').hidden = v !== 'tree' && v !== 'status'; // Zen only changes these two
  $('#view-tree').hidden = v !== 'tree';
  $('#view-admin').hidden = v !== 'admin';
  $('#view-activity').hidden = v !== 'activity';
  $('#view-status').hidden = v !== 'status';
  $('#view-api').hidden = v !== 'api';
  document.querySelectorAll('.views [data-view]').forEach((b) => b.classList.toggle('active', b.dataset.view === v));
  growIn($(`#view-${v}`)); // every change of view animates, not only the first load
  if (v !== 'status') stopStatusPolling();
  let ready;
  if (v === 'admin') ready = renderAdmin({ enter: true });
  else if (v === 'activity') ready = renderActivity({ enter: true });
  else if (v === 'status') { S.growStatus = true; ready = renderStatusView(); }
  else if (v === 'api') ready = renderApiView();
  else { S.grownDetail = null; ready = renderDetail(); $('#tree').focus(); } // the details enter again, like the other views
  if (url) syncUrl(url);
  return ready; // settles when the view has its data and is drawn
}

// ─── UI preferences (theme, mode, density, hints) ───────────────────────────
// Stored per browser under "ipam.prefs"; boot.js applies the same keys before
// first paint. Keep THEMES in sync with app.css and boot.js.

const THEMES = [
  { id: 'dusk', name: 'Dusk', blurb: 'Cool greys, indigo accent' },
  { id: 'forest', name: 'Forest', blurb: 'Warm minimalist, forest-green accent' },
  { id: 'ink', name: 'Ink', blurb: 'Monochrome print, mono headings' },
];
const PREF_DEFAULTS = { theme: 'forest', mode: 'dark', density: 'comfortable', hints: true, colorblind: false, contrast: false, view: 'detailed' };
const darkQuery = window.matchMedia('(prefers-color-scheme: dark)');

function loadPrefs() {
  let saved = null;
  try { saved = JSON.parse(store.get('ipam.prefs') || 'null'); } catch { saved = null; }
  const p = { ...PREF_DEFAULTS, ...(saved && typeof saved === 'object' ? saved : {}) };
  if (!THEMES.some((t) => t.id === p.theme)) p.theme = PREF_DEFAULTS.theme;
  if (!['light', 'dark', 'system'].includes(p.mode)) p.mode = PREF_DEFAULTS.mode;
  if (p.view !== 'zen') p.view = 'detailed';
  return p;
}

const prefs = loadPrefs();
const resolvedMode = () => (prefs.mode === 'system' ? (darkQuery.matches ? 'dark' : 'light') : prefs.mode);

function applyPrefs({ save = true } = {}) {
  const r = document.documentElement;
  r.dataset.theme = prefs.theme;
  r.dataset.mode = resolvedMode();
  r.dataset.density = prefs.density;
  r.dataset.hints = prefs.hints ? 'on' : 'off';
  r.dataset.cvd = prefs.colorblind === true ? 'on' : 'off';
  r.dataset.contrast = prefs.contrast === true ? 'high' : 'normal';
  const viewChanged = r.dataset.view !== prefs.view;
  r.dataset.view = prefs.view;
  $('#view-switch').setAttribute('aria-checked', String(prefs.view === 'zen'));
  // CSS hides the rest; the node page redraws because Zen does not fetch access and history.
  const drawn = viewChanged && S.me && S.view === 'tree' ? renderDetail() : undefined;
  // Zen hides the dashboard's layout tools, so it also leaves edit mode.
  if (viewChanged && prefs.view === 'zen' && dashEdit) { dashEdit = dashAddOpen = false; if (S.view === 'status') renderStatusView(); }
  // The tab icon is the logo in the theme's accent, read after the attributes above are set.
  const css = getComputedStyle(r);
  const bg = css.getPropertyValue('--accent').trim();
  const fg = css.getPropertyValue('--accent-ink').trim();
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16" rx="4" fill="${bg}"/>`
    + `<path d="M4 4.5h3v7H4zM9 4.5h3v3H9zM9 8.5h3v3H9z" fill="${fg}"/></svg>`;
  document.querySelector('link[rel="icon"]').href = 'data:image/svg+xml,' + encodeURIComponent(svg);
  if (save) store.set('ipam.prefs', JSON.stringify(prefs));
  return drawn; // a view transition waits for the redrawn node page
}
darkQuery.addEventListener('change', () => { if (prefs.mode === 'system') applyPrefs({ save: false }); });

function toggleMode() {
  prefs.mode = resolvedMode() === 'dark' ? 'light' : 'dark';
  applyPrefs();
  toast(`${prefs.mode === 'dark' ? 'Dark' : 'Light'} mode`);
}

// openSettings holds everything a user sets for themselves, in tabs. forced:
// the policy asks for two-factor sign-in, so it stays on Security and comes
// back until that is set up.
async function openSettings({ section = 'appearance', forced = false } = {}) {
  let done = false;
  let tokens;
  let pending; // the tokens panel built by the last build()
  const tabs = [['appearance', 'Appearance'],
    ...(S.me.provider === 'local' && !S.me.demo ? [['security', 'Security']] : []), ['tokens', 'API tokens']];

  const seg = (key, options) => h('div', { class: 'seg-toggle', role: 'radiogroup' },
    options.map(([value, label]) => h('button', {
      type: 'button', role: 'radio', 'aria-checked': String(prefs[key] === value), class: prefs[key] === value ? 'on' : '',
      onclick: () => { prefs[key] = value; applyPrefs(); paint(); },
    }, label)));

  const themeCard = (t) => h('button', {
    type: 'button', class: 'theme-card' + (prefs.theme === t.id ? ' on' : ''),
    dataset: { theme: t.id, mode: resolvedMode() }, 'aria-pressed': String(prefs.theme === t.id),
    onclick: () => { prefs.theme = t.id; applyPrefs(); paint(); },
  },
  h('div', { class: 'pv' },
    h('div', { class: 'pv-side' }, h('i'), h('i', { class: 'sel' }), h('i'), h('i')),
    h('div', { class: 'pv-main' },
      h('div', { class: 'pv-title' }),
      h('div', { class: 'pv-chips' }, ['org', 'block', 'stage', 'subnetwork', 'secondary_range'].map((k) =>
        h('i', { style: { background: `var(--k-${k})` } }))),
      h('div', { class: 'pv-bar' }, h('i')),
      h('div', { class: 'pv-btn' }))),
  h('div', { class: 'meta' }, h('b', null, t.name), h('span', null, t.blurb)));

  const group = (title, hint, ...content) => h('div', { class: 'set-section' },
    h('div', { class: 'set-title' }, title, hint ? h('span', null, hint) : null), ...content);

  const paintAppearance = () => [
      group('Theme', null, h('div', { class: 'themes' }, THEMES.map(themeCard))),
      group('Appearance', prefs.mode === 'system' ? `following your system (${resolvedMode()})` : null,
        seg('mode', [['light', 'Light'], ['dark', 'Dark'], ['system', 'System']])),
      group('Density', null, seg('density', [['comfortable', 'Comfortable'], ['compact', 'Compact']])),
      group('View', 'Zen shows only the essentials', seg('view', [['detailed', 'Standard'], ['zen', 'Zen']])),
      group('Keyboard hints', 'shortcut badges on buttons', seg('hints', [[true, 'Show'], [false, 'Hide']])),
      group('Colour-blind safe', 'status and type colours that stay apart', seg('colorblind', [[false, 'Off'], [true, 'On']])),
      group('Contrast', 'stronger text and lines', seg('contrast', [[false, 'Normal'], [true, 'High']])),
      h('div', { class: 'row-actions' }, h('span', { class: 'hint' }, 'Saved in this browser'),
        h('button', { class: 'btn', onclick: () => { Object.assign(prefs, PREF_DEFAULTS); applyPrefs(); paint(); } }, 'Reset to defaults'))];

  const panels = {
    appearance: paintAppearance,
    security: async () => [h('div', { class: 'set-section' }, h('div', { class: 'set-title' }, 'Change password'), passwordPanel()),
      h('div', { class: 'set-section' }, h('div', { class: 'set-title' }, 'Two-factor sign-in'),
        await securityPanel({ forced, onDone: () => { done = true; modal.close(); } }))],
    tokens: async () => { pending = await tokensPanel(); return [pending.el]; },
  };
  // A tab with data is built off-screen and swapped in once, not drawn empty and filled in.
  const build = async () => [
    ...(forced ? [] : [h('div', { class: 'seg-toggle set-tabs', role: 'tablist' }, tabs.map(([id, label]) => h('button', {
      type: 'button', role: 'tab', 'aria-selected': String(id === section), class: id === section ? 'on' : '',
      onclick: () => { section = id; paint().catch((e) => toast(e.message, true)); },
    }, label)))]),
    ...await panels[section]()];
  let seq = 0;
  const settle = () => { tokens = pending; pending = null; tokens?.focus(); };
  const paint = async () => {
    const mine = ++seq;
    pending = null;
    const nodes = await build();
    if (mine !== seq) return; // another tab was chosen meanwhile
    modal.querySelector('.m-body').replaceChildren(...nodes);
    settle();
  };

  let nodes;
  try { nodes = await build(); } catch (e) { toast(e.message, true); return; }
  openModal({
    title: forced ? 'Set up two-factor sign-in to continue' : 'Settings',
    wide: true,
    guard: { dirty: () => !!tokens?.guard.dirty(), save: () => tokens.guard.save(), saveLabel: 'Create token' },
    body: h('div', null, ...nodes),
    foot: forced ? null : [h('button', { class: 'btn primary', onclick: () => requestClose() }, 'Done')],
    onClose: () => { if (forced && !done) setTimeout(() => openSettings({ section, forced })); },
  });
  settle();
  if (section === 'appearance') modal.querySelector('.theme-card.on')?.focus();
}

let gPending = false;

document.addEventListener('keydown', (e) => {
  if (modal.open) return; // dialogs own their keys; Esc goes through requestClose
  const typing = e.target.matches('input, textarea, select');
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); openPalette(); return; }
  if (typing) { if (e.key === 'Escape') { e.target.blur(); $('#tree').focus(); } return; }
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  if ((e.key === 'Enter' || e.key === ' ') && e.target.closest('button, a[href]')) return; // a focused button or link gets its own click, not the tree's toggle

  if (gPending) {
    gPending = false;
    if (e.key === 't') setView('tree');
    if (e.key === 's') setView('status');
    if (e.key === 'a' && canAdmin()) setView('admin');
    if (e.key === 'h') setView('activity');
    if (e.key === 'o') setView('api');
    return;
  }
  const global = {
    g: () => { gPending = true; setTimeout(() => { gPending = false; }, 900); },
    '/': () => openPalette(),
    '?': () => openHelp(),
    t: () => toggleMode(),
    ',': () => openSettings(),
    r: () => refresh(),
    N: () => canCreateOrg() && openCreate('org', null),
    I: () => openImport(),
  };
  const cur = S.selected ? S.byId.get(S.selected) : null;
  const tree = {
    j: () => moveSelection(1), ArrowDown: () => moveSelection(1),
    k: () => moveSelection(-1), ArrowUp: () => moveSelection(-1),
    G: () => moveSelection(S.visible.length),
    h: () => collapseOrParent(cur), ArrowLeft: () => collapseOrParent(cur),
    l: () => expandOrChild(cur), ArrowRight: () => expandOrChild(cur),
    Enter: () => cur && toggle(cur.id), ' ': () => cur && toggle(cur.id),
    n: () => cur && KINDS[cur.kind].child && can(perm(KINDS[cur.kind].child, 'create')) && openCreate(KINDS[cur.kind].child, cur),
    e: () => S.current && can(perm(S.current.node.kind, 'update')) && openEdit(S.current.node, S.current.data),
    x: () => S.current && can(perm(S.current.node.kind, 'delete')) && openDelete(S.current.node, S.current.data),
    Delete: () => S.current && can(perm(S.current.node.kind, 'delete')) && openDelete(S.current.node, S.current.data),
    c: () => cur?.cidr && copy(cur.cidr),
    f: () => $('#filter').focus(),
    '+': () => setAllExpanded(true), '-': () => setAllExpanded(false),
  };
  const fn = global[e.key] || (S.view === 'tree' ? tree[e.key] : null);
  if (fn) { e.preventDefault(); fn(); }
});

function collapseOrParent(n) {
  if (!n) return;
  if (S.expanded.has(n.id) && n.child_count) toggle(n.id, false);
  else if (S.parentOf.get(n.id)) select(S.parentOf.get(n.id), { url: 'replace' });
}

function expandOrChild(n) {
  if (!n || !n.child_count) return;
  if (!S.expanded.has(n.id)) toggle(n.id, true);
  else if (n.children[0]) select(n.children[0].id, { url: 'replace' });
}

// ─── Tooltips ───────────────────────────────────────────────────────────────
// One styled tooltip for every element with data-tip. Plain title attributes
// are moved to data-tip on first hover, so all hover texts look alike and
// also show on keyboard focus.

function wireTooltips() {
  const tip = h('div', { id: 'tooltip', class: 'tooltip', role: 'tooltip', hidden: true });
  document.body.append(tip);
  let target = null, timer = 0;
  const hide = () => {
    clearTimeout(timer);
    target?.removeAttribute('aria-describedby');
    target = null;
    tip.hidden = true;
  };
  const show = (el) => {
    if (!el.isConnected || !el.dataset.tip) return;
    const host = el.closest('dialog[open]') || document.body; // an open dialog sits above the page
    if (tip.parentNode !== host) host.append(tip);
    tip.textContent = el.dataset.tip;
    tip.hidden = false;
    el.setAttribute('aria-describedby', 'tooltip');
    const r = el.getBoundingClientRect(), t = tip.getBoundingClientRect();
    const below = r.bottom + 8 + t.height < window.innerHeight;
    tip.style.top = `${below ? r.bottom + 8 : r.top - 8 - t.height}px`;
    tip.style.left = `${Math.max(8, Math.min(window.innerWidth - t.width - 8, r.left + r.width / 2 - t.width / 2))}px`;
  };
  const arm = (el, delay) => {
    if (el === target) return;
    hide();
    if (!el) return;
    if (el.hasAttribute('title')) { el.dataset.tip = el.title; el.removeAttribute('title'); }
    target = el;
    timer = setTimeout(() => show(el), delay);
  };
  // On touch the synthetic mouse events must not arm tips: a tap on an info mark toggles its tip.
  const touch = matchMedia('(hover: none)');
  let wasOn = null;
  document.addEventListener('pointerdown', () => { wasOn = target; }, true);
  document.addEventListener('click', (e) => {
    if (!touch.matches) return;
    const el = e.target.closest?.('.info');
    if (el && el !== wasOn) arm(el, 0); else hide();
  });
  document.addEventListener('mouseover', (e) => { if (!touch.matches) arm(e.target.closest?.('[data-tip], [title]'), 400); });
  document.addEventListener('mouseout', (e) => { if (!e.relatedTarget) hide(); });
  document.addEventListener('focusin', (e) => { if (e.target.matches?.(':focus-visible')) arm(e.target.closest('[data-tip], [title]'), 150); });
  document.addEventListener('focusout', hide);
  for (const ev of ['mousedown', 'keydown', 'scroll', 'resize']) window.addEventListener(ev, hide, true);
}

// ─── Resizable panes ────────────────────────────────────────────────────────
// The splitter between a view's side pane and its main pane sets --side-w on
// the view. It is stored per browser as a share of the width, so it holds when
// the window is resized; CSS keeps both panes above a minimum width.

function wireSplitter(view, key) {
  const split = $('.splitter', view);
  const side = split.previousElementSibling;
  const apply = (share) => {
    view.style.setProperty('--side-w', `${share.toFixed(1)}%`);
    split.setAttribute('aria-valuenow', String(Math.round(share)));
  };
  const resize = (px) => {
    const share = Math.max(10, Math.min(90, (px / view.clientWidth) * 100));
    apply(share);
    store.set(key, share.toFixed(1));
  };
  const saved = parseFloat(store.get(key));
  if (saved >= 10 && saved <= 90) apply(saved);

  split.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    split.setPointerCapture(e.pointerId);
    split.classList.add('dragging');
    document.body.classList.add('resizing');
    const left = view.getBoundingClientRect().left;
    const move = (ev) => resize(ev.clientX - left);
    const done = () => {
      split.removeEventListener('pointermove', move);
      split.removeEventListener('pointerup', done);
      split.removeEventListener('pointercancel', done);
      split.classList.remove('dragging');
      document.body.classList.remove('resizing');
      resize(side.getBoundingClientRect().width); // store what CSS actually allowed
    };
    split.addEventListener('pointermove', move);
    split.addEventListener('pointerup', done);
    split.addEventListener('pointercancel', done);
  });
  split.addEventListener('keydown', (e) => {
    const step = e.shiftKey ? 96 : 24;
    const delta = { ArrowLeft: -step, ArrowRight: step }[e.key];
    if (!delta) return;
    e.preventDefault();
    e.stopPropagation(); // the arrows would move the tree selection
    resize(side.getBoundingClientRect().width + delta);
  });
  split.addEventListener('dblclick', () => {
    view.style.removeProperty('--side-w');
    split.removeAttribute('aria-valuenow');
    store.set(key, '');
  });
}

// ─── Boot ───────────────────────────────────────────────────────────────────

function wire() {
  wireSplitter($('#view-tree'), 'ipam.split.tree');
  wireSplitter($('#view-api'), 'ipam.split.api');
  $('#tree').addEventListener('click', (e) => {
    const row = e.target.closest('.row');
    if (!row) return;
    const id = row.dataset.id;
    if (e.target.closest('.row-open')) { if (id !== S.selected) select(id); document.body.classList.add('show-detail'); return; }
    if (e.target.dataset.toggle) { toggle(id); return; }
    // A click selects the node and opens or closes it. On a phone a node with
    // children stays in the tree to be browsed; "Details" or a leaf opens the page.
    const kids = S.byId.get(id)?.child_count > 0;
    select(id);
    if (kids) toggle(id);
    if (!kids || !matchMedia('(max-width: 640px), (max-height: 500px) and (pointer: coarse)').matches) document.body.classList.add('show-detail');
  });
  $('#filter').addEventListener('input', debounce(async (e) => {
    S.filter = e.target.value;
    if (S.filter.trim()) await loadFullTree().catch((x) => toast(x.message, true));
    renderTree();
  }, 80));
  $('#tree-filter-toggle').addEventListener('click', () => { $('#tree-filter-panel').hidden ^= true; renderTreeFilters(); });
  $('#tree-filter-nav').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-key]');
    if (b) applyTreeFilter({ [b.dataset.key]: b.dataset.value });
  });
  for (const k of ['label', 'region']) $(`#tf-${k}`).addEventListener('input', debounce((e) => applyTreeFilter({ [k]: e.target.value.trim() }), 400));
  $('#new-org').addEventListener('click', () => openCreate('org', null));
  $('#import-btn').addEventListener('click', openImport);
  $('#expand-all').addEventListener('click', () => setAllExpanded(true));
  $('#collapse-all').addEventListener('click', () => setAllExpanded(false));
  // On a phone these three sit in a menu under ⋯; any click closes it again.
  document.addEventListener('click', (e) => {
    const open = !!e.target.closest('#tree-more') && !$('#tree-tools').classList.contains('open');
    $('#tree-tools').classList.toggle('open', open);
    $('#tree-more').setAttribute('aria-expanded', String(open));
  });
  $('#palette-btn').addEventListener('click', openPalette);
  $('#alerts-pill').addEventListener('click', openAlerts);
  const last = (store.get('ipam.alerts') || '').split(',').map(Number);
  if (last.length === 2 && last.every(Number.isFinite)) paintAlerts(...last);
  $('#user-btn').textContent = store.get('ipam.me') || ''; // drawn before the session request returns
  $('#health').addEventListener('click', openSystemStatus);
  wireTooltips();
  $('#view-switch').addEventListener('click', () => {
    prefs.view = prefs.view === 'zen' ? 'detailed' : 'zen';
    // What stays slides to its new place, the rest fades; app.css names the parts that move.
    const animate = S.view === 'tree' && document.startViewTransition && matchMedia('(min-width: 861px) and (prefers-reduced-motion: no-preference)').matches;
    if (!animate) applyPrefs();
    else {
      const r = document.documentElement;
      r.classList.add('zen-moving'); // the names app.css gives the moving parts only hold during the transition
      const vt = document.startViewTransition(() => applyPrefs());
      // Any input ends it at once, so a click during the animation reaches the page (a menu, a dialog) unhindered.
      const skip = () => vt.skipTransition();
      const opts = { capture: true, once: true };
      addEventListener('pointerdown', skip, opts);
      addEventListener('keydown', skip, opts);
      vt.finished.finally(() => {
        r.classList.remove('zen-moving');
        removeEventListener('pointerdown', skip, opts);
        removeEventListener('keydown', skip, opts);
      });
    }
  });
  document.querySelectorAll('.views [data-view]').forEach((b) => b.addEventListener('click', (e) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return; // let the browser open a new tab
    e.preventDefault();
    setView(b.dataset.view);
  }));
  $('#admin-nav').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-tab]');
    if (b) openAdminSection(b.dataset.tab);
  });
  $('#admin-search').addEventListener('input', paintAdminNav);
  $('#activity-nav').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-key]');
    if (!b) return;
    S.act[b.dataset.key] = b.dataset.value;
    renderActivity();
    syncUrl('replace');
  });
  for (const [id, key] of [['#activity-search', 'q'], ['#activity-actor', 'actor']]) {
    $(id).addEventListener('input', debounce((e) => { S.act[key] = e.target.value.trim(); renderActivity(); syncUrl('replace'); }, 250));
  }
  $('#admin-search').addEventListener('keydown', (e) => {
    // Enter opens the first match, as in a settings app's search.
    const first = $('#admin-nav button');
    if (e.key === 'Enter' && first) { openAdminSection(first.dataset.tab); e.target.select(); }
  });
  $('#user-btn').addEventListener('click', toggleUserMenu);
  $('#act-filters-done').addEventListener('click', () => document.body.classList.remove('show-filters'));
  window.addEventListener('popstate', () => {
    if (!S.me) return;
    if (modal.open) modal.close();
    applyRoute();
  });
  window.addEventListener('hashchange', () => { if (S.me && /^#(activity|api)\b/.test(location.hash)) applyRoute(); });
  // In-app links (such as the dashboard's) switch views without a reload.
  document.addEventListener('click', (e) => {
    const a = e.target.closest('a[href]');
    if (!a || e.defaultPrevented || a.target || a.hasAttribute('download') || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    const u = new URL(a.href, location.href);
    if (u.origin !== location.origin || !UI_PATH.test(u.pathname) || !S.me) return;
    e.preventDefault();
    navigate(u.pathname + u.search);
  });
  // Easter egg: click the logo three times in a row.
  let logoClicks = [];
  document.querySelector('.topbar .logo').addEventListener('click', (e) => {
    const now = Date.now();
    logoClicks = [...logoClicks.filter((t) => now - t < 1500), now];
    if (logoClicks.length < 3) return;
    logoClicks = [];
    e.currentTarget.animate({ transform: ['rotate(0)', 'rotate(360deg)'] }, 700);
    toast('There is no place like 127.0.0.1');
  });
  $('#api-filter').addEventListener('input', debounce((e) => { API.filter = e.target.value; paintApiNav(); }, 80));
  document.addEventListener('click', (e) => {
    const rv = e.target.closest('.reveal');
    if (rv) {
      const input = rv.previousElementSibling, show = input.type === 'password';
      input.type = show ? 'text' : 'password';
      rv.textContent = show ? 'Hide' : 'Show';
      rv.setAttribute('aria-pressed', show);
    }
    const m = $('#user-menu');
    if (!m.hidden && !m.contains(e.target) && e.target.id !== 'user-btn') closeMenu(m);
  });
  bindMfaLogin();
  bindPasswordReset();
  $('#login-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.target;
    try {
      const res = await api('POST', '/v1/auth/login', { email: f.email.value.trim(), password: f.password.value, remember: f.remember.checked });
      f.password.value = '';
      if (res?.mfa_required) {
        mfaChallenge = { challenge: res.challenge, remember: f.remember.checked };
        $('#login-error').hidden = true;
        f.hidden = true;
        $('#mfa-form').hidden = false;
        $('#mfa-form input[name=code]').focus();
        return;
      }
      await startApp();
    } catch (err) {
      const box = $('#login-error');
      box.hidden = false;
      box.textContent = err.message;
    }
  });
}

let polling = false;
let mfaChallenge = null;

function bindMfaLogin() {
  $('#mfa-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.target;
    try {
      await api('POST', '/v1/auth/login/mfa', { ...mfaChallenge, code: f.code.value.trim() });
      f.code.value = '';
      f.hidden = true;
      $('#login-form').hidden = false;
      mfaChallenge = null;
      await startApp();
    } catch (err) {
      const box = $('#login-error');
      box.hidden = false;
      box.textContent = err.message;
      if (err.status === 401 && /expired/.test(err.message)) { f.hidden = true; $('#login-form').hidden = false; }
    }
  });
}

// The page shows when its first view is drawn, so signing in or reloading is one change, not chrome first and content later.
function reveal() {
  $('#login-screen').hidden = true;
  document.documentElement.classList.remove('signed-out', 'booting');
}

async function startApp() {
  if (!S.me && !(await loadMe())) { showLogin(); return; }
  try { await openApp(); } finally { reveal(); } // also when a request fails: an empty page is no answer
  if (S.view === 'tree') $('#tree').focus(); // hidden elements take no focus, so it is set once the page shows
}

async function openApp() {
  renderUserButton();
  drawDemoBar();
  if (S.me.mfa_setup_required) { openSettings({ section: 'security', forced: true }); return; }
  const [roles, root] = await Promise.all([
    api('GET', '/v1/iam/roles'),
    api('POST', '/v1/iam/test-permissions', { resource: { kind: 'root' } }),
    pollAlerts(), // the pill has its count when the page shows
  ]);
  S.roles = roles.items;
  S.rootPerms = new Set(root.permissions);
  $('#new-org').hidden = !canCreateOrg();
  document.querySelector('.views [data-view=admin]').hidden = !canAdmin();
  if (!adminIds().includes(S.tab)) S.tab = adminIds()[0] || S.tab;
  S.routed = false; // until applyRoute has read the address bar
  // Draw the node the path names straight away instead of the first org.
  S.selected = /^\/explorer\/[a-z-]+\/([0-9a-f-]{36})$/i.exec(location.pathname)?.[1] || null;
  if (location.pathname.startsWith('/explorer')) readTreeFilter(new URLSearchParams(location.search));
  await refresh();
  await Promise.race([applyRoute(), new Promise((r) => setTimeout(r, 5000))]); // a view that never answers must not hide the page
  $('#tree').focus();
  if (!polling) {
    polling = true;
    pollHealth();
    setInterval(pollHealth, 15000);
    setInterval(() => { if (S.me) pollAlerts(); }, 30000);
  }
}

// Pull down from the top of a page to reload (phones). The page's own scroll position is
// checked up the tree so a scrolled list still scrolls normally.
function pullToRefresh() {
  if (!matchMedia('(pointer: coarse)').matches) return;
  const ind = h('div', { class: 'ptr', 'aria-hidden': 'true' }, h('span', { class: 'ptr-spin' }));
  document.body.append(ind);
  const MAX = 110, GO = 70;
  let y0 = null, dy = 0;
  const atTop = (el) => { for (; el && el !== document.documentElement; el = el.parentElement) if (el.scrollTop > 0) return false; return true; };
  const main = document.querySelector('main');
  // The page follows the finger and the spinner sits in the gap it opens, under the top bar.
  const show = (d) => {
    const top = document.querySelector('.topbar').getBoundingClientRect().bottom;
    main.style.transform = d ? `translateY(${d}px)` : '';
    ind.style.top = `${top + d / 2 - 18}px`;
    ind.style.setProperty('--turn', `${d * 4}deg`);
    ind.style.opacity = Math.min(1, d / 40);
    ind.style.scale = String(0.5 + Math.min(1, d / GO) * 0.5);
    ind.classList.toggle('ready', d >= GO);
  };
  addEventListener('touchstart', (e) => {
    y0 = e.touches.length === 1 && $('#login-screen').hidden && !document.querySelector('dialog[open]') && atTop(e.target) ? e.touches[0].clientY : null;
    dy = 0;
  }, { passive: true });
  addEventListener('touchmove', (e) => {
    if (y0 === null) return;
    dy = Math.max(0, Math.min(MAX, (e.touches[0].clientY - y0) / 2));
    if (dy > 0) { ind.classList.add('pulling'); main.classList.add('pulling'); show(dy); }
  }, { passive: true });
  const end = () => {
    if (y0 === null) return;
    const go = dy >= GO; y0 = null;
    ind.classList.remove('pulling'); main.classList.remove('pulling');
    if (go) { ind.classList.add('loading'); show(GO); setTimeout(() => location.reload(), 600); } else show(0);
  };
  addEventListener('touchend', end); addEventListener('touchcancel', end);
}

async function boot() {
  applyPrefs({ save: false });
  wire();
  pullToRefresh();
  const params = new URLSearchParams(location.search);
  const loginError = params.get('login_error');
  if (loginError) history.replaceState(null, '', location.pathname);
  const link = /^#(reset|invite)=([\w-]+)$/.exec(location.hash);
  if (link) { // from a mailed link; the token must not stay in the address bar or the history
    invited = link[1] === 'invite';
    resetToken = link[2];
    history.replaceState(null, '', location.pathname);
    await showLogin();
    loginStep('reset-form', invited ? 'Welcome to cloudipam' : 'Set a new password');
    $('#reset-help').textContent = `${PASSWORD_RULE} ${invited ? 'Then sign in with it.' : 'This signs you out everywhere and revokes your API tokens.'}`;
    return;
  }
  if (!(await loadMe()) || loginError) { showLogin(loginError); return; }
  await startApp();
}

boot();
