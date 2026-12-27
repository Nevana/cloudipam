// Phone layout checks, run by ui_test.js and runnable on their own against a seeded server:
//   ADMIN_PASSWORD=… node test/e2e/phone_checks.js http://localhost:8080 /tmp/shots
// Every view is opened on an iPhone 13, a 360×740 Android phone and a landscape phone, all with
// touch emulation, so (pointer: coarse) and (hover: none) apply.
const { chromium, devices } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const CONTEXTS = [
  ['iphone', devices['iPhone 13']],
  ['android360', { viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true, deviceScaleFactor: 2 }],
  ['landscape', { viewport: { width: 844, height: 390 }, isMobile: true, hasTouch: true, deviceScaleFactor: 2 }],
];

// What a screen must satisfy, measured in the page. Returns a list of problems.
function measure() {
  const vw = window.innerWidth;
  const rect = (el) => el.getBoundingClientRect();
  const shown = (el) => { const r = rect(el), s = getComputedStyle(el); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
  const name = (el) => `${el.tagName.toLowerCase()}${el.id ? '#' + el.id : ''}${typeof el.className === 'string' && el.className ? '.' + el.className.trim().split(/\s+/).join('.') : ''} "${(el.getAttribute('aria-label') || el.textContent || '').trim().replace(/\s+/g, ' ').slice(0, 24)}"`;
  const out = [];
  if (document.documentElement.scrollWidth > vw) out.push('page scrolls sideways');
  for (const sel of ['#tree', '#detail', '#admin-body', '.activity-body', '#api-body', '#status-body', '#api-nav', '.admin-side']) {
    const el = document.querySelector(sel);
    if (el && shown(el) && el.scrollWidth > el.clientWidth + 1) out.push(`${sel} scrolls sideways (${el.scrollWidth} > ${el.clientWidth})`);
  }
  const bar = document.querySelector('.topbar');
  if (shown(bar) && rect(bar).height > 56) out.push(`top bar is ${Math.round(rect(bar).height)}px`);
  const inScroller = (el) => { for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) if (/(auto|scroll)/.test(getComputedStyle(p).overflowX) && p.scrollWidth > p.clientWidth) return true; return false; };
  const small = [...document.querySelectorAll('button, a[href], input, select, summary, [role=button], .row, .api-item')].filter((el) => {
    if (!shown(el) || el.closest('[inert], dialog:not([open])')) return false;
    const r = rect(el);
    if (r.right < 0 || r.left > vw) return false;
    if (/^(checkbox|radio)$/.test(el.type)) return !el.closest('label') || rect(el.closest('label')).height < 40;
    if (el.matches('.map .seg, .tile') && r.width < 40) return false; // drawn to scale; the table below is the touch alternative
    if (el.matches('a') && !el.matches('.btn, .brand, .views a, .d-path a, .api-item') && el.closest('p, .md, li, td, dd, .empty, .notice, .problem')) return false; // links inside prose
    return r.height < 39.5 || r.width < 39.5;
  });
  for (const el of small.slice(0, 6)) out.push(`target ${Math.round(rect(el).width)}×${Math.round(rect(el).height)} ${name(el)}`);
  const inputs = [...document.querySelectorAll('input:not([type=hidden]), select, textarea')].filter((el) => shown(el) && !/^(checkbox|radio)$/.test(el.type) && parseFloat(getComputedStyle(el).fontSize) < 16);
  for (const el of inputs.slice(0, 4)) out.push(`input text is ${getComputedStyle(el).fontSize} ${name(el)}`);
  const rows = [...document.querySelectorAll('#tree .row')].filter(shown).map(rect);
  if (rows.some((r, i) => rows[i + 1] && r.bottom > rows[i + 1].top + 1)) out.push('tree rows overlap');
  const cut = [...document.querySelectorAll('main *')].filter((el) => shown(el) && (rect(el).right > vw + 1 || rect(el).left < -1) && !inScroller(el) && !el.closest('.map, [inert], .status-grid, svg'));
  for (const el of cut.slice(0, 4)) out.push(`cut off at the right: ${name(el)}`);
  return out;
}

async function phoneChecks({ browser, BASE, OUT, check, email, password }) {
  for (const [label, opts] of CONTEXTS) {
    const ctx = await browser.newContext(opts);
    const p = await ctx.newPage();
    const problems = [];
    p.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
    const at = async (what, ready) => {
      if (ready) await p.waitForSelector(ready, { timeout: 8000 });
      await p.waitForTimeout(350);
      // On a busy machine the slide-in still runs after that, and it moves the page off the screen.
      await p.waitForFunction(() => document.getAnimations().every((a) => a.playState !== 'running' || a.effect.getComputedTiming().endTime === Infinity), null, { timeout: 5000 });
      const found = await p.evaluate(measure);
      check(`${label}: ${what}`, found.length === 0, `\n  ${found.join('\n  ')}`);
      await p.screenshot({ path: `${OUT}/phone-${label}-${what.replace(/\W+/g, '-')}.png` });
    };
    await p.goto(BASE + '/');
    await p.waitForSelector('#login-screen:not([hidden])');
    // The shared read-only account of demo mode (IPAM_DEMO, on for this suite).
    await at('demo sign-in', '#login-federated button:text-is("Open the demo")');
    if (await p.locator('#forgot').isVisible()) { // only with a mail server (IPAM_SMTP_HOST)
      await p.tap('#forgot');
      await at('forgot password', '#forgot-form:not([hidden])');
      await p.goto('about:blank');
      await p.goto(BASE + '/#reset=ipam_r_phone');
      await at('new password', '#reset-form:not([hidden])');
      await p.goto('about:blank');
      await p.goto(BASE + '/#invite=ipam_r_phone');
      await at('invitation', '#reset-form:not([hidden])');
      await p.tap('#reset-form .login-back');
    }
    await p.tap('#login-federated button');
    await p.waitForSelector('#view-status:not([hidden]) .status-panel');
    await at('demo dashboard', '.demo-bar.shared');
    check(`${label}: the demo cannot edit the dashboard`, (await p.locator('.dash-edit').count()) === 0);
    await p.tap('.demo-bar button');
    await at('demo API tokens', 'dialog[open] input[name=token-name]');
    check(`${label}: the demo has no password settings`, (await p.locator('dialog [role=tab]:text-is("Security")').count()) === 0);
    await ctx.clearCookies();
    await p.goto(BASE + '/');
    await p.waitForSelector('#login-screen:not([hidden])');
    await p.fill('#login-form input[name=email]', email);
    await p.fill('#login-form input[name=password]', password);
    await p.tap('#login-form button[type=submit]');
    await p.waitForSelector('#view-status:not([hidden]) .status-panel');
    check(`${label}: no demo note for other accounts`, (await p.locator('.demo-bar').count()) === 0);
    await at('dashboard', '.status-panel');
    check(`${label}: a "Closest to full" row stays on one line`, await p.evaluate(() => [...document.querySelectorAll('.status-row.link .name:has(.par)')].every((n) => n.getBoundingClientRect().height < 26)));
    const tabs = await p.evaluate(() => { const v = document.querySelector('.views').getBoundingClientRect(); return { top: v.top, bottom: v.bottom, vh: innerHeight }; });
    check(`${label}: view tabs sit at the bottom of the screen`, tabs.bottom <= tabs.vh && tabs.top > tabs.vh / 2);

    // Every bottom bar switch plays the same slide, with nothing else moving on top of it.
    // And nothing plays again once growIn takes .grow off the view (after 1.2 s).
    const moving = (id) => p.evaluate((i) => [...new Set(document.querySelector('#view-' + i).getAnimations({ subtree: true })
      .filter((a) => a.playState !== 'finished').map((a) => a.animationName).filter((n) => n && !/^grow-/.test(n)))].join('+'), id);
    const played = [], replayed = [];
    for (const v of ['activity', 'api', 'status', 'tree', 'admin', 'status']) {
      await p.tap(`.views [data-view=${v}]`);
      await p.waitForTimeout(100);
      played.push(await moving(v));
      await p.waitForTimeout(1150);
      replayed.push(await moving(v));
    }
    check(`${label}: every tab switch plays the same slide`, played.every((n) => /^tab-(fwd|back)$/.test(n)), played.join(', '));
    check(`${label}: nothing replays after a tab switch`, replayed.every((n) => !n), replayed.join(', '));

    await p.goto(BASE + '/explorer');
    await at('explorer tree', '#tree .row');
    check(`${label}: search, alerts and account are the same size and evenly spaced`, await p.evaluate(() => {
      const [a, b, c] = ['#palette-btn', '#alerts-pill', '#user-btn'].map((s) => document.querySelector(s).getBoundingClientRect());
      return a.width === b.width && b.width === c.width && a.top === b.top && b.top === c.top && Math.abs((b.left - a.right) - (c.left - b.right)) < 1;
    }));
    check(`${label}: the filter's placeholder fits its field`, await p.evaluate(() => {
      const el = document.querySelector('#filter'), s = getComputedStyle(el), c = document.createElement('canvas').getContext('2d');
      c.font = s.font;
      return c.measureText(el.placeholder).width <= el.offsetWidth - 2 - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight);
    }));
    await p.tap('#tree-more');
    check(`${label}: ⋯ offers Expand all, Collapse all and Import`, (await p.locator('#tree-tools button').allInnerTexts()).map((t) => t.trim()).join() === 'Expand all,Collapse all,Import');
    await at('explorer more menu', '#tree-tools.open');
    await p.tap('#tree-more');
    check(`${label}: ⋯ closes its menu again`, !(await p.locator('#tree-tools').isVisible()) && (await p.getAttribute('#tree-more', 'aria-expanded')) === 'false');
    await p.tap('#tree-more');
    await p.tap('#expand-all');
    check(`${label}: choosing an action closes the ⋯ menu`, !(await p.locator('#tree-tools').isVisible()));
    await at('explorer expanded', '#tree .row .row-open');
    await p.tap('#tree-filter-toggle');
    await p.waitForSelector('#tree-filter-panel:not([hidden]) #tf-label');
    await at('explorer filters');
    await p.tap('#tree-filter-toggle');
    check(`${label}: a row opens its own details from its button, also when another is selected`, await (async () => {
      const row = p.locator('#tree .row:not(.selected):has(.k-block)').first();
      const id = await row.getAttribute('data-id');
      await row.locator('.row-open').tap();
      await p.waitForFunction((i) => document.querySelector('#detail .d-meta')?.textContent.includes(i), id, { timeout: 5000 }).catch(() => {});
      return await p.locator('#detail h1').isVisible() && (await p.locator('#detail .d-meta').textContent()).includes(id);
    })());
    await at('block detail', '#detail h1');
    await p.tap('#detail .back-tree');
    for (const kind of ['stage', 'subnetwork']) {
      await p.locator(`#tree .row:has(.kind.k-${kind})`).first().locator('.name').tap();
      await p.waitForTimeout(250);
      if (!(await p.locator('#detail h1').isVisible())) await p.locator('#tree .row.selected .row-open').tap();
      await at(`${kind} detail`, '#detail h1');
      if (kind === 'stage') {
        await p.waitForFunction(() => document.querySelector('#detail .trend') && !/^Loading/.test(document.querySelector('#detail .trend').textContent));
        check(`${label}: the ${kind}'s trend (or its note) fits the screen`, await p.evaluate(() => {
          const t = document.querySelector('#detail .trend');
          const s = t.querySelector('.trend-svg');
          return t.getBoundingClientRect().right <= innerWidth && (!s || s.getBoundingClientRect().height > 40);
        }));
        check(`${label}: the allocation map has a List toggle`, (await p.locator('.map-toggle').count()) === 1);
        await p.tap('.map-toggle');
        check(`${label}: the map list shows every range as a row`, (await p.locator('.map-row').count()) > 0 && !(await p.locator('.map').isVisible()));
        await at('stage map list');
        await p.tap('.map-toggle');
        // Zen by touch: the same page with only the essentials, and back.
        const zen = async () => { await p.tap('#user-btn'); await p.tap('#user-menu [role=menuitemcheckbox]'); };
        await zen();
        await p.waitForFunction(() => document.documentElement.dataset.view === 'zen' && !document.querySelector('#detail[aria-busy]')
          && !document.documentElement.classList.contains('zen-moving')); // the transition has finished
        check(`${label}: Zen hides the stage's details`, !(await p.locator('#detail .d-meta').isVisible()) && (await p.locator('#detail h2:has-text("History")').count()) === 0
          && (await p.locator('#detail .map').isVisible()));
        await at('stage detail zen', '#detail h1');
        await zen();
        await p.waitForSelector('#detail h2:has-text("History")');
      }
      await p.tap('#detail .back-tree');
    }
    check(`${label}: the tree shows a CIDR on every row`, await p.evaluate(() => [...document.querySelectorAll('#tree .row:has(.kind.k-block) .cidr')].every((c) => c.getBoundingClientRect().width > 0)));

    await p.tap('#palette-btn');
    await p.waitForSelector('#modal[open] .pal');
    await at('search palette');
    const pal = await p.evaluate(() => document.querySelector('#modal').getBoundingClientRect().top);
    check(`${label}: the search sits at the top`, pal < 5);
    await p.keyboard.press('Escape');
    await p.tap('#alerts-pill');
    await p.waitForSelector('#modal[open]');
    await at('alerts dialog');
    const silence = p.locator('#modal button:text-is("Silence")').first();
    if (await silence.count()) {
      await silence.tap();
      await p.waitForSelector('#modal[open] textarea[name=reason]');
      await at('silence form');
    }
    await p.keyboard.press('Escape');
    // No status bar on a phone: a server that is not ready marks the avatar, and the menu has the details.
    check(`${label}: the avatar carries no mark while the server is ready`, !(await p.evaluate(() => document.documentElement.classList.contains('server-down'))));
    await p.route('**/readyz', (r) => r.fulfill({ status: 503, contentType: 'application/json', body: '{"status":"fail","checks":{"database":{"status":"down","error":"test outage","latency_ms":1}}}' }));
    await p.tap('#user-btn');
    check(`${label}: the account menu has Zen mode, Settings, Help, System status and Sign out`, (await p.locator('#user-menu button').allTextContents()).join() === 'Zen mode,Settings,Help,System status,Sign out');
    await p.tap('#user-menu button:text-is("System status")');
    await p.waitForSelector('#modal[open] .sys');
    check(`${label}: a server that is not ready puts a red dot on the avatar`, await p.evaluate(() => document.documentElement.classList.contains('server-down')
      && getComputedStyle(document.querySelector('#user-btn'), '::after').content === '""'));
    const closed = () => p.waitForFunction(() => !document.querySelector('#modal').open); // dialogs fade out
    await p.keyboard.press('Escape');
    await closed();
    await p.unroute('**/readyz');
    await p.tap('#user-btn');
    await p.tap('#user-menu button:text-is("System status")');
    await p.waitForSelector('#modal[open] .sys');
    await p.waitForFunction(() => !document.documentElement.classList.contains('server-down'));
    await p.keyboard.press('Escape');
    await closed();
    await p.tap('#user-btn');
    await p.tap('#user-menu button:text-is("Settings")');
    await p.waitForSelector('#modal[open] .themes');
    await at('settings dialog');
    check(`${label}: dialogs show no Esc tooltip on touch`, (await p.locator('#modal .m-head .x').getAttribute('title')) === null);
    await p.tap('#modal [role=tab]:text-is("Security")');
    await p.waitForSelector('#modal input[name=new_password]');
    await at('settings security');
    await p.tap('#modal [role=tab]:text-is("API tokens")');
    await p.waitForSelector('#modal input[name=token-name]');
    await at('settings tokens');
    await p.tap('#modal [role=tab]:text-is("Appearance")');
    await p.waitForSelector('#modal .themes');
    check(`${label}: the three themes sit in one row`, await p.evaluate(() => new Set([...document.querySelectorAll('.theme-card')].map((c) => Math.round(c.getBoundingClientRect().top))).size === 1));
    await p.keyboard.press('Escape');

    await p.goto(BASE + '/activity');
    await at('activity', '#activity-body .event');
    check(`${label}: the activity filters are in a sheet`, !(await p.locator('.act-side').isVisible()));
    await p.tap('.act-filters-btn');
    await p.waitForSelector('.act-side', { state: 'visible' }).catch(() => {}); // the sheet slides in
    check(`${label}: Filters opens the sheet`, await p.locator('.act-side').isVisible());
    await at('activity filters');
    await p.tap('#act-filters-done');
    await p.tap('#activity-filters button:has-text("Trash")');
    await p.waitForSelector('#modal[open]');
    await at('trash dialog');
    await p.keyboard.press('Escape');

    await p.goto(BASE + '/admin');
    await at('admin list', '#admin-nav button');
    check(`${label}: /admin shows only the list`, !(await p.locator('#admin-body').isVisible()));
    for (const id of ['hyperscalers', 'users', 'groups', 'service-accounts', 'roles', 'providers', 'access', 'settings', 'alert-silences', 'integrations']) {
      await p.goto(`${BASE}/admin/${id}`);
      await at(`admin ${id}`, '#admin-body h1');
    }
    // Users with an open and an expired invitation, faked here.
    await p.route(/\/v1\/iam\/users\?/, async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.items.slice(0, 2).forEach((u, i) => { u.invite_expires_at = i ? '2020-01-01T00:00:00Z' : '2099-01-01T00:00:00Z'; });
      route.fulfill({ response: res, json: body });
    });
    await p.goto(`${BASE}/admin/users`);
    await at('invited users', '#admin-body .badge:text-is("Invitation expired")');
    await p.unroute(/\/v1\/iam\/users\?/);
    await p.locator('#admin-body button:has-text("New user")').tap();
    await at('new user form', '#modal input[name=email]');
    await p.keyboard.press('Escape');
    // The read-only state of what the deployment manages (IPAM_MANAGED_IAM, faked here).
    await p.route(/\/v1\/iam\/(identity-providers|groups|service-accounts)(\?.*)?$/, async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      for (const x of body.items || []) x.managed = true;
      route.fulfill({ response: res, json: body });
    });
    for (const id of ['groups', 'service-accounts', 'providers']) {
      await p.goto(`${BASE}/admin/${id}`);
      await at(`admin ${id} managed`, '#admin-body h1');
    }
    await p.unroute(/\/v1\/iam\/(identity-providers|groups|service-accounts)(\?.*)?$/);
    await p.goto(`${BASE}/admin/providers`);
    await p.locator('#admin-body button:has-text("Add provider")').tap();
    await p.waitForSelector('#modal select[name=kind]');
    await p.selectOption('#modal select[name=kind]', 'entra');
    await at('provider form', '#modal input[name=tenant_id]');
    await p.keyboard.press('Escape');
    await p.locator('dialog.unsaved button:has-text("Discard")').tap(); // a switched kind counts as a change
    await p.goto(`${BASE}/admin/integrations`);
    await p.waitForSelector('#admin-body .integ-card');
    await p.locator('.integ-card:has-text("Webhooks")').tap();
    await p.waitForSelector('#admin-body button:has-text("Add webhook")');
    await at('webhooks empty');
    await p.locator('#admin-body button:has-text("Add webhook")').tap();
    await p.waitForSelector('#admin-body .hook-form');
    await p.fill('#admin-body input[name=name]', 'phone');
    await p.fill('#admin-body input[name=url_env]', 'IPAM_WEBHOOK_PHONE_URL');
    await at('webhook form');
    await p.selectOption('#admin-body select[name=kind]', 'email');
    await at('email target form', '#admin-body textarea[name=recipients]');
    await p.selectOption('#admin-body select[name=kind]', 'slack');
    await p.locator('#admin-body .hook-form button[type=submit]').tap();
    await p.waitForSelector('#admin-body .hook');
    await at('webhooks list');
    await p.locator('#admin-body .hook button:has-text("Delete")').tap();
    await p.waitForSelector('#admin-body .hook', { state: 'detached' });
    await p.goto(`${BASE}/admin/settings`);
    await p.waitForSelector('#admin-body h1');
    await p.tap('#admin-body .back-page');
    check(`${label}: Back returns to the Admin list`, await p.locator('#admin-nav').isVisible() && !(await p.locator('#admin-body').isVisible()));
    check(`${label}: Back puts focus on the section it came from`, await p.evaluate(() => document.activeElement.matches('#admin-nav button.active')));

    await p.goto(BASE + '/api');
    await at('api list', '#api-nav .api-item');
    check(`${label}: /api shows only the list`, !(await p.locator('#api-body').isVisible()));
    await p.locator('#api-nav .api-item:has(.method)').first().tap();
    await at('api endpoint', '#api-body .back-page');
    await p.tap('#api-body .back-page');
    check(`${label}: Back returns to the API list`, await p.locator('#api-nav').isVisible());
    check(`${label}: Back puts focus on the endpoint it came from`, await p.evaluate(() => document.activeElement.matches('#api-nav .api-item.active')));

    await p.goto(BASE + '/dashboard');
    await p.waitForSelector('.status-panel');
    await p.tap('.dash-edit');
    const first = await p.locator('.status-panel').first().getAttribute('data-panel');
    await p.locator('.status-panel .mv[data-dir="1"]').first().tap();
    await p.waitForTimeout(300);
    check(`${label}: Move down reorders a dashboard panel`, (await p.locator('.status-panel').first().getAttribute('data-panel')) !== first);
    await at('dashboard edit');
    check(`${label}: the edit buttons do not cover the freshness pill`, await p.evaluate(() => {
      const a = document.querySelector('.status-fresh > div').getBoundingClientRect();
      const pillOneLine = a.height < 30;
      return pillOneLine && [...document.querySelectorAll('.dash-tools .btn:not([hidden])')].every((b) => {
        const r = b.getBoundingClientRect();
        return r.left >= a.right || r.right <= a.left || r.top >= a.bottom || r.bottom <= a.top;
      });
    }));
    check(`${label}: no script errors`, problems.length === 0, `\n  ${problems.join('\n  ')}`);
    await ctx.close();
  }
  // A tablet keeps both panes in Explorer and API.
  const ctx = await browser.newContext(devices['iPad Mini']);
  const p = await ctx.newPage();
  await p.goto(BASE + '/');
  await p.fill('#login-form input[name=email]', email);
  await p.fill('#login-form input[name=password]', password);
  await p.tap('#login-form button[type=submit]');
  await p.waitForSelector('#view-status:not([hidden]) .status-panel');
  await p.goto(BASE + '/explorer');
  await p.waitForSelector('#tree .row');
  await p.locator('#tree .row .name').first().tap();
  await p.waitForSelector('#detail h1');
  const shownBoth = async (a, b) => (await p.locator(a).isVisible()) && (await p.locator(b).isVisible());
  check('tablet: Explorer shows the tree and the details together', await shownBoth('#tree', '#detail h1'));
  check('tablet: no sideways scroll in Explorer', (await p.evaluate(measure)).every((m) => !/scrolls sideways|cut off/.test(m)));
  await p.goto(BASE + '/api');
  await p.waitForSelector('#api-nav .api-item');
  await p.locator('#api-nav .api-item:has(.method)').first().tap();
  await p.waitForSelector('#api-body h1, #api-body h2');
  check('tablet: API shows the list and the page together', await shownBoth('#api-nav', '#api-body'));
  check('tablet: API has no Back button', !(await p.locator('#api-body .back-page').isVisible()));
  await ctx.close();
}

// #82: the first open of the API page on a phone must not move the page, the main pane or the tab bar, and must
// not call scrollIntoView (on iOS Safari that call also scrolls the page). The spec is slowed by 150 ms, as on a
// real connection, so the nav paints after the view has started to slide in.
async function apiFirstOpen({ browser, BASE, check, email, password }) {
  for (const [label, opts] of [CONTEXTS[0], CONTEXTS[1], CONTEXTS[2]]) {
    const ctx = await browser.newContext(opts);
    const p = await ctx.newPage();
    await p.route('**/openapi.json', async (route) => {
      await new Promise((r) => setTimeout(r, 150));
      route.continue().catch(() => {});
    });
    await p.goto(BASE + '/');
    await p.waitForSelector('#login-screen:not([hidden])');
    await p.fill('#login-form input[name=email]', email);
    await p.fill('#login-form input[name=password]', password);
    await p.click('#login-form button[type=submit]');
    await p.waitForSelector('#view-status:not([hidden])');
    await p.waitForTimeout(400);
    await p.evaluate(() => {
      window.__scrolls = 0;
      window.__intoView = 0;
      const orig = Element.prototype.scrollIntoView;
      Element.prototype.scrollIntoView = function (...a) { window.__intoView++; return orig.apply(this, a); };
    });
    const before = await p.evaluate(() => ({ win: scrollY, main: document.querySelector('main').scrollTop, bar: document.querySelector('.views').getBoundingClientRect().top }));
    await p.tap('.views [data-view=api]');
    await p.waitForSelector('#view-api:not([hidden]) .api-item.active', { timeout: 8000 });
    await p.waitForTimeout(800);
    const after = await p.evaluate(() => ({ win: scrollY, main: document.querySelector('main').scrollTop, bar: document.querySelector('.views').getBoundingClientRect().top, intoView: window.__intoView }));
    check(`${label}: the API page does not move on its first open`,
      after.win === before.win && after.main === before.main && after.bar === before.bar,
      `(before ${JSON.stringify(before)}, after ${JSON.stringify(after)})`);
    check(`${label}: the API nav uses no scrollIntoView on first open`, after.intoView === 0, `(${after.intoView} calls)`);
    await ctx.close();
  }
}

module.exports = { phoneChecks, apiFirstOpen };

if (require.main === module) {
  const [, , BASE, OUT = '/tmp/phone-shots'] = process.argv;
  let failed = 0;
  const check = (label, ok, extra = '') => { if (!ok) failed++; console.log(`${ok ? 'PASS' : 'FAIL'} ${label} ${ok ? '' : extra}`); };
  require('fs').mkdirSync(OUT, { recursive: true });
  (async () => {
    const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || undefined });
    await phoneChecks({ browser, BASE, OUT, check, email: process.env.ADMIN_EMAIL || 'admin@cloudipam.local', password: process.env.ADMIN_PASSWORD });
    await browser.close();
    console.log(failed ? `${failed} failed` : 'all passed');
    process.exit(failed ? 1 : 0);
  })().catch((e) => { console.error(e); process.exit(2); });
}
