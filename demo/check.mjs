// Asks demo.js and the server it was recorded from the same questions and
// compares the answers, so a change of the API or the address rules that
// demo.js does not follow fails the build: check.mjs <url> <data.json>
import assert from 'node:assert';
import fs from 'node:fs';
import vm from 'node:vm';

const [base, dataFile] = process.argv.slice(2);
const recorded = fs.readFileSync(dataFile, 'utf8');
const data = JSON.parse(recorded);

const page = { fetch: async () => new Response(recorded) };
vm.runInNewContext(fs.readFileSync(new URL('demo.js', import.meta.url), 'utf8'), {
  window: page, location: { origin: base }, localStorage: { getItem: () => '{}' }, addEventListener() {}, Response, URL, console, crypto,
});

const login = await fetch(`${base}/v1/auth/login`, {
  method: 'POST', headers: { 'Content-Type': 'application/json', Origin: base },
  body: JSON.stringify({ email: 'demo@acme.example', password: 'demo-password-123' }),
});
assert.equal(login.status, 200, 'sign-in failed');
const headers = { cookie: login.headers.get('set-cookie').split(';')[0], Origin: base };
const read = async (res) => { const text = await res.text(); return [res.status, text ? JSON.parse(text) : null]; };
const server = async (path, method = 'GET', body) => read(await fetch(base + path, {
  method, body: body && JSON.stringify(body),
  headers: { ...headers, 'Content-Type': method === 'PATCH' ? 'application/merge-patch+json' : 'application/json' },
}));
const demo = async (path, method = 'GET', body) => read(await page.fetch(path, { method, body: body && JSON.stringify(body) }));

// Times, request ids and the like differ by nature; demo.js has no use for problem type URLs.
const VOLATILE = new Set(['type', 'instance', 'request_id', 'etag', 'as_of', 'evaluated_at', 'created_at', 'updated_at', 'startsAt', 'generatorURL', 'last_login_at', 'occurred_at']);
const plain = (v, drop = VOLATILE) => {
  if (Array.isArray(v)) return v.map((x) => plain(x, drop));
  if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).filter(([k]) => !drop.has(k)).map(([k, x]) => [k, plain(x, drop)]));
  return typeof v === 'number' ? Number(v.toFixed(9)) : v;
};
let same = 0, different = 0;
function compare(what, want, got, drop) {
  try { assert.deepStrictEqual(plain(got, drop), plain(want, drop)); same++; } catch (e) {
    different++;
    console.error(`demo.js differs from the server: ${what}\n${e.message.split('\n').slice(0, 40).join('\n')}\n`);
  }
}
const both = async (path, method, body) => compare(`${method || 'GET'} ${path} ${body ? JSON.stringify(body) : ''}`, await server(path, method, body), await demo(path, method, body));

// ── Reading ──
const aws = data.blocks.find((b) => b.name === 'aws-main');
const prod = data.stages.find((s) => s.block_id === aws.id && s.name === 'prod');
const nodes = data.subnetworks.find((n) => n.name === 'eks-nodes');
const paths = [
  '/v1/tree', '/v1/tree?depth=2', '/v1/tree?depth=3', `/v1/tree?parent=stage:${prod.id}`, '/v1/tree?region=westeurope', '/v1/tree?stage_type=dev',
  '/v1/tree?family=ipv6', '/v1/tree?label=team', '/v1/tree?label=team%3Ddata,owner!%3Dx', '/v1/tree?label=owner', '/v1/tree?stage_type=prod&region=eu-central-1',
  '/v1/orgs', '/v1/status', `/v1/status?org_id=${data.orgs[0].id}`, '/v1/alerts', '/v1/alerts?silenced=only', '/v1/alerts?silenced=exclude&limit=2&offset=1', '/v1/alert-silences', '/v1/trash', '/v1/settings',
  '/v1/audit?limit=30', '/v1/audit?limit=5&q=eks', `/v1/audit?limit=8&resource_kind=stage&resource_id=${prod.id}`, '/v1/audit?kind=stage&limit=50', '/v1/audit?actor=marco&action=create&limit=50',
  '/v1/search?q=EKS', '/v1/search?q=prod', '/v1/search?q=a&limit=5', '/v1/search?q=10.20.', '/v1/search?q=nothing-here', '/v1/search?q=',
  '/v1/lookup?q=10.20.1.5', '/v1/lookup?q=100.64.3.1', '/v1/lookup?q=10.20.0.0/20', '/v1/lookup?q=8.8.8.8', '/v1/lookup?q=foo', '/v1/lookup?q=10.80.63.1',
];
for (const [kind, child] of [['orgs', 'blocks'], ['blocks', 'stages'], ['stages', 'subnetworks'], ['subnetworks', 'secondary-ranges'], ['secondary-ranges']]) {
  for (const { id } of data[kind.replace('-', '_')]) {
    paths.push(`/v1/${kind}/${id}`);
    if (child) paths.push(`/v1/${kind}/${id}/${child}?limit=500`, `/v1/iam/policy?resource_kind=${kind.slice(0, -1)}&resource_id=${id}`);
    if (kind === 'blocks' || kind === 'stages') {
      paths.push(`/v1/${kind}/${id}/capacity-history`, ...[18, 20, 22, 24, 27, 32].map((n) => `/v1/${kind}/${id}/next-available?prefix_length=${n}&count=4`));
    }
  }
}
for (const p of paths) await both(p);

// ── Checking and refusing ──
for (const cidr of ['10.20.0.0/24', '10.20.32.0/21', '10.99.0.0/24', '10.20.60.1/24', '10.20.60.0/24', '10.20.0.0/18', 'zz', '1.2.3.4', '1.2.3.4/40', '::1/128', '300.1.1.1/24', '100.64.0.0/10']) {
  await both('/v1/validate/cidr', 'POST', { parent: { kind: 'stage', id: prod.id }, cidr });
}
for (const cidr of ['10.20.1.0/24', '10.20.32.0/21', '10.0.0.0/8', '100.64.0.0/16', '100.99.0.0/16']) await both('/v1/validate/cidr', 'POST', { parent: { kind: 'subnetwork', id: nodes.id }, cidr });
const subnetworks = `/v1/stages/${prod.id}/subnetworks`, ok = { name: 'x', subnet_type: 'internal' };
for (const body of [
  { ...ok, name: 'eks-nodes', prefix_length: 24 }, { ...ok, cidr: '10.20.0.0/24' }, { ...ok, prefix_length: 17 }, { ...ok, prefix_length: 19 },
  { ...ok, name: 'Bad Name!', prefix_length: 24 }, { ...ok, cidr: '10.99.0.0/24' }, { ...ok, cidr: '10.20.60.1/24' }, { ...ok, cidr: 'q' },
]) await both(subnetworks, 'POST', body);

// ── Writing: the same steps on both sides, on nodes with their own ids ──
const OWN_IDS = new Set([...VOLATILE, 'id', 'subnetwork_id']);
const ids = {};
async function write(path, method, body) {
  const [want, got] = [await server(path(ids.server), method, body), await demo(path(ids.demo), method, body)];
  compare(`${method} ${path('…')} ${body ? JSON.stringify(body) : ''}`, want, got, OWN_IDS);
  return { server: want[1]?.id, demo: got[1]?.id };
}
Object.assign(ids, await write(() => subnetworks, 'POST', { name: 'payments', subnet_type: 'internal', prefix_length: 23 }));
await write(() => subnetworks, 'POST', { name: 'payments-2', subnet_type: 'inbound', prefix_length: 22, region: 'x', labels: { a: 'b' } });
await write((id) => `/v1/subnetworks/${id}`, 'PATCH', { description: 'hi', cidr: '10.20.60.0/24' });
await write((id) => `/v1/subnetworks/${id}/secondary-ranges`, 'POST', { name: 'pods', kind: 'pods', cidr: '100.120.0.0/16' });
await write((id) => `/v1/subnetworks/${id}`, 'DELETE');
await write((id) => `/v1/subnetworks/${id}?recursive=true`, 'DELETE');
const trashed = async () => {
  const [want, got] = [await server('/v1/trash'), await demo('/v1/trash')];
  compare('the trash', want, got, new Set([...OWN_IDS, 'node_id', 'deleted_at', 'expires_at']));
  return { server: want[1].items[0]?.id, demo: got[1].items[0]?.id };
};
const OWN_TRASH = new Set([...OWN_IDS, 'node_id', 'deleted_at', 'expires_at']);
let bin = await trashed();
compare('restore a subnetwork', await server(`/v1/trash/${bin.server}/restore`, 'POST'), await demo(`/v1/trash/${bin.demo}/restore`, 'POST'), OWN_TRASH);
compare('with its secondary range', await server(`/v1/subnetworks/${ids.server}/secondary-ranges`), await demo(`/v1/subnetworks/${ids.demo}/secondary-ranges`), OWN_IDS);
await write((id) => `/v1/subnetworks/${id}?recursive=true`, 'DELETE');
bin = await trashed();
compare('empty the trash', await server(`/v1/trash/${bin.server}`, 'DELETE'), await demo(`/v1/trash/${bin.demo}`, 'DELETE'));
bin = await trashed();
await both(`/v1/stages/${prod.id}`);
await both('/v1/tree?depth=3');

console.log(`demo.js against the server: ${same} answers the same, ${different} different`);
process.exit(different ? 1 : 0);
