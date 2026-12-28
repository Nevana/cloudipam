// The backend of the browser demo. It answers the web UI's API calls inside the
// page, from data.json (recorded from a real cloudipam with sample data), so
// nothing leaves the browser and nothing survives a reload.
// The sample user holds the role allocator: reading everything, and creating,
// changing and deleting subnetworks and secondary ranges. The rules and error
// texts for those follow internal/cidr and internal/service/rules.go.
(() => {
  const realFetch = window.fetch.bind(window);
  const KIND_LIST = { org: 'orgs', block: 'blocks', stage: 'stages', subnetwork: 'subnetworks', secondary_range: 'secondary_ranges' };
  const PARENT = { block: ['org_id', 'org'], stage: ['block_id', 'block'], subnetwork: ['stage_id', 'stage'], secondary_range: ['subnetwork_id', 'subnetwork'] };
  const CHILD = { org: 'block', block: 'stage', stage: 'subnetwork', subnetwork: 'secondary_range' };
  const PATHS = { orgs: 'org', blocks: 'block', stages: 'stage', subnetworks: 'subnetwork', 'secondary-ranges': 'secondary_range' };

  // Light or dark as the visitor's system says, until they choose in the settings.
  try { if (!localStorage.getItem('ipam.prefs')) localStorage.setItem('ipam.prefs', JSON.stringify({ mode: 'system' })); } catch { /* private mode */ }

  addEventListener('click', (e) => {
    const link = e.target.closest?.('a[href="/readyz"], a[href^="/v1/"]'); // pages only a server has
    if (link) {
      e.preventDefault();
      const t = Object.assign(document.createElement('div'), { className: 'toast', textContent: 'This part is switched off in the demo.' });
      document.getElementById('toasts').append(t);
      setTimeout(() => t.remove(), 4000);
    }
    if (e.target.closest?.('.demo-hide')) document.querySelector('.demo-bar').remove();
    // A phone shows the tree or the node: the link of the note goes to the node.
    if (e.target.closest?.('.demo-try')) document.body.classList.add('show-detail');
    if (e.target.closest?.('.demo-about')) intro().showModal();
    // The dialog itself is only hit outside its content: on the backdrop.
    if (e.target === intro() || e.target.closest?.('.demo-start')) intro().close();
  }, true);

  // What the demo leaves out, once per visit; the "?" in the note shows it again.
  const intro = () => document.getElementById('demo-intro');
  addEventListener('DOMContentLoaded', () => {
    try {
      if (sessionStorage.getItem('demo.intro')) return;
      sessionStorage.setItem('demo.intro', 'shown');
    } catch { /* private mode: shown on every load */ }
    intro().showModal();
  });
  // The web UI's shortcuts would act on the page behind the dialog.
  addEventListener('keydown', (e) => { if (intro()?.open) e.stopPropagation(); }, true);

  // ── Data, moved in time so the recording always ends now ──
  let D;
  const ready = realFetch('/data.json').then((r) => r.text()).then((text) => {
    const at = Date.parse(/"recorded_at":"([^"]+)"/.exec(text)[1]);
    const shift = Date.now() - at;
    const days = Math.floor(Date.now() / 864e5) - Math.floor(at / 864e5);
    D = JSON.parse(text.replace(/\d{4}-\d\d-\d\d(T\d\d:\d\d:\d\d(\.\d+)?(Z|\+00:00))?/g, (m, time) => (time
      ? new Date(Date.parse(m) + shift).toISOString()
      : new Date(Date.parse(m) + days * 864e5).toISOString().slice(0, 10))));
  });

  // ── CIDR arithmetic (BigInt, IPv4 and IPv6) ──
  function parseIP(s) {
    if (/^\d{1,3}(\.\d{1,3}){3}$/.test(s)) {
      const o = s.split('.');
      return o.some((x) => +x > 255 || (x.length > 1 && x[0] === '0')) ? null : { n: o.reduce((a, x) => (a << 8n) + BigInt(x), 0n), bits: 32 };
    }
    if (!/^[0-9a-f:]+$/i.test(s) || !s.includes(':')) return null;
    const halves = s.split('::');
    if (halves.length > 2) return null;
    const [h, t] = halves.map((x) => (x ? x.split(':') : []));
    const fill = 8 - h.length - (t ? t.length : 0);
    if (t ? fill < 1 : fill !== 0) return null;
    const groups = t ? [...h, ...Array(fill).fill('0'), ...t] : h;
    if (groups.some((g) => !/^[0-9a-f]{1,4}$/i.test(g))) return null;
    return { n: groups.reduce((a, g) => (a << 16n) + BigInt('0x' + g), 0n), bits: 128 };
  }
  function fmtIP(n, bits) {
    if (bits === 32) return [24n, 16n, 8n, 0n].map((s) => (n >> s) & 255n).join('.');
    const g = Array.from({ length: 8 }, (_, i) => ((n >> BigInt(112 - 16 * i)) & 0xffffn).toString(16));
    const run = [...g.join(':').matchAll(/(^|(?<=:))0(:0)+(?=:|$)/g)].sort((a, b) => b[0].length - a[0].length)[0];
    if (!run) return g.join(':');
    const s = g.join(':');
    return `${s.slice(0, run.index).replace(/:$/, '')}::${s.slice(run.index + run[0].length).replace(/^:/, '')}`;
  }
  const size = (c) => 1n << BigInt(c.bits - c.len);
  const net = (s) => { const [a, l] = s.split('/'); return { ...parseIP(a), len: +l }; };
  const str = (c) => `${fmtIP(c.n, c.bits)}/${c.len}`;
  const last = (c) => c.n + size(c) - 1n;
  const contains = (a, b) => a.bits === b.bits && a.len <= b.len && b.n >= a.n && b.n <= last(a);
  const overlaps = (a, b) => contains(a, b) || contains(b, a);
  const relation = (have, want) => (str(have) === str(want) ? 'equal' : contains(have, want) ? 'contains' : 'contained_by');
  function parse(raw) { // → { c, canonical } or { error }
    const s = raw.trim(), i = s.indexOf('/');
    if (i < 0) return { error: 'add a prefix length, such as /24' };
    const a = parseIP(s.slice(0, i)), l = s.slice(i + 1);
    if (!a) return { error: `"${s.slice(0, i)}" is not an IP address` };
    if (!/^(0|[1-9]\d{0,2})$/.test(l) || +l > a.bits) return { error: `/${l} is not a prefix length for ${a.bits === 32 ? 'IPv4' : 'IPv6'}; use 0 to ${a.bits}` };
    const c = { ...a, len: +l };
    const n = c.n & ~(size(c) - 1n);
    return { c: { ...c, n }, canonical: n === c.n };
  }
  const inside = (parent, used) => used.filter((u) => contains(parent, u)).sort((a, b) => (a.n < b.n ? -1 : 1));
  function freeBlocks(parent, used, len, count) {
    const step = 1n << BigInt(parent.bits - len), list = inside(parent, used), out = [];
    let cur = parent.n;
    while (out.length < count) {
      cur = ((cur + step - 1n) / step) * step;
      if (cur + step - 1n > last(parent)) break;
      const hit = list.find((u) => u.n <= cur + step - 1n && last(u) >= cur);
      if (hit) { cur = last(hit) + 1n; continue; }
      out.push({ n: cur, bits: parent.bits, len });
      cur += step;
    }
    return out;
  }
  const largestFree = (parent, used) => {
    for (let l = parent.len; l <= parent.bits; l++) if (freeBlocks(parent, used, l, 1).length) return l;
    return null;
  };

  // ── Reading the sample estate ──
  const list = (kind) => D[KIND_LIST[kind]];
  const find = (kind, id) => list(kind).find((x) => x.id === id);
  const kids = (kind, id) => (CHILD[kind] ? list(CHILD[kind]).filter((x) => x[PARENT[CHILD[kind]][0]] === id) : [])
    .sort((a, b) => { if (!a.cidr) return a.name < b.name ? -1 : 1; const x = net(a.cidr), y = net(b.cidr); return x.bits - y.bits || (x.n < y.n ? -1 : 1); });
  const parentOf = (kind, x) => (PARENT[kind] ? find(PARENT[kind][1], x[PARENT[kind][0]]) : null);
  const ref = (kind, x) => ({ kind, id: x.id, name: x.name, cidr: x.cidr || null });
  const chain = (kind, x) => { // org first
    const out = [];
    for (let k = kind, n = x; n; [n, k] = [parentOf(k, n), PARENT[k]?.[1]]) out.unshift([k, n]);
    return out;
  };
  const figures = (family, total, allocated) => ({
    family, total: String(total), allocated: String(allocated), available: String(total > allocated ? total - allocated : 0n),
    utilization: total ? Number(allocated) / Number(total) : 0,
  });
  function capacity(kind, x) {
    const c = net(x.cidr), used = kids(kind, x.id).map((k) => net(k.cidr));
    return { ...figures(c.bits === 32 ? 'ipv4' : 'ipv6', size(c), used.reduce((a, u) => a + size(u), 0n)), largest_free_prefix: largestFree(c, used) };
  }
  function byFamily(org) {
    const of = (bits) => {
      const blocks = kids('org', org.id).filter((b) => net(b.cidr).bits === bits);
      if (!blocks.length) return null;
      const sum = (f) => blocks.reduce((a, b) => a + f(b), 0n);
      return figures(bits === 32 ? 'ipv4' : 'ipv6', sum((b) => size(net(b.cidr))), sum((b) => BigInt(capacity('block', b).allocated)));
    };
    return { ipv4: of(32), ipv6: of(128) };
  }
  function view(kind, x) { // a resource as GET returns it
    if (kind === 'org') return { ...x, block_count: kids(kind, x.id).length, capacity_by_family: byFamily(x) };
    if (kind === 'block' || kind === 'stage') return { ...x, capacity: { ...capacity(kind, x), ...(x.capacity.forecast ? { forecast: x.capacity.forecast } : {}) } };
    const total = size(net(x.cidr));
    if (kind === 'secondary_range') return { ...x, total_addresses: String(total) };
    const hs = D.get['/v1/hyperscalers?include_disabled=true'].items.find((h) => h.slug === chain(kind, x)[0][1].hyperscaler);
    const usable = total - BigInt(hs.reserved_ips_per_subnet);
    return { ...x, total_addresses: String(total), usable_addresses: String(usable > 0n ? usable : 0n), secondary_range_count: kids(kind, x.id).length };
  }
  const TAG = { org: 'hyperscaler', block: null, stage: 'stage_type', subnetwork: 'subnet_type', secondary_range: 'kind' };
  function treeNode(kind, x, depth) {
    const children = kids(kind, x.id);
    return {
      ...ref(kind, x), tag: TAG[kind] ? x[TAG[kind]] : null,
      capacity: kind === 'block' || kind === 'stage' ? capacity(kind, x) : null,
      ...(kind === 'org' ? { capacity_by_family: byFamily(x) } : {}),
      child_count: children.length,
      children: depth > 1 ? children.map((c) => treeNode(CHILD[kind], c, depth - 1)) : [],
    };
  }
  // prune keeps what the Explorer's filters match, like pruneTree in internal/service/navigation.go: labels are
  // inherited, and a node stays when every filter has applied on its path or something below it stays.
  function prune(nodes, q) {
    const on = ['label', 'region', 'stage_type', 'family'].filter((k) => q.get(k));
    if (!on.length) return nodes;
    const terms = (q.get('label') || '').split(',').filter((t) => t.trim()).map((t) => /^([^!=]+)(!=|==?)?(.*)$/.exec(t.trim()) || []);
    const matches = (labels) => terms.every(([, k, op, v]) => (op === '!=' ? labels[k?.trim()] !== v.trim() : op ? labels[k.trim()] === v.trim() : k?.trim() in labels));
    const speaks = { org: ['label'], block: ['label', 'family'], stage: ['label', 'stage_type', 'family'], subnetwork: ['label', 'region', 'family'], secondary_range: ['label', 'family'] };
    const walk = (n, inherited, done) => {
      const x = find(n.kind, n.id), labels = { ...inherited, ...x.labels };
      if (!matches(labels) || (q.get('region') && n.kind === 'subnetwork' && x.region !== q.get('region'))
        || (q.get('stage_type') && n.kind === 'stage' && x.stage_type !== q.get('stage_type'))
        || (q.get('family') && n.cidr && (n.cidr.includes(':') ? 'ipv6' : 'ipv4') !== q.get('family'))) return false;
      const now = new Set([...done, ...speaks[n.kind]]);
      n.children = n.children.filter((c) => walk(c, labels, now));
      n.child_count = n.children.length;
      return n.children.length > 0 || on.every((k) => now.has(k));
    };
    return nodes.filter((n) => walk(n, {}, []));
  }

  // ── Alerts and status: recomputed for stages, the level visitors can change ──
  const started = new Map();
  const since = (key) => started.get(key) || started.set(key, new Date().toISOString()).get(key);
  function alerts() {
    const s = D.get['/v1/settings'];
    const isStageLevel = (a) => a.labels.level === 'stage' && /^IpamCapacity(Critical|Warning)$/.test(a.labels.alertname);
    const kept = D.get['/v1/alerts'].filter((a) => !isStageLevel(a));
    const stages = D.stages.flatMap((x) => {
      const c = capacity('stage', x);
      const sev = c.utilization >= s.utilization_critical_threshold ? 'critical' : c.utilization >= s.utilization_warning_threshold ? 'warning' : null;
      if (!sev) return [];
      const [[, org], [, block]] = chain('stage', x), name = sev === 'critical' ? 'IpamCapacityCritical' : 'IpamCapacityWarning';
      const before = D.get['/v1/alerts'].find((a) => a.labels.alertname === name && a.target.node === x.id);
      return [{
        labels: { alertname: name, cidr: x.cidr, level: 'stage', node: `${block.name}/${x.name}`, org: org.name, service: 'cloudipam', severity: sev },
        annotations: {
          description: `${c.allocated} of ${c.total} addresses in ${x.cidr} are allocated to children (threshold ${Math.round((sev === 'critical' ? s.utilization_critical_threshold : s.utilization_warning_threshold) * 100)}%).`,
          summary: `stage ${block.name}/${x.name} (${x.cidr}) is ${(c.utilization * 100 - 1e-9).toFixed(1)}% allocated`,
        },
        startsAt: before?.startsAt || since(name + x.id), generatorURL: '/v1/alerts', target: { node: x.id },
      }];
    });
    const rank = (a) => (a.labels.severity === 'critical' ? 0 : 1);
    return [...stages, ...kept].sort((a, b) => rank(a) - rank(b) || (a.labels.alertname < b.labels.alertname ? -1 : a.labels.alertname > b.labels.alertname ? 1 : 0));
  }
  function status(orgId) {
    const now = new Date().toISOString(), base = D.get['/v1/status'];
    const mine = (e) => !orgId || e.path[0].id === orgId;
    const entries = ['block', 'stage'].flatMap((kind) => list(kind).map((x) => {
      const { largest_free_prefix: _, ...c } = view(kind, x).capacity;
      const path = chain(kind, x).map(([k, n], i, all) => ({ ...ref(k, n), cidr: i === all.length - 1 ? n.cidr : null }));
      return { path, level: kind, capacity: c };
    })).filter(mine);
    const split = (pick) => ({ ipv4: pick(entries.filter((e) => e.capacity.family === 'ipv4')), ipv6: pick(entries.filter((e) => e.capacity.family === 'ipv6')) });
    const act = alerts().filter((a) => { const org = orgId && find('org', orgId)?.name; return !orgId || a.labels.org === org || a.nodes?.some((n) => n.org === org); });
    const count = (sev) => act.filter((a) => a.labels.severity === sev).length;
    return {
      evaluation: { ...base.evaluation, as_of: now, evaluated_at: now },
      capacity: {
        ...base.capacity, as_of: now,
        orgs: D.orgs.filter((o) => !orgId || o.id === orgId).map((o) => ({ org: ref('org', o), capacity_by_family: byFamily(o) })),
        closest_to_full: split((l) => l.sort((a, b) => b.capacity.utilization - a.capacity.utilization).slice(0, 10)),
        running_out_soonest: split((l) => l.filter((e) => e.capacity.forecast?.exhausts_at).sort((a, b) => (a.capacity.forecast.exhausts_at < b.capacity.forecast.exhausts_at ? -1 : 1)).slice(0, 10)),
      },
      alerts: { ...base.alerts, as_of: now, counts: { warning: count('warning'), critical: count('critical'), silenced: 0 }, items: act },
    };
  }

  // ── Problems and writes ──
  class Problem extends Error { constructor(status, code, title, detail, extra) { super(detail); this.body = { type: 'about:blank', title, status, detail, code, ...extra }; } }
  const notFound = (what) => new Problem(404, 'NOT_FOUND', 'Not found', `${what} not found`);
  const invalid = (errors) => new Problem(422, 'VALIDATION_FAILED', 'Request failed validation', 'request failed validation', { errors: errors.map(([field, message]) => ({ field, code: 'VALIDATION_FAILED', message })) });
  const notInDemo = () => new Problem(403, 'PERMISSION_DENIED', 'Permission denied', 'This part is switched off in the demo');

  const LABEL = { subnetwork: ['stage', 'a subnetwork with this name already exists in the stage'], secondary_range: ['subnetwork', 'a secondary range with this name already exists in the subnetwork'] };
  function check(parentKind, parent, raw, ignore) { // like service.evaluate
    const r = parse(raw), violations = [], warnings = [], conflicts = [];
    const add = (code, message) => violations.push({ field: 'cidr', code, message });
    if (r.error) { add('CIDR_INVALID', `"${raw}" is not a valid CIDR: ${r.error}`); return { violations, warnings, conflicts, c: null }; }
    const p = str(r.c), kind = CHILD[parentKind];
    if (!r.canonical) add('CIDR_NOT_CANONICAL', `${raw} has host bits set; did you mean ${p}?`);
    // A secondary range may lie outside its subnetwork; every other child must fit its parent.
    if (parent.cidr && parentKind !== 'subnetwork' && !contains(net(parent.cidr), r.c)) add('CIDR_NOT_CONTAINED', `${p} is outside ${parentKind} "${parent.name}" (${parent.cidr})`);
    const hits = kids(parentKind, parent.id).filter((x) => x.id !== ignore && overlaps(net(x.cidr), r.c));
    hits.forEach((x) => conflicts.push({ ...ref(kind, x), relation: relation(net(x.cidr), r.c) }));
    if (hits.length) add('CIDR_OVERLAP', `${p} overlaps ${kind} "${hits[0].name}" (${hits[0].cidr})${hits.length > 1 ? ` and ${hits.length - 1} more` : ''}`);
    if (parentKind === 'subnetwork' && overlaps(net(parent.cidr), r.c)) {
      conflicts.push({ ...ref('subnetwork', parent), relation: relation(net(parent.cidr), r.c) });
      add('CIDR_OVERLAP', `${p} overlaps the primary CIDR ${parent.cidr} of subnetwork "${parent.name}"`);
    }
    // The other networks of the block. The demo keeps the default setting, which only warns.
    const stage = parentKind === 'stage' ? parent : parentKind === 'subnetwork' && find('stage', parent.stage_id), own = parentKind === 'subnetwork' ? parent.id : ignore;
    if (stage) {
      const near = [], block = find('block', stage.block_id), look = (kind, x, path) => {
        if (overlaps(net(x.cidr), r.c)) near.push([kind, x, [...path, x].map((n) => n.name).join('/')]);
      };
      const nets = kids('block', block.id).flatMap((s) => kids('stage', s.id).filter((n) => n.id !== own).map((n) => [s, n]));
      if (parentKind === 'subnetwork') nets.forEach(([s, n]) => look('subnetwork', n, [block, s]));
      nets.forEach(([s, n]) => kids('subnetwork', n.id).forEach((x) => look('secondary_range', x, [block, s, n])));
      near.forEach(([kind, x, name]) => conflicts.push({ kind, id: x.id, name, cidr: x.cidr, relation: relation(net(x.cidr), r.c) }));
      if (near.length) warnings.push({ field: 'cidr', code: 'CIDR_OVERLAP', message: `${p} overlaps ${near[0][0].replace('_', ' ')} "${near[0][2]}" (${near[0][1].cidr}) of the same block${near.length > 1 ? ` and ${near.length - 1} more` : ''}` });
    }
    return { violations, warnings, conflicts, c: r.c };
  }
  const TITLES = { CIDR_INVALID: [400, 'CIDR could not be parsed'], CIDR_NOT_CANONICAL: [422, 'CIDR has host bits set'], CIDR_NOT_CONTAINED: [422, 'CIDR is not contained in its parent'], CIDR_OVERLAP: [409, 'CIDR overlaps an existing allocation'] };
  function resolve(parentKind, parent, raw, ignore) {
    const v = check(parentKind, parent, raw, ignore);
    if (!v.violations.length) return str(v.c);
    const { code, message } = v.violations[0];
    throw new Problem(TITLES[code][0], code, TITLES[code][1], message, { errors: v.violations, ...(v.conflicts.length ? { conflicts: v.conflicts } : {}) });
  }
  function nextFree(kind, parent, len, count) {
    const p = net(parent.cidr);
    if (!Number.isInteger(len) || len < p.len || len > p.bits) throw invalid([['prefix_length', `prefix length must be between ${p.len} and ${p.bits} for parent ${parent.cidr}`]]);
    const free = freeBlocks(p, kids(kind, parent.id).map((x) => net(x.cidr)), len, count).map(str);
    if (!free.length) throw new Problem(409, 'CAPACITY_EXHAUSTED', 'No free space left in the parent', `no free /${len} left in ${parent.cidr}`);
    return free;
  }
  function record(action, kind, x, changes = []) {
    const path = Object.fromEntries(chain(kind, x).filter(([k]) => k !== 'secondary_range').map(([k, n]) => [`${k}_id`, n.id]));
    D.audit.unshift({
      id: D.audit[0].id + 1, occurred_at: new Date().toISOString(), actor: D.get['/v1/auth/session'].user.email,
      request_id: crypto.getRandomValues(new Uint32Array(3)).reduce((s, n) => s + n.toString(16).padStart(8, '0'), ''),
      action, resource: { kind, id: x.id, name: x.name }, path, changes,
      ...(action !== 'delete' ? { after: { ...x } } : { before: { ...x } }),
    });
  }
  const today = () => new Date().toISOString().slice(0, 10);
  function touchHistory(stageId) { // the trend's last point is today
    const c = capacity('stage', find('stage', stageId)), pts = D.history[stageId]?.points;
    if (!pts) return;
    if (pts.at(-1)?.day !== today()) pts.push({ day: today(), total: c.total });
    pts.at(-1).allocated = c.allocated;
  }
  function validate(kind, b, parentId, self) {
    const e = [];
    if ('name' in b || !self) if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(b.name || '')) e.push(['name', "must be a lower-case slug (a-z, 0-9, '-'; 1-63 chars)"]);
    if (kind === 'subnetwork' && ('subnet_type' in b || !self) && !D.get['/v1/subnet-types'].items.some((t) => t.slug === b.subnet_type)) e.push(['subnet_type', 'must be one of the subnet types']);
    if (kind === 'secondary_range' && ('kind' in b || !self) && !['pods', 'services'].includes(b.kind)) e.push(['kind', 'must be pods or services']);
    if (kind === 'secondary_range' && !self && !b.cidr) e.push(['cidr', 'is required']);
    if (kind === 'subnetwork' && !self && !b.cidr && b.prefix_length == null) e.push(['cidr', 'give a cidr or a prefix_length']);
    if ((b.description || '').length > 2048) e.push(['description', 'must be at most 2048 characters']);
    if (e.length) throw invalid(e);
    if (b.name && list(kind).some((x) => x.id !== self && x.name === b.name && x[PARENT[kind][0]] === parentId)) throw new Problem(409, 'DUPLICATE', 'Resource already exists', LABEL[kind][1]);
  }
  function create(kind, parentId, b) {
    const parentKind = PARENT[kind][1], parent = find(parentKind, parentId);
    if (!parent) throw notFound(parentKind);
    validate(kind, b, parentId);
    const cidr = b.cidr ? resolve(parentKind, parent, b.cidr) : nextFree(parentKind, parent, b.prefix_length, 1)[0];
    const now = new Date().toISOString();
    const x = {
      id: crypto.randomUUID ? crypto.randomUUID() : '00000000-0000-4000-8000-' + String(Date.now()).slice(-12), [PARENT[kind][0]]: parentId, name: b.name,
      ...(kind === 'subnetwork' ? { subnet_type: b.subnet_type, cidr, region: b.region || null, cloud_ref: b.cloud_ref || null } : { kind: b.kind, cidr }),
      description: b.description || '', labels: b.labels || {}, revision: 1, created_at: now, updated_at: now,
    };
    list(kind).push(x);
    record('create', kind, x);
    if (kind === 'subnetwork') touchHistory(parentId);
    return view(kind, x);
  }
  function update(kind, x, b) {
    const [key, parentKind] = PARENT[kind];
    validate(kind, b, x[key], x.id);
    const next = { ...x };
    if ('cidr' in b) next.cidr = resolve(parentKind, find(parentKind, x[key]), b.cidr, x.id);
    if (kind === 'subnetwork' && next.cidr !== x.cidr) {
      const hit = kids(kind, x.id).find((r) => overlaps(net(r.cidr), net(next.cidr)));
      if (hit) throw new Problem(409, 'CIDR_OVERLAP', TITLES.CIDR_OVERLAP[1], `${next.cidr} overlaps secondary_range "${hit.name}" (${hit.cidr})`);
    }
    for (const k of ['name', 'subnet_type', 'kind', 'region', 'cloud_ref', 'description', 'labels']) if (k in b && k in x) next[k] = b[k];
    const changes = Object.keys(b).filter((k) => JSON.stringify(next[k]) !== JSON.stringify(x[k])).map((k) => ({ field: k, old: x[k], new: next[k] }));
    Object.assign(x, next, { revision: x.revision + 1, updated_at: new Date().toISOString() });
    record('update', kind, x, changes);
    if (kind === 'subnetwork') touchHistory(x[key]);
    return view(kind, x);
  }
  const trash = []; // newest first; the visitor may only delete subnetworks and secondary ranges
  function toTrash(x) {
    const at = new Date(), below = kids('subnetwork', x.id);
    trash.unshift({ rows: [['subnetwork', x], ...below.map((r) => ['secondary_range', r])], entry: {
      id: crypto.randomUUID(), kind: 'subnetwork', node_id: x.id, parent_id: x.stage_id, parent: chain('stage', find('stage', x.stage_id)).map(([, n]) => n.name).join(' / '),
      name: x.name, cidr: x.cidr, deleted_at: at.toISOString(), deleted_by: D.get['/v1/auth/session'].user.email,
      expires_at: new Date(+at + D.get['/v1/settings'].trash_retention_days * 864e5).toISOString() } });
  }
  function restore(t) {
    const [, x] = t.rows[0], hit = kids('stage', x.stage_id).find((n) => n.name === x.name || overlaps(net(n.cidr), net(x.cidr)));
    if (hit?.name === x.name) throw new Problem(409, 'DUPLICATE', 'Resource already exists', `subnetwork ${x.name} cannot be restored: Key (stage_id, name)=(${x.stage_id}, ${x.name}) already exists.`);
    if (hit) throw new Problem(409, 'CIDR_OVERLAP', TITLES.CIDR_OVERLAP[1], 'the range was allocated again');
    trash.splice(trash.indexOf(t), 1);
    t.rows.forEach(([kind, y]) => { list(kind).push(y); record('create', kind, y); });
    touchHistory(x.stage_id);
    return t.entry;
  }
  function remove(kind, x, recursive) {
    const below = kids(kind, x.id);
    if (below.length && !recursive) throw new Problem(409, 'HAS_CHILDREN', 'Resource still has children', `${kind} has ${below.length} ${CHILD[kind]} child(ren); pass recursive=true to delete the whole subtree`);
    if (kind === 'subnetwork') toTrash(x);
    record('delete', kind, x);
    below.forEach((c) => remove(CHILD[kind], c, true));
    D[KIND_LIST[kind]] = list(kind).filter((y) => y !== x);
    if (kind === 'subnetwork') touchHistory(x.stage_id);
  }
  function audit(q) {
    const kinds = q.getAll('kind').flatMap((k) => k.split(',')).filter(Boolean), actions = q.getAll('action').flatMap((k) => k.split(',')).filter(Boolean);
    const has = (s, t) => (s || '').toLowerCase().includes(t.toLowerCase());
    const rk = q.get('resource_kind'), id = q.get('resource_id'), limit = +q.get('limit') || 50;
    const hits = D.audit.filter((e) => (!q.get('cursor') || e.id < +q.get('cursor'))
      && (!rk || (id ? e.path?.[`${rk}_id`] === id || e.resource.id === id : e.resource.kind === rk))
      && (!kinds.length || kinds.includes(e.resource.kind)) && (!actions.length || actions.includes(e.action))
      && (!q.get('actor') || has(e.actor, q.get('actor'))) && (!q.get('request_id') || e.request_id === q.get('request_id'))
      && (!q.get('q') || has(e.resource.name, q.get('q')) || has(e.actor, q.get('q')) || e.resource.id === q.get('q'))
      && (!q.get('since') || Date.parse(e.occurred_at) >= Date.parse(q.get('since'))));
    const page = hits.slice(0, limit);
    return { items: page.map(({ after: _, before: __, ...e }) => e), next_cursor: hits.length > limit ? String(page.at(-1).id) : null };
  }

  // ── Routing ──
  function answer(method, u, body) { // → [status, body, headers]
    const p = u.pathname, q = u.searchParams, full = p + u.search;
    if (method === 'POST') {
      if (p === '/v1/auth/login') return [200, D.get['/v1/auth/session']];
      if (p === '/v1/auth/logout') return [204];
      if (p === '/v1/iam/test-permissions') return [200, { resource: body.resource, super_admin: false, permissions: D.permissions }];
      if (p === '/v1/validate/cidr') {
        const parent = find(body.parent.kind, body.parent.id);
        if (!parent) throw notFound(body.parent.kind);
        const v = check(body.parent.kind, parent, body.cidr, body.ignore_id);
        return [200, { valid: !v.violations.length, canonical_cidr: v.c && str(v.c), total_addresses: v.c && String(size(v.c)), violations: v.violations, warnings: v.warnings, conflicts: v.conflicts }];
      }
    }
    if (method === 'PUT' && p === '/v1/auth/dashboard') { D.get[p].layout = body.layout?.length ? body.layout : null; return [204]; }
    const m = /^\/v1\/(orgs|blocks|stages|subnetworks|secondary-ranges)(?:\/([^/]+)(?:\/([a-z-]+))?)?$/.exec(p);
    if (m) {
      const kind = PATHS[m[1]], x = m[2] && find(kind, m[2]), sub = m[3];
      if (m[2] && !x) throw notFound(kind);
      if (method === 'GET') {
        if (!m[2]) return [200, { items: D.orgs.map((o) => view('org', o)), next_cursor: null }];
        if (!sub) return [200, view(kind, x)];
        if (sub === 'next-available') return [200, { parent: ref(kind, x), prefix_length: +q.get('prefix_length'), candidates: nextFree(kind, x, +q.get('prefix_length'), +q.get('count') || 1) }];
        if (sub === 'capacity-history') return [200, D.history[x.id]];
        if (PATHS[sub] === CHILD[kind]) return [200, { items: kids(kind, x.id).map((c) => view(CHILD[kind], c)), next_cursor: null }];
      }
      const child = sub && PATHS[sub];
      if (method === 'POST' && (child === 'subnetwork' || child === 'secondary_range') && child === CHILD[kind]) return [201, create(child, x.id, body)];
      if (!sub && (kind === 'subnetwork' || kind === 'secondary_range')) {
        if (method === 'PATCH') return [200, update(kind, x, body)];
        if (method === 'DELETE') { remove(kind, x, q.get('recursive') === 'true'); return [204]; }
      }
      throw notInDemo();
    }
    const [, trashId, back] = /^\/v1\/trash\/([^/]+)(\/restore)?$/.exec(p) || [];
    if (trashId) {
      const t = trash.find((e) => e.entry.id === trashId);
      if (!t) throw new Problem(404, 'NOT_FOUND', 'Resource not found', `trash entry ${trashId} not found`);
      if (method === 'POST' && back) return [200, restore(t)];
      if (method === 'DELETE' && !back) { trash.splice(trash.indexOf(t), 1); return [204]; }
    }
    if (method !== 'GET') throw notInDemo();
    if (p === '/v1/tree') {
      const parent = q.get('parent');
      if (parent) { const [k, id] = parent.split(':'); return [200, { nodes: kids(k, id).map((c) => treeNode(CHILD[k], c, 1)) }]; }
      const roots = [...D.orgs].sort((a, b) => (a.name < b.name ? -1 : 1));
      return [200, { nodes: prune(roots.map((o) => treeNode('org', o, +q.get('depth') || 9)), q) }];
    }
    if (p === '/v1/lookup') {
      const raw = q.get('q').trim(), ip = raw.includes('/') ? null : parseIP(raw), r = ip ? { c: { ...ip, len: ip.bits } } : parse(raw);
      if (!r.c) throw new Problem(400, 'CIDR_INVALID', 'CIDR could not be parsed', 'q must be an IP address or CIDR', { errors: [{ field: 'q', code: 'CIDR_INVALID', message: `ParseAddr("${raw}"): unable to parse IP` }] });
      const matches = [];
      const walk = (kind, x) => {
        const below = kids(kind, x.id).filter((c) => contains(net(c.cidr), r.c));
        if (!below.length && x.cidr) matches.push({ path: chain(kind, x).map(([k, n]) => ref(k, n)) });
        below.forEach((c) => walk(CHILD[kind], c));
      };
      D.orgs.forEach((o) => walk('org', o));
      D.secondary_ranges.filter((x) => contains(net(x.cidr), r.c)).forEach((x) => matches.push({ path: chain('secondary_range', x).map(([k, n]) => ref(k, n)) }));
      return [200, { query: str(r.c), matches }];
    }
    if (p === '/v1/search') {
      const raw = (q.get('q') || '').trim(), want = raw.toLowerCase(), limit = +q.get('limit') || 100;
      if (!raw) throw new Problem(400, 'MALFORMED_REQUEST', 'Malformed request', 'q must be a part of a name or CIDR (at most 100 characters)');
      const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
      const found = ['org', 'block', 'stage', 'subnetwork', 'secondary_range'].flatMap((kind, depth) => list(kind)
        .filter((x) => x.name.toLowerCase().includes(want) || (x.cidr || '').startsWith(want))
        .map((x) => ({ name: x.name.toLowerCase(), depth, cidr: x.cidr && net(x.cidr), path: chain(kind, x).map(([k, n]) => ref(k, n)) })));
      found.sort((a, b) => (a.name !== want) - (b.name !== want) || !a.name.startsWith(want) - !b.name.startsWith(want) || a.depth - b.depth
        || cmp(a.name, b.name) || cmp(a.path[0].name, b.path[0].name) || (a.cidr ? a.cidr.bits - b.cidr.bits || cmp(a.cidr.n, b.cidr.n) : 0));
      return [200, { query: raw, matches: found.slice(0, limit).map((m) => ({ path: m.path })), truncated: found.length > limit }];
    }
    if (p === '/v1/audit') return [200, audit(q)];
    if (p.startsWith('/v1/audit/')) {
      const e = D.audit.find((x) => String(x.id) === p.slice(10));
      if (!e) throw notInDemo();
      return [200, e];
    }
    if (p === '/v1/alerts') {
      const all = q.get('silenced') === 'only' ? [] : alerts(), from = +q.get('offset') || 0;
      return [200, all.slice(from, from + (+q.get('limit') || all.length)),
        { 'X-Total-Count': String(all.length), 'X-Critical-Count': String(all.filter((a) => a.labels.severity === 'critical').length) }];
    }
    if (p === '/v1/status') return [200, status(q.get('org_id'))];
    if (p === '/v1/trash') return [200, { items: trash.map((t) => t.entry) }];
    if (p === '/v1/iam/policy' && q.get('resource_kind') !== 'root') {
      const x = find(q.get('resource_kind'), q.get('resource_id'));
      if (!x) throw notFound('resource');
      const root = D.get['/v1/iam/policy?resource_kind=root'];
      return [200, { resource: { kind: q.get('resource_kind'), id: x.id, name: x.name }, etag: 'demo', bindings: [], inherited: root.bindings.map((b) => ({ from: root.resource, ...b })) }];
    }
    const hit = D.get[full] || D.get[p];
    if (hit) return [200, hit];
    throw notInDemo();
  }

  window.fetch = async (input, init = {}) => {
    const to = String(input);
    if (!/^\/(v1\/|readyz)/.test(to)) return realFetch(input, init);
    await ready;
    const method = init.method || 'GET';
    let status, body, extra;
    try {
      [status, body, extra] = answer(method, new URL(to, location.origin), init.body ? JSON.parse(init.body) : undefined);
    } catch (e) {
      if (!(e instanceof Problem)) { console.error('demo backend', method, to, e); e = new Problem(500, 'INTERNAL', 'Internal error', 'the demo could not answer this'); }
      [status, body] = [e.body.status, e.body];
    }
    // A copy, so the page never holds the demo's own objects.
    return new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...extra } });
  };
})();
