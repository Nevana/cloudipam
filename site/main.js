// Progressive enhancement for the project page. Without this file the page
// still shows every section, with the map as a still picture.

const $ = (selector) => document.querySelector(selector);
const root = document.documentElement;

// ── Theme ───────────────────────────────────────────────────────────────────
// The page follows the system until someone uses the switch. An inline script
// in <head> applies the saved choice before first paint.
const THEME_KEY = 'cloud-ipam-theme';
const systemDark = matchMedia('(prefers-color-scheme: dark)');
const isDark = () => (root.dataset.theme ? root.dataset.theme === 'dark' : systemDark.matches);
const themeButton = $('#theme');

function labelThemeButton() {
  themeButton.querySelector('span').textContent = isDark() ? 'Light' : 'Dark';
  themeButton.setAttribute('aria-label', isDark() ? 'Light mode: switch on' : 'Dark mode: switch on');
}
themeButton.addEventListener('click', () => {
  root.dataset.theme = isDark() ? 'light' : 'dark';
  try { localStorage.setItem(THEME_KEY, root.dataset.theme); } catch { /* storage blocked: lasts for this page view */ }
  labelThemeButton();
});
systemDark.addEventListener('change', labelThemeButton);
labelThemeButton();

// ── Phone menu: close it after a jump ───────────────────────────────────────
const menu = $('.menu');
menu.addEventListener('click', (e) => { if (e.target.closest('a')) menu.open = false; });
menu.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') { menu.open = false; menu.querySelector('summary').focus(); }
});

// ── Copy buttons ────────────────────────────────────────────────────────────
document.querySelectorAll('.copy').forEach((button) => {
  button.addEventListener('click', async () => {
    const code = button.parentElement.querySelector('pre');
    try {
      await navigator.clipboard.writeText(code.textContent);
      button.textContent = 'Copied';
    } catch {
      getSelection().selectAllChildren(code);
      button.textContent = 'Selected';
    }
    $('#copy-status').textContent = button.textContent;
    setTimeout(() => { button.textContent = 'Copy'; $('#copy-status').textContent = ''; }, 1600);
  });
});

// ── Isometric drawing ───────────────────────────────────────────────────────
// x runs to the lower right, y to the lower left, z up; one unit is one /24.
const UNIT = 54;
const project = (x, y, z = 0) => [(x - y) * 0.866 * UNIT, (x + y) * 0.5 * UNIT - z * UNIT];
const pathOf = (points) => points.map((p) => p.map((n) => n.toFixed(1)).join(' ')).join('L');
const polygon = (points, fill, extra = '') => `<path d="M${pathOf(points)}Z" fill="${fill}" ${extra}/>`;
const topFace = (x, y, w, h, z) => [project(x, y, z), project(x + w, y, z), project(x + w, y + h, z), project(x, y + h, z)];

/** A box from z0 to z1. `colors` are the fills of the top, left and right face. */
function box(x, y, w, h, z0, z1, [top, left, right]) {
  return polygon([project(x, y + h, z1), project(x + w, y + h, z1), project(x + w, y + h, z0), project(x, y + h, z0)], left)
    + polygon([project(x + w, y, z1), project(x + w, y + h, z1), project(x + w, y + h, z0), project(x + w, y, z0)], right)
    + polygon(topFace(x, y, w, h, z1), top);
}
const faces = (name) => [`var(--${name})`, `var(--${name}-left)`, `var(--${name}-right)`];

/** Text painted on a top face, or standing on the left face with `side`. */
function paint(text, [x, y, z], { size, fill, mono = false, side = false, end = false }) {
  const [px, py] = project(x, y, z).map((n) => n.toFixed(1));
  return `<text class="${mono ? 'mono' : 'name'}" transform="matrix(.866 .5 ${side ? '0 1' : '-.866 .5'} ${px} ${py})" font-size="${size}" fill="${fill}"${end ? ' text-anchor="end"' : ''}>${text}</text>`;
}

function subnetBlock(x, y, w, h, z, color, attributes = '') {
  const gap = 0.06;
  return `<g ${attributes}>${box(x + gap, y + gap, w - 2 * gap, h - 2 * gap, 0, z, faces(color))
    + polygon(topFace(x + gap + 0.07, y + gap + 0.07, w - 2 * gap - 0.14, h - 2 * gap - 0.14, z), 'none', 'stroke="#fff" stroke-opacity=".28" stroke-width="1.3"')}</g>`;
}
const freeCell = (x, y) => polygon(topFace(x + 0.06, y + 0.06, 0.88, 0.88, 0), 'var(--cell)', 'stroke="var(--cell-line)" stroke-width="1.3" stroke-dasharray="5 4"');

// ── Address model ───────────────────────────────────────────────────────────
// Each environment is one org with one /20 block. Its 16 /24 cells lie in
// Z-order, so every aligned range is one rectangle. prod has the first half,
// dev the second.
const PROD = 0;
const DEV = 8;
const ENVIRONMENTS = [
  { name: 'AWS', net: 20 }, { name: 'Azure', net: 40 }, { name: 'Google Cloud', net: 60 }, { name: 'On-prem', net: 80 },
];
const cellOf = (i) => [(i & 1) | ((i >> 1) & 2), ((i >> 1) & 1) | ((i >> 2) & 2)];
const sizeOf = (prefix) => ({ 22: { w: 2, h: 2, cells: 4 }, 23: { w: 2, h: 1, cells: 2 }, 24: { w: 1, h: 1, cells: 1 } })[prefix];
const cidrOf = (s) => `10.${ENVIRONMENTS[s.env].net}.${s.start}.0/${s.prefix}`;

// Environment, first /24, prefix length, name, height in the drawing.
const EXAMPLE = [
  [0, 0, 22, 'k8s-nodes', 0.62], [0, 4, 23, 'data', 0.4], [0, 6, 24, 'ingress', 0.3], [0, 8, 23, 'sandbox', 0.26],
  [1, 0, 23, 'apps', 0.45], [1, 2, 24, 'db', 0.7], [1, 3, 24, 'gateway', 0.35], [1, 8, 24, 'ci', 0.22],
  [2, 0, 22, 'gke-nodes', 0.7], [2, 4, 24, 'web', 0.42], [2, 8, 23, 'preview', 0.28],
  [3, 0, 22, 'servers', 0.55], [3, 4, 23, 'storage', 0.4], [3, 6, 24, 'mgmt', 0.3], [3, 7, 24, 'backup', 0.5], [3, 8, 22, 'lab', 0.24],
];
const NEW_NAMES = ['checkout', 'search-api', 'billing', 'reports', 'mail', 'jobs', 'cache', 'media', 'login', 'maps', 'docs'];
const NEW_HEIGHTS = [0.34, 0.28, 0.38, 0.24];

let subnets = [];
let latest = null;
let current = 0;

function reset() {
  subnets = EXAMPLE.map(([env, start, prefix, name, height]) => ({ env, start, prefix, name, height }));
  latest = null;
}

/** The /24 cells of an environment that a subnetwork covers. */
function takenCells(env) {
  const taken = new Set();
  for (const s of subnets) if (s.env === env) for (let i = 0; i < sizeOf(s.prefix).cells; i++) taken.add(s.start + i);
  return taken;
}

/** The lowest free aligned range in dev, as the server picks it, or null. */
function lowestFree(env, prefix) {
  const taken = takenCells(env);
  const { cells } = sizeOf(prefix);
  for (let start = DEV; start < 16; start += cells) {
    if (![...Array(cells).keys()].some((i) => taken.has(start + i))) return start;
  }
  return null;
}

// ── The map ─────────────────────────────────────────────────────────────────
const map = $('#map');
const MARGIN = 0.22;
const STRIP = 0.86; // room for the stage name in front of each stage
const PLATE = { w: 4 + 2 * MARGIN, h: 4 + 2 * STRIP + MARGIN };
const GAP = 1.9;
const FLOOR = -0.62;
const WIDTH = 2 * PLATE.w + GAP;
const DEPTH = 2 * PLATE.h + GAP;
const originOf = (env) => [(env & 1) * (PLATE.w + GAP), (env >> 1) * (PLATE.h + GAP)];

function positionOf(env, cell) {
  const [x, y] = cellOf(cell);
  const [ox, oy] = originOf(env);
  return [ox + MARGIN + x, oy + MARGIN + y + (y > 1 ? STRIP : 0)];
}

/** The line from cloud-ipam in the middle to one environment. */
function wire(env) {
  const [cx, cy] = [WIDTH / 2, DEPTH / 2];
  const right = env & 1 ? 1 : -1;
  const down = env >> 1 ? 1 : -1;
  return `M${pathOf([[cx + right * 0.7, cy + down * 0.22], [cx + right * 2.7, cy + down * 0.22], [cx + right * 2.7, cy + down * 1.4]]
    .map(([x, y]) => project(x, y, FLOOR)))}`;
}

function drawEnvironment(env, small, animate) {
  const [x, y] = originOf(env);
  const selected = env === current;
  const { name, net } = ENVIRONMENTS[env];
  const sideText = selected ? '#fff' : 'var(--text)';
  let svg = box(x, y, PLATE.w, PLATE.h, FLOOR, 0, selected ? ['var(--plate)', 'var(--prod)', 'var(--prod-left)'] : faces('plate'));
  svg += paint(name, [x + 0.2, y + PLATE.h, FLOOR * (small ? 0.82 : 0.68)], { size: small ? 32 : 21, fill: sideText, side: true });
  if (!small) svg += paint(`10.${net}.0.0/20`, [x + PLATE.w - 0.18, y + PLATE.h, FLOOR * 0.64], { size: 13.5, fill: sideText, mono: true, side: true, end: true });

  [['prod', PROD], ['dev', DEV]].forEach(([stage, first], row) => {
    const textY = y + MARGIN + 2 + row * (2 + STRIP) + STRIP * 0.58;
    svg += paint(stage, [x + MARGIN + 0.08, textY, 0], { size: small ? 30 : 20, fill: 'var(--text)' });
    if (!small) svg += paint(`10.${net}.${first}.0/21`, [x + MARGIN + 1.05, textY, 0], { size: 14.5, fill: 'var(--muted)', mono: true });
  });

  const taken = takenCells(env);
  for (let i = 0; i < 16; i++) if (!taken.has(i)) svg += freeCell(...positionOf(env, i));

  // Far blocks first, so near ones cover them.
  const depth = ({ at: [bx, by], size }) => bx + by + (size.w + size.h) / 2;
  subnets.filter((s) => s.env === env)
    .map((subnet) => ({ subnet, at: positionOf(env, subnet.start), size: sizeOf(subnet.prefix) }))
    .sort((a, b) => depth(a) - depth(b))
    .forEach(({ subnet, at: [bx, by], size }) => {
      const isNew = subnet === latest;
      const color = isNew ? 'new' : subnet.start < DEV ? 'prod' : 'dev';
      svg += subnetBlock(bx, by, size.w, size.h, subnet.height, color, `data-subnet="${subnets.indexOf(subnet)}"${isNew && animate ? ' class="grow"' : ''}`);
      if (!small && !isNew && subnet.prefix < 24) {
        svg += paint(subnet.name, [bx + 0.2, by + (subnet.prefix === 22 ? 1.12 : 0.62), subnet.height], { size: subnet.prefix === 22 ? 22 : 18, fill: '#fff' });
      }
    });
  return `<g data-env="${env}">${svg}</g>`;
}

function drawHub() {
  const [cx, cy] = [WIDTH / 2, DEPTH / 2];
  const [x, y] = project(cx, cy, FLOOR + 0.75);
  return box(cx - 0.74, cy - 0.74, 1.48, 1.48, FLOOR, FLOOR + 0.14, faces('plate'))
    + box(cx - 0.62, cy - 0.62, 1.24, 1.24, FLOOR + 0.14, FLOOR + 0.75, ['#f5f2eb', '#cfc9bc', '#aca595'])
    + `<g transform="matrix(.866 .5 -.866 .5 ${x.toFixed(1)} ${y.toFixed(1)}) scale(1.6) translate(-14 -14)" fill="#1b4332"><rect x="1" y="1" width="11" height="26" rx="2.5"/><rect x="16" y="1" width="11" height="11" rx="2.5"/><rect x="16" y="16" width="11" height="11" rx="2.5"/></g>`;
}

const isSmall = () => map.clientWidth < 620;

/** Name and CIDR above a block, kept inside the drawing. */
function showLabel(subnet) {
  const label = map.querySelector('#label');
  if (!subnet) { label.innerHTML = ''; return; }
  const scale = isSmall() ? Math.min(2.2, 800 / map.clientWidth) : 1.05;
  const size = sizeOf(subnet.prefix);
  const [bx, by] = positionOf(subnet.env, subnet.start);
  const [x, y] = project(bx + size.w / 2, by + size.h / 2, subnet.height);
  const cidr = cidrOf(subnet);
  const width = Math.max(subnet.name.length * 9.6, cidr.length * 9.2) + 24;
  const view = map.viewBox.baseVal;
  const half = width / 2 + 3;
  const shift = Math.max(0, (view.x - x) / scale + half) - Math.max(0, (x - view.x - view.width) / scale + half);
  label.innerHTML = `<g transform="translate(${x.toFixed(1)} ${y.toFixed(1)}) scale(${scale.toFixed(2)})"><path d="M0 0V-24" stroke="var(--text)" stroke-width="2.5"/><circle r="4" fill="var(--text)"/><rect x="${shift - width / 2}" y="-74" width="${width}" height="50" rx="6" fill="var(--text)"/><text class="name" x="${shift}" y="-53" text-anchor="middle" font-size="18" fill="var(--bg)">${subnet.name}</text><text class="mono" x="${shift}" y="-34" text-anchor="middle" font-size="14.5" fill="var(--bg)">${cidr}</text></g>`;
}

function draw(animate = false) {
  const small = isSmall();
  const wires = ENVIRONMENTS.map((_, env) => `<path d="${wire(env)}" fill="none" stroke="var(${env === current ? '--dev' : '--cell-line'})" stroke-width="${env === current ? 7 : 4}" stroke-linejoin="round"/>`);
  const pulse = animate ? `<path class="pulse" d="${wire(current)}" fill="none" stroke="var(--new)" stroke-width="9" stroke-linecap="round"/>` : '';
  const env = (i) => drawEnvironment(i, small, animate);
  map.innerHTML = `${wires.join('')}${pulse}${env(0)}${env(1)}${env(2)}${drawHub()}${env(3)}<g id="label" pointer-events="none"></g>`;
  showLabel(latest);
}

// ── The demo ────────────────────────────────────────────────────────────────
const form = $('#demo');
const result = $('#result');
const HINT = result.textContent;

function select(env) {
  current = env;
  latest = null;
  $(`#env-${env}`).checked = true;
  result.textContent = HINT;
  draw();
}

form.addEventListener('submit', (e) => {
  e.preventDefault();
  const prefix = Number(new FormData(form).get('prefix'));
  const start = lowestFree(current, prefix);
  if (start === null) {
    latest = null;
    draw();
    result.innerHTML = `<b class="error">CAPACITY_EXHAUSTED</b>no free /${prefix} left in 10.${ENVIRONMENTS[current].net}.8.0/21 <button class="reset" type="button">Start over</button>`;
    result.querySelector('.reset').addEventListener('click', () => { reset(); result.textContent = HINT; draw(); });
    return;
  }
  const count = subnets.length - EXAMPLE.length;
  latest = { env: current, start, prefix, name: NEW_NAMES[count % NEW_NAMES.length], height: NEW_HEIGHTS[count % NEW_HEIGHTS.length] };
  subnets.push(latest);
  result.innerHTML = `<b>${cidrOf(latest)}</b>${2 ** (32 - prefix)} addresses for ${latest.name} in dev on ${ENVIRONMENTS[current].name}.`;
  draw(true);
  map.scrollIntoView({ block: 'nearest', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
});
form.querySelectorAll('[name=env]').forEach((input) => input.addEventListener('change', () => select(Number(input.value))));

const subnetAt = (target) => {
  const block = target.closest('[data-subnet]');
  return block ? subnets[block.dataset.subnet] : null;
};
map.addEventListener('pointerover', (e) => showLabel(subnetAt(e.target) || latest));
map.addEventListener('pointerleave', () => showLabel(latest));
map.addEventListener('click', (e) => {
  const environment = e.target.closest('[data-env]');
  if (!environment) return;
  const subnet = subnetAt(e.target);
  if (Number(environment.dataset.env) !== current) select(Number(environment.dataset.env));
  if (subnet) showLabel(subnet);
});

reset();
current = Number(new FormData(form).get('env')); // browsers restore form state on reload
draw();
let wasSmall = isSmall();
new ResizeObserver(() => { if (isSmall() !== wasSmall) { wasSmall = isSmall(); draw(); } }).observe(map);

// ── Effects further down the page ───────────────────────────────────────────
// The effects themselves are in styles.css and run on hover. For touch screens
// and keyboards this marks items as active: with a mouse once in turn when the
// group comes into view, on touch the item in the middle of the screen.
const EFFECT_GROUPS = [
  ['.levels', 'li'], ['.rule-list', 'article'], ['.net', '.port-group'], ['.access > div', '.role'], ['.shots', '.phone'],
];
const canHover = matchMedia('(hover: hover)').matches;
const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');

function playInTurn(items) {
  items.forEach((item, i) => {
    setTimeout(() => item.classList.add('active'), i * 220);
    setTimeout(() => item.classList.remove('active'), i * 220 + 900);
  });
}

for (const [group, item] of EFFECT_GROUPS) {
  const container = $(group);
  const items = [...container.querySelectorAll(item)];
  if (canHover) {
    const once = new IntersectionObserver((entries) => {
      if (!entries[0].isIntersecting) return;
      once.disconnect();
      if (!reducedMotion.matches) playInTurn(items);
    }, { rootMargin: '-25% 0px -25% 0px' });
    once.observe(container);
  } else {
    const middle = new IntersectionObserver((entries) => {
      entries.forEach((entry) => entry.target.classList.toggle('active', entry.isIntersecting));
    }, { rootMargin: '-45% 0px -45% 0px' });
    items.forEach((el) => middle.observe(el));
  }
}
