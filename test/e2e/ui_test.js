// UI smoke test against a server seeded with scripts/seed-demo.sh.
//   ADMIN_PASSWORD=… node test/e2e/ui_test.js http://localhost:8080 /tmp/shots
// The server sends its mail to 127.0.0.1:E2E_SMTP_PORT (IPAM_SMTP_*), where this test takes it.
// Env: PLAYWRIGHT_MODULE (path to playwright or playwright-core), CHROME_PATH (browser binary),
//      ADMIN_EMAIL (default admin@cloudipam.local), ADMIN_PASSWORD.
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const { phoneChecks, apiFirstOpen } = require('./phone_checks');
const [, , BASE, OUT] = process.argv;
const ADMIN_EMAIL = process.env.ADMIN_EMAIL || 'admin@cloudipam.local';
const ADMIN_PASSWORD = process.env.ADMIN_PASSWORD;

let passed = 0, failed = 0;
const check = (label, ok, extra = '') => {
  if (ok) { passed++; console.log(`PASS ${label}`); } else { failed++; console.log(`FAIL ${label} ${extra}`); }
};

// paintsOf counts how often the content of `selector` is replaced while `action` runs: a swap that adds nodes counts once.
async function paintsOf(page, selector, action, settleMs = 700) {
  await page.evaluate((sel) => {
    window.__paints = 0; window.__obs?.disconnect();
    window.__obs = new MutationObserver((m) => { if (m.some((x) => x.addedNodes.length)) window.__paints++; });
    window.__obs.observe(document.querySelector(sel), { childList: true, subtree: true });
  }, selector);
  await action();
  await page.waitForTimeout(settleMs);
  return page.evaluate(() => window.__paints);
}

// mailbox takes the server's mails; next() waits for one and returns its text.
function mailbox(port) {
  const mails = [];
  require('net').createServer((c) => {
    let data = null;
    c.write('220 stub\r\n');
    require('readline').createInterface({ input: c }).on('line', (l) => {
      if (data !== null) {
        if (l !== '.') { data += l + '\n'; return; }
        mails.push(data.replace(/=\n/g, '').replace(/=([0-9A-F]{2})/g, (_, x) => String.fromCharCode(parseInt(x, 16))));
        data = null;
      } else if (l === 'DATA') { data = ''; c.write('354 go\r\n'); return; }
      c.write('250 ok\r\n');
    });
    c.on('error', () => {});
  }).listen(port, '127.0.0.1').unref();
  return { next: async () => { for (let i = 0; i < 100 && !mails.length; i++) await new Promise((r) => setTimeout(r, 100)); return mails.shift() || ''; } };
}

async function signIn(page, email, password) {
  await page.waitForSelector('#login-screen:not([hidden])');
  await page.fill('#login-form input[name=email]', email);
  await page.fill('#login-form input[name=password]', password);
  await page.click('#login-form button[type=submit]');
  // Home is the dashboard; the tests start from the Explorer.
  await page.waitForSelector('#view-status:not([hidden])');
  const home = await page.evaluate(() => location.pathname);
  await page.click('.views [data-view=tree]');
  await page.waitForSelector('#tree .row');
  await page.waitForTimeout(400);
  return home;
}

// The Explorer starts collapsed. Open orgs, blocks and stages, keep subnetworks shut.
async function expandToStages(page) {
  await page.click('#expand-all');
  for (let n = await page.locator('#tree .row:has(.k-subnetwork) .caret.open').count(); n > 0; n--) {
    await page.locator('#tree .row:has(.k-subnetwork) .caret.open').first().click();
  }
}

const title = (page) => page.locator('#detail h1').textContent();

// The first evaluation runs before the demo seed, so the evaluation panels
// fill only after the next run (up to a minute); re-open the view until they do.
async function openStatus(p) {
  for (let i = 0; i < 20; i++) {
    await p.keyboard.press('g');
    await p.keyboard.press('s');
    try {
      await p.waitForSelector('#view-status:not([hidden]) .status-panel:has(h2:text-is("Closest to full")) .status-row', { timeout: 5000 });
      return true;
    } catch { /* not evaluated yet */ }
  }
  return false;
}

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || undefined, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 860 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  const problems = [];
  const watch = (p, tag) => {
    p.on('console', (m) => { if ((m.type() === 'error' || m.type() === 'warning') && !/status of (401|403|409)/.test(m.text())) problems.push(`${tag} ${m.type()}: ${m.text()}`); });
    p.on('pageerror', (e) => problems.push(`${tag} pageerror: ${e.message}`));
  };
  watch(page, 'admin');

  // ── first paint while signed out: only boot.js has run (app.js is held back), so the chrome must already be hidden
  for (const [label, opts] of [['desktop', {}], ['phone', { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true }]]) {
    for (const signedIn of [false, true]) {
      const ctx = await browser.newContext(opts);
      const p = await ctx.newPage();
      await p.route('**/app.js', (r) => r.abort());
      if (signedIn) await p.addInitScript(() => localStorage.setItem('ipam.me', '{"email":"x"}'));
      await p.goto(BASE + '/');
      const shown = await p.evaluate((qs) => qs.map((q) => getComputedStyle(document.querySelector(q)).display !== 'none'), ['.topbar .views', 'main', ...(opts.isMobile ? [] : ['.statusbar'])]);
      check(`${label}: before app.js runs, ${signedIn ? 'the app chrome is drawn' : 'no app chrome is drawn when signed out'}`, shown.every((x) => x === signedIn), shown.join());
      await ctx.close();
    }
  }

  // ── sign-in screen
  await page.goto(BASE + '/');
  await page.waitForSelector('#login-screen:not([hidden])');
  check('signed-out visitors see the sign-in screen', await page.locator('#login-form').isVisible());
  await page.screenshot({ path: `${OUT}/00-login.png` });
  await page.fill('#login-form input[name=email]', ADMIN_EMAIL);
  await page.fill('#login-form input[name=password]', 'definitely-wrong');
  await page.click('#login-form button[type=submit]');
  await page.waitForSelector('#login-error:not([hidden])');
  check('wrong password shows an error', (await page.locator('#login-error').textContent()).includes('invalid'));
  await page.click('#login-form .reveal');
  check('show reveals the typed password', (await page.locator('#login-form input[name=password]').getAttribute('type')) === 'text');
  await page.click('#login-form .reveal');
  check('hide masks it again', (await page.locator('#login-form input[name=password]').getAttribute('type')) === 'password');
  await page.evaluate(() => { // what the dashboard holds at the moment the app is shown
    window.__shown = null;
    new MutationObserver(() => { if (window.__shown === null && !document.documentElement.classList.contains('signed-out')) window.__shown = document.querySelector('#status-body').childElementCount; })
      .observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
  });
  check('sign-in lands on the dashboard, the home view', (await signIn(page, ADMIN_EMAIL, ADMIN_PASSWORD)) === '/dashboard');
  check('the app shows once its dashboard is drawn', (await page.evaluate(() => window.__shown)) > 0);
  await page.addInitScript(() => { // a reload shows the page when the route's view is drawn, never the Explorer first
    window.__reloadShown = null;
    new MutationObserver(() => {
      if (window.__reloadShown !== null || !document.documentElement || document.documentElement.classList.contains('booting')) return;
      if (!document.querySelector('#view-tree')) return;
      window.__reloadShown = { tree: !document.querySelector('#view-tree').hidden, status: document.querySelector('#status-body').childElementCount };
    }).observe(document, { attributes: true, subtree: true, attributeFilter: ['class'] }); // the root does not exist yet when this runs
  });
  await page.goto(BASE + '/dashboard');
  await page.waitForSelector('#view-status:not([hidden]) #status-body > *');
  const shown = await page.evaluate(() => window.__reloadShown);
  check('a reload on the dashboard shows the dashboard, not the Explorer first', shown && !shown.tree && shown.status > 0, JSON.stringify(shown));
  await page.click('.views [data-view=tree]');
  await page.waitForSelector('#tree .row');
  await expandToStages(page);
  check('admin sees the tree', (await page.locator('#tree .row').count()) >= 6);
  check('avatar shows initials', ((await page.locator('#user-btn').textContent()) || '').length >= 1);
  check('admin sees the Admin view', await page.locator('.views [data-view=admin]').isVisible());
  check('first org selected', (await title(page)) === 'corp.internal');
  check('the address names the selected org', /^\/explorer\/org\/[0-9a-f-]{36}$/.test(await page.evaluate(() => location.pathname)));
  check('health dot ok', await page.locator('#health .dot.ok').count() === 1);
  check('the server status sits in the status bar and reads "Server OK"', (await page.locator('.statusbar #health').innerText()).trim() === 'Server OK');
  check('the top bar has no separate settings or help button', (await page.locator('.topbar #settings-btn, .topbar #help-btn, .topbar #health').count()) === 0);
  check('the alerts bell names its count and shows a badge only when there are alerts', await page.evaluate(() => {
    const b = document.querySelector('#alerts-pill'), n = b.querySelector('.bell-n');
    return b.getAttribute('aria-label') === (n.hidden ? 'No alerts' : `${n.textContent} alert${n.textContent === '1' ? '' : 's'}`) && !!b.querySelector('svg');
  }));
  await page.hover('#health');
  await page.waitForSelector('#tooltip:not([hidden])');
  check('hovering the health dot explains it', /Server ready: database ok .* not your alerts/.test(await page.locator('#tooltip').textContent()));
  await page.click('#health');
  await page.waitForSelector('dialog[open] #sys-eval dl');
  check('the health dot opens the system status', (await page.locator('dialog[open] .sys').textContent()).includes('Schema migrations applied'));
  await page.screenshot({ path: `${OUT}/11-system-status.png` });
  await page.keyboard.press('Escape');
  await page.waitForSelector('dialog[open]', { state: 'detached' }); // dialogs fade out
  await page.hover('#detail .stat >> nth=0');
  await page.waitForSelector('#tooltip:not([hidden])');
  check('stat cards explain their figure', (await page.locator('#tooltip').textContent()).startsWith('Hyperscaler:'));
  await page.mouse.move(5, 600);
  await page.screenshot({ path: `${OUT}/01-tree.png` });

  // ── explorer basics
  const histBefore = await page.evaluate(() => history.length);
  await page.keyboard.press('j');
  await page.waitForTimeout(300);
  check('j moves to block', (await title(page)) === 'vpc-main');
  check('keyboard moves rewrite the address instead of adding history', /^\/explorer\/block\//.test(await page.evaluate(() => location.pathname))
    && (await page.evaluate(() => history.length)) === histBefore);
  check('allocation map segments', await page.locator('.map .seg.item').count() === 2);
  check('a newly shown node fills its allocation bar from empty',
    (await page.locator('.map .seg.item').first().evaluate((el) => getComputedStyle(el).animationName)) === 'grow-x');
  check('the free space is its own segment', (await page.locator('.map .seg.gap.free').getAttribute('aria-label')) === 'free 172.16.192.0/18: create here');
  const stageRows = () => page.locator('#tree .row:has-text("172.16.0.0/17")').count();
  await page.click('#tree .row.selected .name');
  check('clicking an open node collapses it', (await stageRows()) === 0);
  await page.click('#tree .row.selected .name');
  check('clicking it again expands it', (await stageRows()) === 1);
  await page.hover('.map .seg.item >> nth=0');
  check('hovering a segment describes it below the bar', /prod\s*172\.16\.0\.0\/17\s*172\.16\.0\.0 – 172\.16\.127\.255\s*32,768 addresses · 50% of 172\.16\.0\.0\/16/.test(await page.locator('.map-info').innerText()),
    await page.locator('.map-info').innerText());
  await page.screenshot({ path: `${OUT}/13-alloc-hover.png` });
  await page.click('.map .seg.gap.free');
  await page.waitForSelector('.map-place-form input[name=name]');
  check('clicking free space opens a short form there', (await page.locator('.map-place-form .mono').textContent()) === '172.16.192.0'
    && (await page.locator('.map-place-form select[aria-label=Size]').inputValue()) === '18');
  await page.click('.map-place-form button:has-text("More fields")');
  await page.waitForSelector('dialog[open] input[name=cidr]');
  check('More fields opens the full form with the range', (await page.locator('dialog[open] input[name=cidr]').inputValue()) === '172.16.192.0/18');
  await page.keyboard.press('Escape');
  await page.waitForSelector('dialog[open]', { state: 'detached' }); // dialogs fade out; shortcuts wait for that
  await page.mouse.move(5, 600);
  check('leaving the bar shows the overview again', (await page.locator('.map-info').innerText()).startsWith('172.16.0.0/16'));
  await page.waitForSelector('#detail .trend-svg');
  check('a stage shows its capacity trend with the forecast note', (await page.locator('#detail .trend-svg .used').count()) === 1
    && /^(Forecast: full on \d{4}-\d\d-\d\d|No forecast)/.test(await page.locator('#detail .trend-note').innerText()));
  await page.keyboard.press('/');
  await page.keyboard.type('k8s-nodes');
  await page.waitForSelector('.pal-item');
  await page.keyboard.press('Enter');
  await page.waitForTimeout(400);
  check('palette jumps to subnetwork', (await title(page)) === 'k8s-nodes-a');
  check('the detail pane shows the path above the title',
    (await page.locator('#detail .d-path a').allTextContents()).join(' / ') === 'eu.region.acme / core-eu-1 / prod');
  const tabX = () => page.locator('.views [data-view=status]').evaluate((el) => el.getBoundingClientRect().x);
  const xHere = await tabX();
  await page.click('.views [data-view=status]');
  await page.waitForSelector('#view-status:not([hidden])');
  const xThere = await tabX();
  await page.goBack();
  await page.waitForSelector('#view-tree:not([hidden])');
  check('the tabs stay put when switching views', xHere === xThere && (await page.locator('.topbar .crumbs').count()) === 0, `${xHere} vs ${xThere}`);
  await page.click('#detail .d-path a:has-text("core-eu-1")');
  await page.waitForTimeout(300);
  check('a path link selects that ancestor', (await title(page)) === 'core-eu-1');
  await page.goBack();
  await page.waitForTimeout(300);
  await page.keyboard.press('h');
  await page.waitForTimeout(500);
  check('h goes to parent stage', (await title(page)) === 'prod');

  // ── expand / collapse all
  const prodId = await page.locator('#tree .row.selected').getAttribute('data-id');
  await page.click('#collapse-all');
  await page.waitForTimeout(300);
  const rowsBefore = await page.locator('#tree .row').count();
  await page.click('#expand-all');
  await page.waitForTimeout(200);
  const rowsOpen = await page.locator('#tree .row').count();
  check('expand all opens every node', rowsOpen > rowsBefore && (await page.locator('#tree .caret.shut').count()) === 0, `${rowsBefore} → ${rowsOpen}`);
  await page.click('#collapse-all');
  await page.waitForTimeout(300);
  check('collapse all leaves only the orgs and selects the org of a hidden node',
    (await page.locator('#tree .row').count()) === (await page.locator('#tree .row .k-org').count()) && (await title(page)) === 'eu.region.acme',
    await title(page));
  await page.locator('#tree').focus();
  await page.keyboard.press('+');
  await page.waitForTimeout(200);
  check('+ expands the whole tree', (await page.locator('#tree .row').count()) === rowsOpen);
  await page.evaluate(() => { // a node's details (with access and history) paint once, not in stages
    window.__paints = 0;
    new MutationObserver((m) => { window.__paints += m.filter((x) => x.addedNodes.length).length; }).observe(document.querySelector('#detail'), { childList: true, subtree: true });
  });
  await page.click(`#tree .row[data-id="${prodId}"] .name`);
  await page.waitForTimeout(600);
  const paints = await page.evaluate(() => window.__paints);
  check('selecting a node paints its details once', paints === 1, `(${paints} paints)`);

  // ── access section on the stage
  await page.waitForSelector('.access-table tbody tr');
  const access = await page.locator('.access').textContent();
  check('access shows the direct allocator binding', access.includes('IPAM Allocator') && access.includes('netops'));
  check('access shows the binding inherited from the org', access.includes('inherited from org eu.region.acme') && access.includes('alice@acme.test'));
  await page.click('.access button:has-text("Grant access")');
  await page.waitForSelector('dialog[open].side .picker label');
  check('grant opens as a side panel', (await page.locator('dialog[open]').boundingBox()).x > 300);
  await page.fill('dialog input[type=search]', 'bob');
  await page.click('dialog .picker label:has-text("bob@acme.test") input');
  await page.selectOption('dialog .role-row select', 'roles/ipam.viewer');
  check('the panel describes the chosen role', ((await page.locator('dialog .role-row .help').textContent()) || '').length > 10);
  await page.screenshot({ path: `${OUT}/02-grant.png` });
  await page.click('dialog button:has-text("Grant")');
  await page.waitForSelector('dialog', { state: 'hidden' });
  const bobRow = page.locator('.access-table tr:has-text("bob@acme.test")');
  check('granted role appears in the principal row', (await bobRow.textContent()).includes('IPAM Viewer'));
  await bobRow.locator('button.edit').click();
  await page.waitForSelector('dialog[open].side .role-row select');
  check('the pencil edits that principal', (await page.locator('dialog .m-head').textContent()).includes('Edit access to stage prod')
    && (await page.locator('dialog .role-row select').inputValue()) === 'roles/ipam.viewer');
  await page.click('dialog button:has-text("Add another role")');
  await page.locator('dialog .role-row select').nth(1).selectOption('roles/ipam.allocator');
  await page.click('dialog button:has-text("Save")');
  await page.waitForSelector('dialog', { state: 'hidden' });
  const bobRoles = await bobRow.textContent();
  check('saving the panel gives the principal both roles', bobRoles.includes('IPAM Viewer') && bobRoles.includes('IPAM Allocator'), bobRoles);
  await bobRow.locator('button.edit').click();
  await page.waitForSelector('dialog[open].side .role-row');
  const rowCount = await page.locator('dialog .role-row').count();
  for (let i = 0; i < rowCount; i++) {
    const row = page.locator('dialog .role-row').nth(i);
    if ((await row.locator('select').inputValue()) === 'roles/ipam.allocator') { await row.locator('button').click(); break; }
  }
  await page.click('dialog button:has-text("Save")');
  await page.waitForSelector('dialog', { state: 'hidden' });
  check('removing a role in the panel drops it', !(await bobRow.textContent()).includes('IPAM Allocator'));
  await page.screenshot({ path: `${OUT}/03-stage-access.png` });

  // ── create a subnetwork with live validation
  await page.keyboard.press('n');
  await page.waitForSelector('dialog[open] form');
  await page.fill('dialog input[name=name]', 'cache');
  check('the subnet type is chosen, not preset', (await page.locator('dialog select[name=subnet_type]').inputValue()) === '');
  await page.selectOption('dialog select[name=subnet_type]', 'internal');
  check('a new subnetwork starts in auto mode', (await page.locator('dialog .seg-toggle button[aria-pressed=true]').textContent()) === 'auto');
  await page.click('dialog .seg-toggle button:has-text("explicit")');
  await page.fill('dialog input[name=cidr]', '10.0.0.5/24');
  await page.waitForSelector('.verdict.bad');
  const bad = await page.locator('.verdict').textContent();
  check('live validation flags non-canonical + overlap', bad.includes('host bits set') && bad.includes('overlaps'), bad);
  check('the error codes stay out of the text, in a tooltip', (await page.locator('.verdict .v-line').first().getAttribute('title')).startsWith('CIDR_'));
  check('form fields are labelled', (await page.locator('dialog label', { hasText: 'name' }).first().getAttribute('for')) === (await page.locator('dialog input[name=name]').getAttribute('id')));
  await page.locator('dialog .line input[type=number]').first().fill('24');
  await page.click('dialog button:has-text("Suggest")');
  await page.waitForSelector('.verdict.ok');
  await page.click('dialog button[type=submit]');
  await page.waitForSelector('dialog', { state: 'hidden' });
  await page.waitForTimeout(400);
  check('created subnetwork is selected', (await title(page)) === 'cache');

  // ── edit it (an update event), then history and activity
  await page.keyboard.press('e');
  await page.waitForSelector('dialog[open] form');
  await page.fill('dialog textarea[name=description]', 'redis cache');
  await page.click('dialog button[type=submit]');
  await page.waitForSelector('dialog', { state: 'hidden' });
  await page.waitForTimeout(400);

  // ── closing dialogs: backdrop, Esc and × ask before dropping changes
  const backdrop = () => page.mouse.click(40, 430); // left of the side panel
  await page.keyboard.press('e');
  await page.waitForSelector('dialog[open].side form');
  await backdrop();
  await page.waitForSelector('#modal', { state: 'hidden' });
  check('a click on the backdrop closes an unchanged form', true);
  await page.keyboard.press('e');
  await page.waitForSelector('dialog[open].side form');
  await page.fill('dialog textarea[name=description]', 'scratch');
  await backdrop();
  await page.waitForSelector('dialog.unsaved[open]');
  check('a changed form asks before closing', (await page.locator('dialog.unsaved').textContent()).includes('Save changes?'));
  await page.screenshot({ path: `${OUT}/03b-unsaved.png` });
  await page.click('dialog.unsaved button:has-text("Keep editing")');
  check('keep editing leaves the form and its changes', await page.locator('#modal').isVisible()
    && (await page.locator('#modal textarea[name=description]').inputValue()) === 'scratch');
  await page.keyboard.press('Escape');
  await page.waitForSelector('dialog.unsaved[open]');
  check('Esc asks too', true);
  await page.click('dialog.unsaved button:has-text("Discard")');
  await page.waitForSelector('#modal', { state: 'hidden' });
  await page.keyboard.press('e');
  await page.waitForSelector('dialog[open].side form');
  check('discard drops the changes', (await page.locator('#modal textarea[name=description]').inputValue()) === 'redis cache');
  await page.fill('dialog textarea[name=description]', 'redis cache');
  await page.click('#modal .m-head .x');
  await page.waitForSelector('#modal', { state: 'hidden' });
  check('a form changed back to its initial values closes without asking', !(await page.locator('dialog.unsaved').isVisible()));
  await page.keyboard.press('e');
  await page.waitForSelector('dialog[open].side form');
  await page.fill('dialog textarea[name=description]', 'redis cache (lru)');
  await page.click('#modal .m-head .x');
  await page.waitForSelector('dialog.unsaved[open]');
  await page.click('dialog.unsaved button:has-text("Save")');
  await page.waitForSelector('#modal', { state: 'hidden' });
  await page.waitForTimeout(400);
  check('save in the prompt submits the form', (await page.locator('#detail').textContent()).includes('redis cache (lru)'));
  await page.keyboard.press('/');
  await page.waitForSelector('dialog[open] .pal input');
  await page.fill('dialog .pal input', 'cache');
  await page.mouse.click(10, 10);
  await page.waitForSelector('#modal', { state: 'hidden' });
  check('search closes on a backdrop click without asking', !(await page.locator('dialog.unsaved').isVisible()));
  await page.locator('#tree').focus().catch(() => {});
  await page.keyboard.press('h');
  await page.waitForTimeout(500);
  await page.waitForSelector('#detail .history .event');
  const hist = await page.locator('#detail .history').textContent();
  check('stage history shows the edit, the new subnetwork and the grant',
    hist.includes('changed subnetwork cache') && hist.includes('created subnetwork cache') && hist.includes('granted IPAM Viewer to bob@acme.test'), hist.slice(0, 300));
  await page.click('#detail h2:has-text("History") button:has-text("View all")');
  await page.waitForSelector('#view-activity:not([hidden]) .event');
  check('View all opens Activity scoped to the stage', (await page.locator('.activity-filters .chip').textContent()).includes('stage prod'));
  await page.screenshot({ path: `${OUT}/04-activity.png` });
  await page.click('#view-activity .event:has-text("granted IPAM Viewer")');
  await page.waitForSelector('dialog[open] table.diff');
  check('event detail shows the recorded values', (await page.locator('dialog table.diff').textContent()).includes('roles/ipam.viewer'));
  await page.click('dialog button:has-text("Close")');
  await page.locator('#view-activity .event:has-text("changed")').first().click().catch(() => {});
  await page.waitForTimeout(300);
  if (await page.locator('dialog[open] .diff .old').count()) {
    check('update detail shows before and after', (await page.locator('dialog[open] .diff .new').count()) > 0);
    await page.click('dialog button:has-text("Other changes in this request")');
    await page.waitForSelector('.activity-filters .chip:has-text("request")');
    check('request filter applied', true);
  } else {
    await page.keyboard.press('Escape');
    check('update detail shows before and after', false, 'no update event in the stage history');
  }
  await page.click('.activity-filters .chip button');
  await page.click('#activity-nav button[data-key=kind][data-value="user"]');
  await page.click('#activity-nav button[data-key=since][data-value="all"]');
  await page.waitForFunction(() => document.querySelector('#activity-body').textContent.includes('signed in'));
  check('admin sees sign-in events', true);
  // trash: a deleted org can be restored from Activity
  await page.evaluate(async () => {
    const o = await (await fetch('/v1/orgs', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: 'trash-ui.test', hyperscaler: 'aws' }) })).json();
    await fetch(`/v1/orgs/${o.id}`, { method: 'DELETE' });
  });
  await page.route('**/v1/trash', async (route) => { await new Promise((r) => setTimeout(r, 150)); route.continue().catch(() => {}); });
  const trashPaints = await paintsOf(page, '#modal', () => page.click('#activity-filters button:has-text("Trash")'));
  await page.unroute('**/v1/trash');
  check('the trash dialog opens with its list', trashPaints === 1, `(${trashPaints} paints)`);
  await page.waitForSelector('dialog[open] tr:has-text("trash-ui.test")');
  await page.click('dialog[open] tr:has-text("trash-ui.test") button:has-text("Restore")');
  await page.waitForSelector('dialog[open] tr:has-text("trash-ui.test")', { state: 'detached' });
  check('a deleted org is restored from the trash', (await page.evaluate(async () => (await (await fetch('/v1/orgs?limit=200')).json()).items.some((o) => o.name === 'trash-ui.test'))));
  await page.keyboard.press('Escape');
  await page.screenshot({ path: `${OUT}/04b-signins.png` });
  await page.keyboard.press('Escape');
  await page.locator('#tree').focus().catch(() => {});

  // ── status view (g s), links and the activity deep link
  check('g s opens the Dashboard with rows', await openStatus(page));
  for (const width of [861, 1000, 1200]) {
    await page.setViewportSize({ width, height: 860 });
    check(`the utilization tiles keep their figure on one line at ${width}px`, await page.evaluate(() => {
      const tiles = [...document.querySelectorAll('.kpi:has(.ring)')];
      return tiles.length > 0 && tiles.every((k) => {
        const [v, sub] = ['.v', '.sub'].map((s) => k.querySelector(s).getBoundingClientRect());
        return v.height < 40 && v.bottom <= sub.top + 1;
      });
    }));
  }
  await page.setViewportSize({ width: 1440, height: 860 });
  await page.waitForSelector('#status-body:not(.grow)'); // panels rise in one by one; hover once they are in place
  const figures = () => page.locator('.kpi .v > span, .fam .fv, .alert-counts > span').allTextContents();
  const counted = await figures();
  // Reduced motion skips the count-up, so its figures are the plain rendered values.
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.reload();
  await page.waitForSelector('#view-status:not([hidden]) .kpi');
  const plain = await figures();
  await page.waitForSelector('#status-body:not(.grow)'); // motion back on only once nothing is left to animate
  await page.emulateMedia({ reducedMotion: null });
  check('headline figures end on their real values once counted up', JSON.stringify(counted) === JSON.stringify(plain)
    && plain.some((t) => /[1-9]/.test(t)), `${counted.join(' | ')} vs ${plain.join(' | ')}`);
  check('a ring at 0% draws no arc', await page.evaluate(() => [...document.querySelectorAll('.kpi:has(.ring)')]
    .filter((k) => k.querySelector('.v > span')?.textContent === '0%').every((k) => !k.querySelector('.ring .val'))));
  await page.hover('.status-panel[data-panel="Allocation map"] h2 .info');
  await page.waitForSelector('#tooltip:not([hidden])');
  check('panel info marks explain the panel', (await page.locator('#tooltip').textContent()).startsWith('Each tile is drawn at its share'));
  await page.hover('.kpi >> nth=1');
  await page.waitForFunction(() => document.querySelector('#tooltip').textContent.startsWith('Share of IPv4'));
  check('headline tiles explain their figure', true);
  await page.screenshot({ path: `${OUT}/12-tooltip.png` });
  await page.mouse.move(5, 5);
  check('freshness line names the replica in its tip', /Evaluated on replica /.test(await page.locator('.status-fresh > div').first().getAttribute('data-tip')));
  check('four headline tiles', (await page.locator('.status-grid .kpi').count()) === 4);
  check('alerts tile counts alerts', /\d+ critical\s*\d+ warning/.test(await page.locator('.kpi >> nth=3').textContent()));
  check('capacity tile shows both families', /IPv4.*IPv6/.test(await page.locator('.kpi >> nth=0').textContent()));
  check('capacity tile splits families into sub-tiles', (await page.locator('.kpi >> nth=0').locator('.fam').count()) === 2
    && /^IPv4[\d,]+\d+ blocks?/.test(await page.locator('.fam[data-family=ipv4]').textContent()));
  check('no headline tile cuts off its content', await page.evaluate(() => [...document.querySelectorAll('.status-panel:has(.kpi) .panel-body')]
    .every((b) => b.scrollHeight - b.clientHeight <= 1)));
  check('the hierarchy is not repeated in its own panel', (await page.locator('.status-panel[data-panel="Network hierarchy"]').count()) === 0);
  check('allocation map draws stage tiles', (await page.locator('.block-map .tile.stage').count()) >= 1);
  check('stage types chart has bars', (await page.locator('.vbars .vbar').count()) >= 1);
  check('recent changes list events', (await page.locator('.dash-activity .status-row').count()) >= 1);
  check('with nothing selected the map shows every block', (await page.locator('.map-multi .map-cell').count()) === 4);
  check('the map has no block dropdown', (await page.locator('.map-pick').count()) === 0);
  const blockHead = page.locator('.map-cell-head:has-text("core-eu-1")');
  await blockHead.click();
  await page.waitForFunction(() => /\/ core-eu-1 10\.0\.0\.0\/16$/.test(document.querySelector('.map-title')?.textContent));
  check('a block name zooms into its stages', (await page.locator('.map-multi').count()) === 0 && (await page.locator('.block-map .tile.stage').count()) >= 1);
  await page.click('.block-map .tile.stage:has-text("prod")');
  await page.waitForSelector('.block-map .tile.subnet');
  check('a stage tile zooms into its subnetworks', (await page.locator('.map-title').textContent()).includes('core-eu-1 / prod'));
  check('the map offers the Explorer for what it shows', (await page.locator('.map-head a:has-text("Open in Explorer")').count()) === 1);
  await page.click('.map-title .crumb:has-text("core-eu-1")');
  await page.waitForFunction(() => /\/ core-eu-1 10\.0\.0\.0\/16$/.test(document.querySelector('.map-title')?.textContent));
  await page.click('.map-title .crumb:has-text("Everything")');
  await page.waitForSelector('.map-multi');
  check('the path zooms back out to every block', (await page.locator('.map-multi .map-cell').count()) === 4);
  check('closest to full lists blocks and stages', (await page.locator('.status-panel:has(h2:text-is("Closest to full")) .status-row').count()) >= 1);
  check('super admin sees the Links panel', await page.locator('.status-panel:has(h2:text-is("Links"))').isVisible());
  await page.setViewportSize({ width: 1440, height: 1500 }); // the view scrolls inside main, so grow the window
  await page.screenshot({ path: `${OUT}/07-status.png` });
  await page.locator(".status-grid").screenshot({ path: `${OUT}/07a-kpis.png` });
  await page.setViewportSize({ width: 1440, height: 860 });
  const orgOpts = await page.locator('.org-pick option').count();
  check('org picker lists all orgs plus each org', orgOpts >= 3, `${orgOpts} options`);
  const orgName = await page.locator('.org-pick option >> nth=1').textContent();
  await page.selectOption('.org-pick select', { index: 1 });
  await page.waitForFunction(() => document.querySelectorAll('.map-multi .map-cell').length < 4);
  const closest = await page.locator('.status-panel:has(h2:text-is("Closest to full")) .status-row .name').allTextContents();
  check('picking an org narrows the dashboard to it', closest.length > 0 && closest.every((t) => t.startsWith(orgName + ' /')), closest.join(' | '));
  await page.selectOption('.org-pick select', '');
  await page.waitForFunction(() => document.querySelectorAll('.map-multi .map-cell').length === 4);
  const cell = (id) => page.locator(`.status-panel[data-panel="${id}"]`).evaluate((el) => ['x', 'y', 'w', 'h'].map((k) => +el.style.getPropertyValue(`--${k}`)));
  const panelIds = () => page.locator('#view-status .status-grid > .status-panel').evaluateAll((ps) => ps.map((p) => p.dataset.panel));
  const defaultIds = await panelIds();
  check('the default dashboard has ten panels', defaultIds.length === 10, defaultIds.join(' | '));
  check('the layout is locked until Edit is pressed', await page.locator('.status-panel[data-panel="Recent changes"] .grip').isHidden()
    && await page.locator('.dash-add').isHidden() && await page.locator('.dash-reset').isHidden());
  await page.click('.dash-edit');
  check('Edit shows the grips, the resize corners and Add panel', await page.locator('.status-panel[data-panel="Recent changes"] .grip').isVisible()
    && await page.locator('.dash-add').isVisible());
  await page.setViewportSize({ width: 1440, height: 2400 }); // the whole default dashboard in view for the drags
  // Drag Recent changes by its title bar onto Closest to full: it takes its place, Closest to full moves down.
  const drag = async (from, to) => {
    const a = await page.locator(from).boundingBox(), b = await page.locator(to).boundingBox();
    await page.mouse.move(a.x + 20, a.y + a.height / 2);
    await page.mouse.down();
    await page.mouse.move(b.x + 20, b.y + b.height / 2, { steps: 12 });
    check('a dragged panel shows where it will land', await page.locator('.dash-ghost').isVisible());
    await page.mouse.up();
  };
  await drag('.status-panel[data-panel="Recent changes"] h2', '.status-panel[data-panel="Closest to full"] h2');
  const [x, y] = await cell('Recent changes');
  check('dragging a panel by its title moves it', x === 0 && y === 3, `${x},${y}`);
  check('the panel it lands on moves down', (await cell('Closest to full'))[1] >= 3 + (await cell('Recent changes'))[3]);
  // Drag the corner of Stage utilization by type to the left: it gets narrower.
  const sizeBefore = await cell('Stage utilization by type');
  const corner = await page.locator('.status-panel[data-panel="Stage utilization by type"] .resize').boundingBox();
  await page.mouse.move(corner.x + 7, corner.y + 7);
  await page.mouse.down();
  await page.mouse.move(corner.x - 200, corner.y + 120, { steps: 10 });
  await page.mouse.up();
  const sizeAfter = await cell('Stage utilization by type');
  check('dragging the corner resizes a panel', sizeAfter[2] < sizeBefore[2] && sizeAfter[3] > sizeBefore[3], `${sizeBefore} -> ${sizeAfter}`);
  await page.focus('.status-panel[data-panel="Recent changes"] .grip');
  await page.keyboard.press('Shift+ArrowDown');
  check('Shift+arrow keys resize a panel', (await cell('Recent changes'))[3] === 8);
  await page.keyboard.press('ArrowRight');
  check('the arrow keys move a panel', (await cell('Recent changes'))[0] === 1);
  await page.reload();
  await page.waitForSelector('#view-status:not([hidden]) .status-panel');
  check('the layout survives a reload', (await cell('Recent changes')).join() === '1,3,8,8');
  check('the dashboard is locked again after a reload', await page.locator('.status-panel[data-panel="Recent changes"] .grip').isHidden());
  const other = await browser.newContext();
  const otherPage = await other.newPage();
  await otherPage.goto(BASE);
  await signIn(otherPage, ADMIN_EMAIL, ADMIN_PASSWORD);
  await otherPage.click('.views [data-view=status]');
  await otherPage.waitForSelector('#view-status:not([hidden]) .status-panel');
  check('the layout follows the user to another browser', (await otherPage.locator('.status-panel[data-panel="Recent changes"]')
    .evaluate((el) => ['x', 'y', 'w', 'h'].map((k) => el.style.getPropertyValue(`--${k}`)).join())) === '1,3,8,8');
  await other.close();
  await page.setViewportSize({ width: 1440, height: 860 });
  await page.click('.dash-edit');
  await page.click('.status-panel[data-panel="Alerts"] .remove', { force: true });
  await page.waitForFunction(() => !document.querySelector('.status-panel[data-panel="Alerts"]'));
  await page.click('.dash-tools .dash-add');
  await page.waitForSelector('.dash-drawer .dash-add-item', { timeout: 5000 }).catch(() => {});
  await page.waitForFunction(() => Math.round(document.querySelector('.dash-drawer').getBoundingClientRect().right) === innerWidth); // the drawer slides in
  const drawerBox = await page.locator('.dash-drawer').boundingBox(), gridBox = await page.locator('.status-grid').boundingBox();
  check('Add panel opens a drawer on the right beside the grid', drawerBox && Math.round(drawerBox.x + drawerBox.width) === 1440 && gridBox.x + gridBox.width <= drawerBox.x, JSON.stringify([drawerBox, gridBox]));
  check('a removed panel can be added back', await page.locator('.dash-add-item:has(b:text-is("Alerts"))').isVisible());
  check('Add panel offers panels not on the default dashboard', (await page.locator('.dash-add-item').count()) === 10);
  check('Add panel shows each panel rendered', (await page.locator('.dash-add-item .dash-add-preview > .status-panel .panel-body > *').count()) >= 9);
  await page.screenshot({ path: `${OUT}/07d-add-panel.png` });
  // Drag a card onto the top left of the grid: it lands there and the others move down.
  await page.locator('.dash-add-item:has(b:text-is("Busiest stages")) b').scrollIntoViewIfNeeded();
  const card = await page.locator('.dash-add-item:has(b:text-is("Busiest stages")) b').boundingBox();
  const step = (gridBox.width + 16) / 12;
  await page.mouse.move(card.x + 10, card.y + card.height / 2);
  await page.mouse.down();
  await page.mouse.move(gridBox.x + 3 * step, gridBox.y + 20, { steps: 15 });
  check('a card dragged over the grid shows where it will land', await page.locator('.status-grid .dash-ghost').isVisible());
  await page.mouse.up();
  await page.waitForSelector('.status-panel[data-panel="Busiest stages"] .status-row');
  check('a dragged card lands where it was dropped', (await cell('Busiest stages')).slice(0, 2).join() === '0,0', (await cell('Busiest stages')).join());
  check('the dropped card leaves the drawer', (await page.locator('.dash-add-item').count()) === 9);
  await page.click('.dash-add-item:has(b:text-is("Most free space"))');
  await page.waitForSelector('.status-panel[data-panel="Most free space"] .status-row');
  check('the drawer stays open to add more', await page.locator('.dash-drawer').isVisible());
  check('an added panel lands at the bottom', (await cell('Most free space'))[1] === Math.max(...await page.locator('#view-status .status-grid > .status-panel')
    .evaluateAll((ps) => ps.map((p) => +p.style.getPropertyValue('--y')))));
  for (const id of ['Utilization by org', 'Utilization by hyperscaler', 'Stages without subnetworks',
    'Blocks without stages', 'Most active people', 'Sign-ins and tokens']) {
    await page.click(`.dash-add-item:has(b:text-is("${id}"))`);
    await page.waitForSelector(`.status-panel[data-panel="${id}"] .panel-body > *`);
  }
  check('utilization by org lists orgs', (await page.locator('.status-panel[data-panel="Utilization by org"] .status-row').count()) >= 1);
  check('utilization by hyperscaler lists hyperscalers', (await page.locator('.status-panel[data-panel="Utilization by hyperscaler"] .status-row').count()) >= 1);
  check('busiest stages lists stages with subnetworks', (await page.locator('.status-panel[data-panel="Busiest stages"] .status-row').count()) >= 1);
  check('most active people lists the admin', await page.locator('.status-panel[data-panel="Most active people"] .status-row:has-text("admin@cloudipam.local")').isVisible());
  await page.setViewportSize({ width: 1440, height: 3000 });
  await page.screenshot({ path: `${OUT}/07c-status-custom.png` });
  await page.setViewportSize({ width: 1440, height: 860 });
  await page.click('.dash-drawer .x');
  await page.locator('.dash-drawer').waitFor({ state: 'hidden' }); // it slides out
  check('× closes the drawer', await page.locator('.dash-drawer').isHidden());
  await page.click('.dash-reset');
  await page.click('#modal .m-foot .btn:has-text("Cancel")');
  await page.waitForFunction(() => !document.querySelector('#modal').open); // the dialog fades out
  check('cancelling the reset keeps the layout', !(await page.locator('#modal').evaluate((d) => d.open)) && await page.locator('.dash-reset').isVisible());
  await page.click('.dash-reset');
  await page.click('#modal .m-foot .btn.danger');
  await page.waitForFunction((b) => [...document.querySelectorAll('#view-status .status-grid > .status-panel')].map((p) => p.dataset.panel).join() === b, defaultIds.join());
  check('reset layout restores the default dashboard', await page.locator('.dash-reset').isHidden() && (await cell('Recent changes')).join() === '0,20,8,7');
  await page.click('.dash-edit');
  check('Done locks the layout again', await page.locator('.status-panel[data-panel="Recent changes"] .grip').isHidden());
  await page.click('.status-panel a:has-text("Failed sign-ins")');
  await page.waitForSelector('#view-activity:not([hidden])');
  await page.waitForTimeout(400);
  check('failed sign-ins link opens filtered Activity',
    (await page.locator('#activity-nav button.active[data-key=action]').getAttribute('data-value')) === 'sign_in_failed'
    && (await page.locator('#activity-nav button.active[data-key=since]').getAttribute('data-value')) === '24h');
  check('the activity filters are in the address', (await page.evaluate(() => location.pathname + location.search)) === '/activity?action=sign_in_failed&since=24h');
  await page.goBack();
  await page.waitForSelector('#view-status:not([hidden]) .kpi');
  check('back returns to the dashboard', (await page.evaluate(() => location.pathname)) === '/dashboard');
  await page.goForward();
  await page.waitForSelector('#view-activity:not([hidden])');
  check('forward returns to the filtered activity', (await page.locator('#activity-nav button.active[data-key=action]').getAttribute('data-value')) === 'sign_in_failed');
  await page.click('#activity-nav button[data-key=since][data-value="30d"]');
  await page.waitForTimeout(200);
  check('changing a filter updates the address', (await page.evaluate(() => location.search)).includes('since=30d'));
  await page.locator('#activity-search').pressSequentially('zz', { delay: 30 });
  await page.waitForTimeout(500);
  check('typing in the activity search keeps focus', await page.evaluate(() => document.activeElement.id === 'activity-search' && location.search.includes('q=zz')));
  await page.fill('#activity-search', '');
  await page.goto(BASE + '/#activity?action=sign_in_failed&since=24h');
  await page.waitForSelector('#view-activity:not([hidden])');
  check('old #activity links still work', (await page.evaluate(() => location.pathname + location.hash)) === '/activity'
    && (await page.locator('#activity-nav button.active[data-key=action]').getAttribute('data-value')) === 'sign_in_failed');
  await page.locator('#tree').focus().catch(() => {});

  // ── API reference
  await page.click('.views [data-view=api]');
  await page.waitForSelector('#view-api:not([hidden]) .api-item.active');
  check('API view opens on the overview with downloads', (await page.locator('#api-body a[href="/openapi.yaml"]').count()) === 1
    && (await page.locator('#api-body a[href="/openapi.json"]').count()) === 1);
  check('API nav lists endpoints and schemas', (await page.locator('#api-nav .method').count()) >= 40
    && (await page.locator('#api-nav .api-group', { hasText: 'Schemas' }).count()) === 1);
  await page.click('#api-nav .api-item:has(.m-post):has-text("/v1/orgs")');
  await page.waitForSelector('#api-body .api-path');
  check('operation shows its request schema, responses and curl',
    (await page.locator('#api-body .api-path').textContent()) === '/v1/orgs'
    && (await page.locator('#api-body .prop-name', { hasText: 'hyperscaler' }).count()) >= 1
    && (await page.locator('#api-body details.response').count()) >= 2
    && (await page.locator('#api-body pre.code', { hasText: 'curl -s -X POST' }).count()) === 1);
  check('the selection is in the path', (await page.evaluate(() => location.pathname)) === '/api/op/createOrg');
  await page.screenshot({ path: `${OUT}/09-api-op.png` });
  await page.locator('#api-body .schema-link', { hasText: 'OrgCreate' }).first().click();
  await page.waitForSelector('#api-body .badge:text-is("Schema")');
  check('schema links open the schema with its fields and users',
    (await page.locator('#api-body h1').textContent()) === 'OrgCreate'
    && (await page.locator('#api-body .prop').count()) >= 3
    && (await page.locator('#api-body .used-by .api-item').count()) >= 1);
  await page.fill('#api-filter', 'subnetwork');
  await page.waitForTimeout(200);
  check('the API filter narrows the list', (await page.locator('#api-nav .api-item').count()) < 40);
  await page.fill('#api-filter', '');
  await page.reload();
  await page.waitForSelector('#view-api:not([hidden]) #api-body h1');
  check('a reload reopens the same entry', (await page.locator('#api-body h1').textContent()) === 'OrgCreate'
    && (await page.evaluate(() => location.pathname)) === '/api/schema/OrgCreate');
  await page.screenshot({ path: `${OUT}/09b-api-schema.png` });
  await page.goBack();
  await page.waitForSelector('#api-body .api-path');
  check('back returns to the previous API entry', (await page.locator('#api-body .api-path').textContent()) === '/v1/orgs');

  // ── direct paths and the resizable explorer
  await page.goto(BASE + '/dashboard');
  await page.waitForSelector('#view-status:not([hidden]) .kpi');
  check('/dashboard opens the dashboard directly', true);
  await page.goto(BASE + '/admin/users');
  await page.waitForFunction(() => document.querySelector('#admin-body').textContent.includes('alice@acme.test'));
  check('/admin/users opens that admin tab', (await page.locator('#admin-nav button.active').textContent()) === 'Users');
  const vpcId = await page.evaluate(() => [...document.querySelectorAll('#tree .row')].find((r) => r.textContent.includes('vpc-main'))?.dataset.id);
  await page.goto(`${BASE}/explorer/block/${vpcId}`);
  await page.waitForSelector('#view-tree:not([hidden]) #detail h1');
  check('an explorer path selects that node', (await title(page)) === 'vpc-main' && (await page.locator('#tree .row.selected').textContent()).includes('vpc-main'));
  await page.click('.views [data-view=status]');
  await page.waitForSelector('#view-status:not([hidden])');
  await page.goBack();
  await page.waitForSelector('#view-tree:not([hidden])');
  check('back from the dashboard returns to the same node', (await title(page)) === 'vpc-main');
  await page.click('.brand.home');
  await page.waitForSelector('#view-status:not([hidden])');
  check('the logo goes home to the dashboard', (await page.evaluate(() => location.pathname)) === '/dashboard');
  await page.goBack();
  await page.waitForSelector('#view-tree:not([hidden]) #detail h1');
  const paneWidth = () => page.locator('.tree-pane').evaluate((el) => el.getBoundingClientRect().width);
  const before = await paneWidth();
  const box = await page.locator('#view-tree .splitter').boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + 200);
  await page.mouse.down();
  await page.mouse.move(box.x + 300, box.y + 200, { steps: 5 });
  await page.mouse.up();
  const after = await paneWidth();
  check('dragging the splitter widens the tree', after > before + 200, `${before} → ${after}`);
  await page.screenshot({ path: `${OUT}/10-resized.png` });
  await page.reload();
  await page.waitForSelector('#view-tree:not([hidden]) #detail h1');
  check('the tree width survives a reload', Math.abs((await paneWidth()) - after) < 4);
  await page.locator('#view-tree .splitter').focus();
  await page.keyboard.press('ArrowLeft');
  check('arrow keys on the splitter resize instead of moving the selection', (await paneWidth()) < after - 10 && (await title(page)) === 'vpc-main');
  await page.locator('#view-tree .splitter').dblclick();
  check('double-click resets the width', Math.abs((await paneWidth()) - before) < 4);

  // ── import from a file, export a subtree
  const fs = require('fs');
  await page.locator('#tree').focus();
  await page.keyboard.press('I');
  await page.waitForSelector('dialog[open].side .drop');
  check('I opens the import side panel', (await page.locator('dialog .m-head').textContent()).includes('Import'));
  const [tpl] = await Promise.all([page.waitForEvent('download'), page.click('dialog .tpl a:has-text("CSV")')]);
  const tplText = fs.readFileSync(await tpl.path(), 'utf8');
  check('the CSV template starts at the selected block', tplText.startsWith('kind,parent,name,') && tplText.includes('stage,corp.internal/vpc-main,'), tplText);
  await page.setInputFiles('dialog input[type=file]', { name: 'bad.csv', mimeType: 'text/csv',
    buffer: Buffer.from('kind,parent,name,cidr\nstage,corp.internal/vpc-main,dev,192.168.0.0/24\n') });
  await page.waitForSelector('dialog .imp-table tr.imp-error');
  check('a failing row is shown with its error and blocks the import',
    (await page.locator('dialog .imp-table tr.imp-error').textContent()).includes('CIDR_NOT_CONTAINED')
    && await page.locator('dialog .m-foot .btn.primary').isDisabled());
  await page.click('dialog button:has-text("Choose another")');
  await page.setInputFiles('dialog input[type=file]', { name: 'big.csv', mimeType: 'text/csv', buffer: Buffer.from(
    'kind,parent,name,cidr\n' + Array.from({ length: 1100 }, (_, i) => `block,corp.internal,big${i},172.${i >> 8}.${i & 255}.0/24\n`).join('')) });
  await page.waitForSelector('dialog .imp-job progress');
  check('a big file shows its progress', (await page.locator('dialog .imp-job').textContent()).includes('of 1,100 resources'));
  await page.waitForSelector('dialog .imp-table tr.imp-create');
  check('and then the usual preview', (await page.locator('dialog .m-foot .btn.primary').textContent()) === 'Import 1100 changes');
  await page.click('dialog button:has-text("Choose another")');
  await page.setInputFiles('dialog input[type=file]', { name: 'lab.yaml', mimeType: 'application/yaml', buffer: Buffer.from(
    'version: 1\norgs:\n  - name: corp.internal\n    display_name: Corporate IT (renamed)\n'
    + '  - name: import.lab.test\n    hyperscaler: aws\n    blocks:\n      - name: lab-net\n        cidr: 10.200.0.0/16\n'
    + '        stages:\n          - stage_type: dev\n            prefix_length: 20\n            subnetworks:\n'
    + '              - {name: app, subnet_type: internal, prefix_length: 24}\n') });
  await page.waitForSelector('dialog .imp-table tr.imp-create');
  const preview = await page.locator('dialog .imp-preview').textContent();
  check('the dry run lists new and skipped resources', (await page.locator('dialog .imp-table tr.imp-create').count()) === 4
    && preview.includes('differs in display_name') && preview.includes('10.200.0.0/24'), preview);
  check('the import button counts the changes', (await page.locator('dialog .m-foot .btn.primary').textContent()) === 'Import 4 changes');
  await page.screenshot({ path: `${OUT}/10-import-preview.png` });
  await page.click('dialog .m-foot .btn.primary');
  await page.waitForSelector('dialog .imp-done');
  check('the panel confirms the import', (await page.locator('dialog .imp-done h3').textContent()) === 'Imported 4 changes');
  await page.click('dialog .m-foot button:has-text("Close")');
  await page.waitForSelector('dialog', { state: 'hidden' });
  check('the tree selects the first imported resource', (await title(page)) === 'import.lab.test');
  check('the existing org was skipped', (await page.locator('#tree .row:has-text("corp.internal")').count()) === 1);
  await page.click('#detail .d-actions button:has-text("Export")');
  await page.waitForSelector('dialog[open].side .seg-toggle');
  await page.click('dialog .seg-toggle button:has-text("CSV")');
  await page.screenshot({ path: `${OUT}/11-export.png` });
  const [exp] = await Promise.all([page.waitForEvent('download'), page.click('dialog button:has-text("Download")')]);
  const expText = fs.readFileSync(await exp.path(), 'utf8');
  check('export downloads the org as CSV', /^cloudipam-org-\d{8}\.csv$/.test(exp.suggestedFilename())
    && expText.includes('org,,import.lab.test') && expText.includes('subnetwork,import.lab.test/lab-net/dev,app,10.200.0.0/24'), expText);

  // ── explorer filter
  await page.waitForSelector('dialog[open]', { state: 'detached' }); // the export dialog fades out
  await page.click('#tree-filter-toggle');
  await page.fill('#tf-label', 'nonexistent=label');
  await page.waitForSelector('#tree-filters .chip');
  check('a filter that matches nothing empties the tree', (await page.locator('#tree .row').count()) === 0
    && (await page.evaluate(() => location.search)).includes('label=nonexistent'));
  await page.click('#tree-filters .chip button');
  await page.waitForSelector('#tree .row');
  check('clearing the filter brings the tree back', (await page.locator('#tree-filters .chip').count()) === 0 && (await page.evaluate(() => location.search)) === ''
    && (await page.inputValue('#tf-label')) === '');
  await page.click('#tree-filter-nav button[data-key=family][data-value=ipv6]');
  await page.waitForSelector('#tree-filters .chip');
  check('a family button filters the tree', (await page.evaluate(() => location.search)).includes('family=ipv6'));
  await page.click('#tree-filters .chip button');
  await page.waitForSelector('#tree .row');
  await page.fill('#filter', 'nonexistent-name');
  await page.waitForSelector('#tree .empty');
  check('the search box still searches names, in the browser', (await page.evaluate(() => location.search)) === '');
  await page.fill('#filter', '');
  await page.waitForSelector('#tree .row');
  await page.click('#tree-filter-toggle'); // fold the panel again

  // ── lazy explorer: a big estate loads orgs and blocks, then one level per open node
  await page.evaluate(() => localStorage.setItem('ipam.lazyBlocks', '0'));
  const treeCalls = [];
  const onReq = (r) => { if (r.url().includes('/v1/tree')) treeCalls.push(new URL(r.url()).search); };
  page.on('request', onReq);
  await page.goto(BASE + '/explorer');
  await page.waitForSelector('#tree .row');
  check('a big estate loads two levels first', treeCalls.includes('?depth=2') && !treeCalls.some((c) => c === ''), treeCalls.join(' '));
  await page.click('#collapse-all');
  await page.locator('#tree .row:has(.k-org) .caret.shut').first().click();
  await page.waitForSelector('#tree .row:has(.k-block)');
  const lazyRows = await page.locator('#tree .row').count();
  await page.locator('#tree .row:has(.k-block) .caret.shut').first().click();
  await page.waitForFunction((n) => document.querySelectorAll('#tree .row').length > n, lazyRows);
  check('opening a block loads its stages', treeCalls.some((c) => c.startsWith('?parent=block:')), treeCalls.join(' '));
  check('unfolding slides in only the new rows', await page.evaluate((n) => document.querySelectorAll('#tree .row.enter').length
    === document.querySelectorAll('#tree .row').length - n, lazyRows));
  await page.locator('#tree .row:has(.k-block) .caret.open').first().click();
  check('folding turns only that caret', (await page.locator('#tree .caret.turn').count()) === 1
    && (await page.locator('#tree .caret.turn.shut').count()) === 1);
  await page.click('#collapse-all');
  await page.keyboard.press('/');
  await page.fill('dialog .pal input', 'k8s-nodes-a');
  await page.waitForSelector('.pal-item');
  check('the search finds a subnetwork that is not loaded', (await page.locator('.pal-item').first().textContent()).includes('k8s-nodes-a')
    && !(await page.locator('#tree').textContent()).includes('k8s-nodes-a'));
  await page.keyboard.press('Enter');
  await page.waitForSelector('#modal', { state: 'hidden' });
  await page.waitForFunction(() => document.querySelector('#detail h1')?.textContent === 'k8s-nodes-a');
  check('opening it loads only the way there', (await page.locator('#tree .row:has-text("k8s-nodes-a")').count()) === 1 && !treeCalls.includes(''), treeCalls.join(' '));
  await page.fill('#filter', 'prod');
  await page.waitForFunction(() => document.querySelector('#sb-left').textContent.indexOf('loaded so far') < 0);
  check('searching loads the whole tree', treeCalls.includes(''), treeCalls.join(' '));
  await page.fill('#filter', '');
  page.off('request', onReq);
  await page.evaluate(() => localStorage.removeItem('ipam.lazyBlocks'));
  await page.goto(BASE + '/explorer');
  await page.waitForSelector('#tree .row');

  // ── two-factor: enroll in Security, then sign in with a code
  await page.evaluate(async () => {
    await fetch('/v1/iam/users', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email: 'mfa-ui@acme.test', password: 'mfa-ui-password-1' }) });
  });
  const b32 = (s) => { let bits = ''; for (const c of s.toUpperCase()) bits += 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0'); return Buffer.from(bits.match(/.{8}/g).map((x) => parseInt(x, 2))); };
  const totp = (secret, offset = 0) => {
    const ctr = Buffer.alloc(8);
    ctr.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000) + offset));
    const mac = require('crypto').createHmac('sha1', b32(secret)).update(ctr).digest();
    const o = mac[mac.length - 1] & 15;
    return String((mac.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, '0');
  };
  const mfaCtx = await browser.newContext();
  const mp = await mfaCtx.newPage();
  await mp.goto(BASE + '/');
  await mp.fill('#login-form input[name=email]', 'mfa-ui@acme.test');
  await mp.fill('#login-form input[name=password]', 'mfa-ui-password-1');
  await mp.click('#login-form button[type=submit]');
  await mp.waitForSelector('#user-btn');
  await mp.click('#user-btn');
  await mp.click('#user-menu button:text-is("Settings")');
  await mp.click('dialog [role=tab]:text-is("Security")');
  await mp.click('dialog button:has-text("Set up authenticator")');
  await mp.waitForSelector('dialog .secret');
  const mfaSecret = (await mp.locator('dialog .secret').textContent()).trim();
  await mp.fill('dialog input[name=code]', totp(mfaSecret));
  await mp.click('dialog button:has-text("Turn on")');
  await mp.waitForSelector('dialog pre.secret');
  check('turning on shows ten recovery codes', (await mp.locator('dialog pre.secret').textContent()).trim().split('\n').length === 10);
  await mfaCtx.close();
  const mfaCtx2 = await browser.newContext();
  const mp2 = await mfaCtx2.newPage();
  await mp2.goto(BASE + '/');
  await mp2.fill('#login-form input[name=email]', 'mfa-ui@acme.test');
  await mp2.fill('#login-form input[name=password]', 'mfa-ui-password-1');
  await mp2.click('#login-form button[type=submit]');
  await mp2.waitForSelector('#mfa-form:not([hidden])');
  check('the code field asks for a one-time code', (await mp2.locator('#mfa-form input[name=code]').getAttribute('autocomplete')) === 'one-time-code');
  await mp2.fill('#mfa-form input[name=code]', totp(mfaSecret, 1));
  await mp2.click('#mfa-form button[type=submit]');
  await mp2.waitForSelector('#user-btn');
  check('a code completes the sign-in', await mp2.locator('#login-screen').isHidden());
  await mfaCtx2.close();

  // ── forgot password: ask, follow the mailed link, sign in with the new password
  await page.evaluate(async () => {
    await fetch('/v1/iam/users', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email: 'reset-ui@acme.test', password: 'reset-ui-password-1' }) });
  });
  const inbox = mailbox(process.env.E2E_SMTP_PORT || 18025);
  const resetCtx = await browser.newContext();
  const rp = await resetCtx.newPage();
  watch(rp, 'reset');
  await rp.goto(BASE + '/');
  await rp.fill('#login-form input[name=email]', 'reset-ui@acme.test');
  await rp.click('#forgot');
  check('Forgot password keeps the typed email', (await rp.locator('#forgot-form input[name=email]').inputValue()) === 'reset-ui@acme.test');
  check('  and hides the other ways to sign in', await rp.locator('#login-form').isHidden() && await rp.locator('#login-federated').isHidden());
  await rp.screenshot({ path: `${OUT}/16-forgot-password.png` });
  await rp.click('#forgot-form .login-back');
  check('Back returns to the sign-in form', await rp.locator('#login-form').isVisible() && await rp.locator('#login-federated').isVisible());
  await rp.click('#forgot');
  await rp.click('#forgot-form button[type=submit]');
  await rp.waitForSelector('#login-note:not([hidden])');
  check('asking says to check the inbox, not whether the account exists', /If a local account exists/.test(await rp.locator('#login-note').textContent()));
  const link = /http\S+#reset=\S+/.exec(await inbox.next())?.[0] || BASE;
  await rp.goto('about:blank');
  await rp.goto(link);
  await rp.waitForSelector('#reset-form:not([hidden])');
  check('the token leaves the address bar', !rp.url().includes('ipam_r_'));
  await rp.screenshot({ path: `${OUT}/17-reset-password.png` });
  await rp.fill('#reset-form input[name=new_password]', 'reset-ui-password-2');
  await rp.click('#reset-form button[type=submit]');
  await rp.waitForSelector('#login-form:not([hidden])');
  check('the password is changed', /password is changed/.test(await rp.locator('#login-note').textContent()));
  await rp.fill('#login-form input[name=email]', 'reset-ui@acme.test');
  await rp.fill('#login-form input[name=password]', 'reset-ui-password-2');
  await rp.click('#login-form button[type=submit]');
  await rp.waitForSelector('#user-btn');
  await rp.waitForSelector('#login-screen', { state: 'hidden' });
  check('the new password signs in', true);
  await rp.goto('about:blank');
  await rp.goto(link);
  await rp.fill('#reset-form input[name=new_password]', 'reset-ui-password-3');
  await rp.click('#reset-form button[type=submit]');
  await rp.waitForSelector('#login-error:not([hidden])');
  check('a used link says so', /invalid, expired or used/.test(await rp.locator('#login-error').textContent()));
  await resetCtx.close();

  // ── invite a user: the admin enters no password, the user sets it with the mailed link
  await page.waitForSelector('dialog[open]', { state: 'detached' });
  await page.goto(BASE + '/admin/users');
  await page.click('#admin-body button:has-text("New user")');
  const pwRow = page.locator('#modal .field:has([name=password])');
  check('inviting is the default and hides the password', (await page.locator('#modal select[name=first]').inputValue()) === 'invite' && await pwRow.isHidden());
  check('  and says how long the link works', /valid for 24 hours/.test(await page.locator('#modal .field:has([name=first]) .help').textContent()));
  await page.selectOption('#modal select[name=first]', 'password');
  check('  setting a password shows it', await pwRow.isVisible());
  await page.selectOption('#modal select[name=first]', 'invite');
  await page.screenshot({ path: `${OUT}/18-invite-user.png` });
  await page.fill('#modal input[name=email]', 'refused-ui@acme.test>');
  await page.click('#modal button[type=submit]');
  await page.waitForSelector('#modal .err:not(:empty)');
  check('  an address that cannot get mail is refused next to the field', /can receive mail/.test(await page.locator('#modal .field:has([name=email]) .err').textContent()));
  problems.splice(problems.findIndex((x) => /status of 422/.test(x)), 1); // the refusal just asked for
  await page.fill('#modal input[name=email]', 'invited-ui@acme.test');
  await page.click('#modal button[type=submit]');
  const invitedRow = page.locator('#admin-body tr:has-text("invited-ui@acme.test")');
  await invitedRow.locator('.badge:text-is("Invited")').waitFor();
  await page.waitForSelector('dialog[open]', { state: 'detached' });
  await page.screenshot({ path: `${OUT}/19-invited.png` });
  await inbox.next();
  await invitedRow.locator('button:has-text("Invite again")').click();
  const invitation = await inbox.next();
  check('the mail names who invites', /admin@cloudipam\.local invited you/.test(invitation), invitation);
  const inviteLink = /http\S+#invite=\S+/.exec(invitation)?.[0] || BASE;
  const inviteCtx = await browser.newContext();
  const ip = await inviteCtx.newPage();
  watch(ip, 'invite');
  await ip.goto(inviteLink);
  await ip.waitForSelector('#reset-form:not([hidden])');
  check('the link welcomes the user', (await ip.locator('.login-card h1').textContent()) === 'Welcome to cloudipam' && !ip.url().includes('ipam_r_'));
  await ip.screenshot({ path: `${OUT}/20-welcome.png` });
  check('  and names the password rule', /At least 12 characters, with three of these/.test(await ip.locator('#reset-help').textContent()));
  await ip.fill('#reset-form input[name=new_password]', 'invited-ui-password-1');
  await ip.click('#reset-form button[type=submit]');
  await ip.waitForSelector('#login-note:not([hidden])');
  await ip.fill('#login-form input[name=email]', 'invited-ui@acme.test');
  await ip.fill('#login-form input[name=password]', 'invited-ui-password-1');
  await ip.click('#login-form button[type=submit]');
  await ip.waitForSelector('#user-btn');
  await ip.waitForSelector('#login-screen', { state: 'hidden' });
  check('the invited user signs in', true);
  await inviteCtx.close();
  await page.goto(BASE + '/admin/users');
  await invitedRow.waitFor();
  check('the invitation is closed', (await invitedRow.locator('.badge:text-is("Invited")').count()) === 0 && (await invitedRow.locator('button:has-text("Invite again")').count()) === 0);
  await page.goto(BASE + '/');
  await page.waitForSelector('#view-status:not([hidden])');
  await page.click('.views [data-view=tree]');
  await page.waitForSelector('#tree .row');

  // ── admin IAM tabs
  await page.waitForSelector('dialog[open]', { state: 'detached' }); // the export dialog fades out
  await page.locator('#tree').focus();
  await page.keyboard.press('g');
  await page.keyboard.press('a');
  await page.waitForSelector('#view-admin:not([hidden]) table');
  for (const [tab, text] of [['users', 'alice@acme.test'], ['groups', 'netops'], ['providers', 'Local accounts'], ['access', 'Global access']]) {
    await page.click(`#admin-nav button[data-tab=${tab}]`);
    await page.waitForFunction((t) => document.querySelector('#admin-body').textContent.includes(t), text);
    check(`admin ${tab} tab renders`, true);
    if (tab === 'users') await page.screenshot({ path: `${OUT}/04-users.png` });
  }
  // Identity providers: the add dialog adapts its fields to the kind and offers each kind once.
  await page.click('#admin-nav button[data-tab=providers]');
  await page.click('#admin-body button:has-text("Add provider")');
  await page.waitForSelector('#modal select[name=kind]');
  const idpFields = () => page.evaluate(() => [...document.querySelectorAll('#modal form [name]')].map((e) => e.name).join(','));
  check('google form has no issuer or tenant', !/issuer|tenant_id/.test(await idpFields()));
  await page.selectOption('#modal select[name=kind]', 'entra');
  check('entra form asks for the tenant id', (await idpFields()).includes('tenant_id'));
  await page.selectOption('#modal select[name=kind]', 'gitlab');
  check('gitlab form defaults to the groups_direct claim', (await page.inputValue('#modal input[name=groups_claim]')) === 'groups_direct');
  await page.selectOption('#modal select[name=kind]', 'keycloak');
  check('keycloak form asks for the issuer, not the tenant', /issuer/.test(await idpFields()) && !/tenant_id/.test(await idpFields()));
  check('kind switch fills kind defaults', (await page.inputValue('#modal input[name=id]')) === 'keycloak'
    && (await page.inputValue('#modal input[name=client_secret_env]')) === 'IPAM_OIDC_KEYCLOAK_SECRET');
  await page.fill('#modal input[name=issuer]', 'https://sso.acme.test/realms/acme');
  await page.fill('#modal input[name=client_id]', 'ipam');
  await page.click('#modal button[type=submit]');
  await page.waitForFunction(() => document.querySelector('#admin-body').textContent.includes('Keycloak'));
  await page.click('#admin-body tr:has-text("Keycloak") button:has-text("Test")');
  await page.waitForFunction(() => /Test (passed|failed)/.test(document.querySelector('#admin-body [role=status]').textContent));
  check('Test on a provider row reports the discovery result', true);
  await page.click('#admin-body button:has-text("Add provider")');
  await page.waitForSelector('#modal select[name=kind]');
  check('a configured kind is not offered again', !(await page.evaluate(() => [...document.querySelectorAll('#modal select[name=kind] option')].some((o) => o.value === 'keycloak'))));
  await page.keyboard.press('Escape');
  await page.waitForSelector('dialog[open]', { state: 'detached' });
  // A provider the deployment manages (IPAM_MANAGED_IAM, faked here) is read-only.
  await page.route(/\/v1\/iam\/identity-providers$/, async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    for (const x of body.items) if (x.id === 'keycloak') x.managed = true;
    route.fulfill({ response: res, json: body });
  });
  await page.click('#admin-nav button[data-tab=users]');
  await page.click('#admin-nav button[data-tab=providers]');
  const kc = '#admin-body tr:has-text("Keycloak")';
  await page.waitForSelector(`${kc} .tag`);
  check('a managed provider is marked and offers no Edit or Delete', (await page.locator(`${kc} .tag`).innerText()).includes('managed by the deployment')
    && (await page.locator(`${kc} button:has-text("Edit"), ${kc} button:has-text("Delete")`).count()) === 0
    && (await page.locator(`${kc} button:has-text("Test")`).count()) === 1);
  await page.unroute(/\/v1\/iam\/identity-providers$/);
  check('keycloak provider deleted', await page.evaluate(async () => (await fetch('/v1/iam/identity-providers/keycloak', { method: 'DELETE' })).status === 204));
  // A section that needs data paints once, when the data is in, not a "Loading…" first (slow network: 150 ms per call).
  await page.route(/\/v1\/(iam|settings|audit|auth)\//, async (route) => { await new Promise((r) => setTimeout(r, 150)); route.continue().catch(() => {}); });
  for (const tab of ['users', 'groups', 'service-accounts', 'roles', 'providers', 'access', 'integrations']) {
    await page.evaluate(() => {
      window.__paints = 0; window.__obs?.disconnect();
      window.__obs = new MutationObserver((m) => { if (m.some((x) => x.addedNodes.length)) window.__paints++; });
      window.__obs.observe(document.querySelector('#admin-body'), { childList: true, subtree: true });
    });
    await page.click(`#admin-nav button[data-tab=${tab}]`);
    await page.waitForTimeout(700);
    const paints = await page.evaluate(() => window.__paints);
    check(`admin ${tab} paints once`, paints === 1, `(${paints} paints)`);
  }
  await page.evaluate(() => {
    window.__paints = 0; window.__obs.disconnect();
    window.__obs = new MutationObserver((m) => { if (m.some((x) => x.addedNodes.length)) window.__paints++; });
    window.__obs.observe(document.querySelector('#view-activity'), { childList: true, subtree: true });
  });
  await page.click('.views [data-view=activity]');
  await page.waitForTimeout(700);
  check('the activity view paints once', (await page.evaluate(() => window.__paints)) === 1, `(${await page.evaluate(() => window.__paints)} paints)`);
  await page.click('.views [data-view=admin]');
  // The settings dialog: each tab with data is drawn once, with its data.
  await page.click('#user-btn');
  const setOpen = await paintsOf(page, '#modal', () => page.click('#user-menu button:text-is("Settings")'));
  check('settings opens drawn once', setOpen === 1, `(${setOpen} paints)`);
  for (const tab of ['API tokens', 'Security']) {
    const n = await paintsOf(page, '#modal .m-body', () => page.click(`dialog [role=tab]:text-is("${tab}")`));
    check(`the settings tab ${tab} is drawn once`, n === 1, `(${n} paints)`);
  }
  await page.keyboard.press('Escape');
  await page.waitForSelector('dialog[open]', { state: 'detached' });
  await page.unroute(/\/v1\/(iam|settings|audit|auth)\//);
  // service accounts: create, add a token, disable
  await page.click('#admin-nav button[data-tab=service-accounts]');
  await page.click('#admin-body button:has-text("New service account")');
  await page.fill('dialog input[name=name]', 'sa-ui-test');
  await page.click('dialog button[type=submit]');
  await page.waitForSelector('#admin-body td:has-text("sa-ui-test")');
  await page.click('#admin-body tr:has-text("sa-ui-test") button:has-text("Tokens")');
  await page.fill('dialog input[name=token-name]', 'ci');
  await page.click('dialog button:has-text("Create token")');
  await page.waitForSelector('dialog .secret');
  check('a service account token is shown once', (await page.locator('dialog .secret').textContent()).startsWith('ipam_t_'));
  await page.keyboard.press('Escape');
  await page.click('#admin-body tr:has-text("sa-ui-test") button:has-text("Disable")');
  await page.waitForSelector('#admin-body tr:has-text("sa-ui-test") .badge:has-text("disabled")');
  check('a service account can be disabled', true);
  // roles: create a custom one, it appears in the grant picker, then delete it
  await page.click('#admin-nav button[data-tab=roles]');
  await page.waitForSelector('#admin-body td:has-text("IPAM Viewer")');
  check('built-in roles open read-only', await (async () => {
    await page.click('#admin-body tr:has-text("IPAM Viewer") button:has-text("View")');
    await page.waitForSelector('dialog[open] input[name=permission]');
    const off = await page.locator('dialog[open] input[name=permission]:not([disabled])').count();
    await page.keyboard.press('Escape');
    return off === 0;
  })());
  await page.waitForSelector('dialog[open]', { state: 'detached' });
  await page.click('#admin-body button:has-text("New role")');
  await page.fill('dialog input[name=name]', 'ui-reader');
  await page.fill('dialog input[name=title]', 'UI Reader');
  await page.check('dialog input[name=permission][value="ipam.orgs.get"]');
  await page.click('dialog .m-foot button.primary');
  await page.waitForSelector('#admin-body td:has-text("UI Reader")');
  check('a custom role is created', (await page.locator('#admin-body tr:has-text("UI Reader") .badge').count()) === 0);
  await page.click('#admin-body tr:has-text("UI Reader") button:has-text("Delete")');
  await page.waitForSelector('#admin-body td:has-text("UI Reader")', { state: 'detached' });
  check('a custom role is deleted', true);
  await page.click('#admin-nav button[data-tab=access]');
  await page.waitForSelector('#admin-body .access');
  check('the admin sidebar groups its sections', (await page.locator('#admin-nav .admin-group-label').allTextContents()).join('|') === 'Catalogs|Identity & access|System'
    && (await page.locator('#admin-nav button').count()) === 12);
  check('the page header names and explains the section', (await page.locator('.admin-head h1').textContent()) === 'Global access'
    && (await page.locator('.admin-head p').textContent()).includes('every org'));
  check('the sidebar sits left of the page', (await page.locator('#view-admin .admin-side').boundingBox()).x < (await page.locator('.admin-head').boundingBox()).x);
  await page.fill('#admin-search', 'alertmanager');
  check('searching narrows the sidebar', (await page.locator('#admin-nav button').allTextContents()).join('|') === 'Integrations');
  await page.press('#admin-search', 'Enter');
  await page.waitForSelector('#admin-body .integ-card');
  check('Enter opens the first match', (await page.evaluate(() => location.pathname)) === '/admin/integrations');
  check('integrations lists the services', (await page.locator('.integ-card strong').allTextContents()).join('|') === 'Alertmanager|Elastic|Splunk|Webhooks and email');
  await page.click('.integ-card:has-text("Elastic")');
  await page.waitForSelector('#admin-body input[name=elastic_url]');
  check('a service opens its own form', await page.locator('#admin-body input[name=elastic_index]').count() === 1 && await page.locator('#admin-body input[name=splunk_hec_url]').count() === 0);
  await page.click('#admin-body button:has-text("Test connection")');
  await page.waitForSelector('#admin-body [role=status] .crit');
  check('Test connection reports a missing URL', (await page.locator('#admin-body [role=status]').textContent()).includes('no URL is set'));
  await page.click('#admin-body button:has-text("All integrations")');
  await page.waitForSelector('#admin-body .integ-card');
  await page.click('#admin-nav button[data-tab=integrations]');
  await page.waitForSelector('#admin-body .integ-card');
  // Webhooks: add, test, edit and delete a target (its URL variable is not set on the server).
  await page.click('.integ-card:has-text("Webhooks")');
  await page.waitForSelector('#admin-body button:has-text("Add webhook")');
  await page.click('#admin-body button:has-text("Add webhook")');
  await page.fill('#admin-body input[name=name]', 'ops');
  await page.fill('#admin-body input[name=url_env]', 'IPAM_WEBHOOK_UI_URL');
  await page.check('#admin-body label:has-text("Node deleted") input');
  await page.click('#admin-body .hook-form button[type=submit]');
  await page.waitForSelector('#admin-body .hook:has-text("ops")');
  check('a new webhook is listed with its events', (await page.locator('#admin-body .hook').innerText()).includes('Node deleted'));
  check('a missing variable is flagged', (await page.locator('#admin-body .hook .crit').innerText()).includes('missing IPAM_WEBHOOK_UI_URL'));
  await page.click('#admin-body .hook button:has-text("Test")');
  await page.waitForSelector('#admin-body [role=status] .crit');
  check('Test reports the missing variable', (await page.locator('#admin-body [role=status]').innerText()).includes('IPAM_WEBHOOK_UI_URL is not set'));
  await page.click('#admin-body .hook button:has-text("Edit")');
  check('editing keeps the name fixed', await page.locator('#admin-body input[name=name]').evaluate((el) => el.readOnly));
  await page.click('#admin-body .hook-form button:has-text("Cancel")');
  await page.click('#admin-body .hook button:has-text("Delete")');
  await page.waitForSelector('#admin-body .hooks', { state: 'detached' });
  // An email target has recipients instead of variables, and starts with the alerts.
  await page.click('#admin-body button:has-text("Add webhook")');
  await page.selectOption('#admin-body select[name=kind]', 'email');
  check('email asks for recipients, not for a URL', await page.locator('#admin-body textarea[name=recipients]').isVisible() && await page.locator('#admin-body input[name=url_env]').isHidden());
  await page.fill('#admin-body input[name=name]', 'team');
  await page.fill('#admin-body textarea[name=recipients]', 'ops@acme.test\nnet@acme.test');
  await page.screenshot({ path: `${OUT}/18-email-target.png` });
  await page.click('#admin-body .hook-form button[type=submit]');
  await page.waitForSelector('#admin-body .hook:has-text("team")');
  const team = await page.locator('#admin-body .hook').innerText();
  check('the email target lists its recipients and the alert events', team.includes('to ops@acme.test, net@acme.test') && team.includes('Alert firing, Alert resolved, Overlap detected'), team);
  await page.click('#admin-body .hook button:has-text("Test")');
  await page.waitForSelector('#admin-body [role=status] .ok');
  check('Test sends a mail', (await inbox.next()).includes('To: <ops@acme.test>'));
  await page.click('#admin-body .hook button:has-text("Delete")');
  await page.waitForSelector('#admin-body .hooks', { state: 'detached' });
  check('Delete removes the target', (await page.locator('#admin-body .hook').count()) === 0);
  await page.click('#admin-body button:has-text("All integrations")');
  await page.waitForSelector('#admin-body .integ-card');
  await page.fill('#admin-search', '');
  await page.screenshot({ path: `${OUT}/04b-admin-settings.png` });
  // Default dashboard: editable here, read-only when the deployment manages it.
  const dashRow = '#admin-body .field:has(> label:text-is("Default dashboard"))';
  await page.goto(BASE + '/admin/settings');
  await page.waitForSelector(dashRow);
  check('the default dashboard starts as the built-in one', (await page.locator(dashRow).innerText()).includes('built-in'));
  check('a super admin can make their dashboard the default', await page.locator(`${dashRow} button:has-text("Use my dashboard")`).isVisible());
  await page.route('**/v1/settings', async (route) => {
    if (route.request().method() !== 'GET') return route.continue();
    const res = await route.fetch();
    const body = await res.json();
    body.managed_fields = [...(body.managed_fields || []), 'dashboard_default_layout', 'webhooks'];
    body.dashboard_default_layout = [{ panel: 'Alerts', x: 0, y: 0, w: 12, h: 6 }];
    route.fulfill({ response: res, json: body });
  });
  await page.goto(BASE + '/admin/settings');
  await page.waitForSelector(dashRow);
  const managedDash = await page.locator(dashRow).innerText();
  check('a managed default dashboard is read-only', managedDash.includes('managed by the deployment') && managedDash.includes('1 panel')
    && (await page.locator(`${dashRow} button`).count()) === 0, managedDash);
  await page.goto(BASE + '/admin/integrations');
  await page.click('#admin-body .integ-card:has-text("Webhooks")');
  await page.waitForSelector('#admin-body h2:text-is("Webhooks and email")');
  check('managed webhooks offer no Add, Edit or Delete', (await page.locator('#admin-body button:has-text("Add webhook"), #admin-body .hook button:has-text("Edit")').count()) === 0
    && (await page.locator('#admin-body').innerText()).includes('managed by the deployment'));
  await page.unroute('**/v1/settings');
  await page.goto(BASE + '/admin/integrations');
  await page.waitForSelector('#admin-body .integ-card');
  await page.click('#admin-nav button[data-tab=access]');
  await page.waitForFunction(() => document.querySelector('#admin-body .access'));

  // ── Zen mode: the top-bar switch shows only the essentials, fetches no access or history, and is remembered
  {
    const sw = page.locator('#view-switch');
    const view = () => page.getAttribute('html', 'data-view');
    const checked = () => sw.getAttribute('aria-checked');
    // the knob's left edge inside the track: near 2px when off, near the right end when on
    const knob = () => page.evaluate(() => document.querySelector('#view-switch .thumb').getBoundingClientRect().left - document.querySelector('#view-switch .track').getBoundingClientRect().left);
    const countTransitions = () => page.evaluate(() => {
      window.__vt = 0;
      const start = document.startViewTransition.bind(document);
      document.startViewTransition = (cb) => { window.__vt++; return start(cb); };
    });
    check('zen: starts in Standard, switch off', (await view()) === 'detailed' && (await checked()) === 'false' && (await sw.getAttribute('role')) === 'switch');
    await page.click('.views [data-view=tree]');
    await page.waitForSelector('#tree .row');
    await expandToStages(page);
    await page.locator('#tree .row:has(.kind.k-stage)').first().click();
    await page.waitForFunction(() => !document.querySelector('#detail[aria-busy]') && document.querySelector('#detail .d-head .k-stage')
      && [...document.querySelectorAll('#detail h2')].some((x) => x.textContent.startsWith('History')));
    await page.waitForLoadState('networkidle');
    check('zen: Standard shows the ID line, properties, access and history', await page.locator('#detail .d-meta').isVisible()
      && await page.locator('#detail h2:has-text("Properties")').isVisible() && await page.locator('#detail h2:has-text("Access")').isVisible());
    const extra = [];
    const spy = (r) => { if (/\/v1\/(iam\/policy|audit|alert-silences)\b|capacity-history/.test(r.url())) extra.push(r.url()); };
    page.on('request', spy);
    check('zen: the switch reads "Standard" with its knob on the left while off', (await sw.innerText()).trim() === 'Standard' && (await knob()) < 4);
    const swWidth = (await sw.boundingBox()).width;
    await page.evaluate(() => { window.__same = 1; });
    await countTransitions();
    await sw.click();
    await page.waitForFunction(() => document.documentElement.dataset.view === 'zen' && !document.querySelector('#detail[aria-busy]')
      && ![...document.querySelectorAll('#detail h2')].some((x) => x.textContent.startsWith('History')));
    await page.waitForSelector('#detail h1');
    await page.waitForTimeout(300);
    check('zen: the switch turns it on without a reload', (await checked()) === 'true' && (await page.evaluate(() => window.__same)) === 1);
    await page.waitForTimeout(400); // the knob slides
    check('zen: the knob sits on the right while on', (await knob()) > 14);
    check('zen: the switch reads "Zen" while on, at the same width', (await sw.innerText()).trim() === 'Zen' && (await sw.boundingBox()).width === swWidth);
    check('zen: switching plays a view transition', (await page.evaluate(() => window.__vt)) === 1);
    const shown = async (sel) => page.locator(sel).first().isVisible();
    check('zen: keeps path, name, kind, CIDR, figures, map, children and Add/Edit', await shown('#detail .d-path') && await shown('#detail h1') && await shown('#detail .d-head .kind')
      && await shown('#detail .d-head .cidr') && await shown('#detail .stats') && await shown('#detail .map') && await shown('#detail h2:has-text("Subnetworks")')
      && await shown('#detail .d-actions .btn.primary') && await shown('#detail .d-actions button:has-text("Edit")'), '');
    const hidden = [];
    for (const sel of ['.d-meta', 'h2:has-text("Properties")', 'dl.kv', 'h2:has-text("Trend")', 'h2:has-text("Access")', 'h2:has-text("History")',
      '.d-actions button:has-text("Delete")', '.d-actions button:has-text("Export")', '.d-actions button:has-text("Copy CIDR")', 'h2 .faint',
      '.stat:has(.k:text-is("Total"))', '.stat:has(.k:text-is("In subnetworks"))', 'th:text-is("Type")', 'th:text-is("Addresses")']) {
      if (await page.locator('#detail ' + sel).first().isVisible()) hidden.push(sel);
    }
    check('zen: hides IDs, properties, trend, access, history, secondary actions, hints, secondary figures and columns', hidden.length === 0, hidden.join(', '));
    check('zen: keeps Available, Used and Largest free', await shown('#detail .stat:has(.k:text-is("Available"))') && await shown('#detail .stat:has(.k:text-is("Used"))')
      && await shown('#detail .stat:has(.k:text-is("Largest free"))'));
    await page.locator('#tree .row:has(.kind.k-block)').first().click();
    await page.waitForFunction(() => !document.querySelector('#detail[aria-busy]') && document.querySelector('#detail .map'));
    await page.waitForTimeout(300);
    check('zen: neither access, history, trend nor silences are fetched', extra.length === 0, extra.join(' '));
    page.off('request', spy);
    await page.screenshot({ path: `${OUT}/16-zen-block.png` });
    await page.click('.views [data-view=status]');
    await page.waitForSelector('#status-body .status-panel');
    check('zen: the dashboard hides its layout tools and panel info', !(await page.locator('#status-body .dash-tools').isVisible())
      && !(await page.locator('#status-body .status-panel .info').first().isVisible()) && await page.locator('#status-body .status-panel').first().isVisible());
    await page.click('.views [data-view=activity]');
    check('zen: the switch is hidden in Activity, where Zen changes nothing', !(await sw.isVisible()));
    await page.click('.views [data-view=tree]');
    await page.waitForSelector('#detail .map');
    check('zen: the switch is back in the Explorer', await sw.isVisible());

    await page.reload();
    await page.waitForSelector('#detail h1');
    check('zen: survives a reload', (await view()) === 'zen' && (await checked()) === 'true'
      && (await page.evaluate(() => JSON.parse(localStorage.getItem('ipam.prefs')).view)) === 'zen');
    const tab = await context.newPage();
    await tab.route('**/app.js', (r) => r.abort()); // only boot.js and topbar.js: what shows before the first paint
    await tab.goto(BASE + '/admin');
    check('zen: the switch is hidden on Admin before app.js runs', !(await tab.locator('#view-switch').isVisible()));
    await tab.goto(BASE + '/explorer');
    check('zen: a new tab is in Zen before app.js runs (no flash of Standard)', (await tab.getAttribute('html', 'data-view')) === 'zen'
      && (await tab.getAttribute('#view-switch', 'aria-checked')) === 'true');
    await tab.evaluate(() => localStorage.setItem('ipam.prefs', JSON.stringify({ ...JSON.parse(localStorage.getItem('ipam.prefs')), view: 'bogus' })));
    await tab.reload();
    check('zen: an unknown stored value falls back to Standard', (await tab.getAttribute('html', 'data-view')) === 'detailed');
    await tab.unroute('**/app.js');
    await tab.reload();
    await tab.waitForSelector('#tree .row');
    check('zen: app.js also reads an unknown value as Standard', (await tab.getAttribute('html', 'data-view')) === 'detailed'
      && (await tab.getAttribute('#view-switch', 'aria-checked')) === 'false');
    await tab.close();
    await page.evaluate(() => localStorage.setItem('ipam.prefs', JSON.stringify({ ...JSON.parse(localStorage.getItem('ipam.prefs')), view: 'zen' })));

    // keyboard: Space and Enter on the focused switch, with a visible focus ring
    await countTransitions();
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await sw.focus();
    await page.keyboard.press('Space');
    check('zen: Space on the switch turns it off', (await checked()) === 'false' && (await view()) === 'detailed');
    check('zen: reduced motion switches without a transition', (await page.evaluate(() => window.__vt)) === 0);
    await page.emulateMedia({ reducedMotion: null });
    await page.keyboard.press('Enter');
    await page.waitForFunction(() => document.documentElement.dataset.view === 'zen', null, { timeout: 3000 }).catch(() => {}); // the transition applies it a frame later
    check('zen: Enter turns it on again', (await checked()) === 'true' && (await view()) === 'zen');
    check('zen: the focused switch shows a focus ring', await sw.evaluate((el) => el.matches(':focus-visible') && getComputedStyle(el).outlineStyle !== 'none'));

    // the Settings group and the switch stay in sync; Reset to defaults means Standard
    // a click while the switch animates ends the animation at once
    await page.click('#view-switch');
    await page.click('#user-btn');
    await page.waitForTimeout(50);
    check('zen: a click during the animation ends it at once', !(await page.evaluate(() => document.documentElement.classList.contains('zen-moving'))));
    await page.waitForFunction(() => document.documentElement.dataset.view === 'detailed');
    await page.click('#user-menu button:text-is("Settings")');
    const viewSeg = page.locator('.set-section:has(.set-title:has-text("View"))');
    await viewSeg.waitFor();
    check('zen: Settings shows View: Standard selected', (await viewSeg.locator('button[aria-checked=true]').textContent()) === 'Standard');
    await viewSeg.locator('button:text-is("Zen")').click();
    check('zen: Settings and the switch stay in sync', (await checked()) === 'true');
    await viewSeg.locator('button:text-is("Standard")').click();
    check('zen: choosing Standard in Settings turns the switch off', (await checked()) === 'false' && (await view()) === 'detailed');
    await viewSeg.locator('button:text-is("Zen")').click();
    check('zen: choosing Zen in Settings turns the switch on', (await checked()) === 'true');
    await page.click('dialog button:text-is("Reset to defaults")');
    check('zen: Reset to defaults sets Standard', (await checked()) === 'false' && (await view()) === 'detailed'
      && (await viewSeg.locator('button[aria-checked=true]').textContent()) === 'Standard');
    await page.click('dialog button:has-text("Done")');
    await page.waitForSelector('#detail h2:has-text("History")');
    check('zen: back in Standard the node page loads access and history again', await page.locator('#detail h2:has-text("Access")').isVisible());

    await page.goto(BASE + '/admin/access');
    await page.waitForFunction(() => document.querySelector('#admin-body .access'));
  }

  // ── settings dialog persists per browser
  await page.keyboard.press(',');
  await page.waitForSelector('dialog[open] .theme-card');
  check('settings offers 3 themes', await page.locator('.theme-card').count() === 3);
  await page.click('.theme-card:has-text("Dusk")');
  await page.click('.seg-toggle button:has-text("Light")');
  const okColour = () => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--ok').trim());
  const plainOk = await okColour();
  check('colour-blind and contrast switches start off', (await page.getAttribute('html', 'data-cvd')) === 'off'
    && (await page.getAttribute('html', 'data-contrast')) === 'normal');
  await page.click('.set-section:has(.set-title:has-text("Colour-blind")) button:text-is("On")');
  await page.click('.set-section:has(.set-title:has-text("Contrast")) button:text-is("High")');
  check('colour-blind switch swaps the status colours', (await okColour()) !== plainOk);
  await page.click('dialog button:has-text("Done")');
  await page.reload();
  await page.waitForFunction(() => !document.querySelector('#view-admin').hidden && document.querySelector('#admin-body').textContent.includes('Global access'));
  check('a reload stays on the same admin tab', (await page.evaluate(() => location.pathname)) === '/admin/access'
    && (await page.locator('#admin-nav button.active').textContent()) === 'Global access');
  check('preferences survive reload (and so does the session)', (await page.getAttribute('html', 'data-theme')) === 'dusk'
    && (await page.getAttribute('html', 'data-mode')) === 'light'
    && (await page.getAttribute('html', 'data-cvd')) === 'on' && (await page.getAttribute('html', 'data-contrast')) === 'high');

  check('favicon follows the theme accent', ((await page.getAttribute('link[rel="icon"]', 'href')) || '').includes('%234f46e5'));

  // ── sign out
  await page.click('#user-btn');
  await page.click('#user-menu button:has-text("Sign out")');
  await page.waitForSelector('#login-screen:not([hidden])');
  check('sign out returns to the sign-in screen', true);

  // ── bob: allocator on prod via the netops group
  const bobCtx = await browser.newContext({ viewport: { width: 1440, height: 860 }, deviceScaleFactor: 2 });
  const bobPage = await bobCtx.newPage();
  watch(bobPage, 'bob');
  await bobPage.goto(BASE + '/');
  await signIn(bobPage, 'bob@acme.test', 'demo-password-123');
  check('bob has no New org button', !(await bobPage.locator('#new-org').isVisible()));
  check('bob has no Admin view', !(await bobPage.locator('.views [data-view=admin]').isVisible()));
  const rows = await bobPage.locator('#tree .row').allTextContents();
  check('bob sees only eu.region.acme', rows.some((r) => r.includes('eu.region.acme')) && !rows.some((r) => r.includes('corp.internal')), rows.join(' | '));
  check('bob does not see the int stage', !rows.some((r) => r.includes('10.0.64.0/19')), rows.join(' | '));
  check('limited org shows a notice', (await bobPage.locator('#detail .notice').count()) === 1);
  check('limited org offers no edit', (await bobPage.locator('#detail button:has-text("Edit")').count()) === 0);
  await bobPage.keyboard.press('/');
  await bobPage.keyboard.type('k8s-nodes');
  await bobPage.waitForSelector('.pal-item');
  await bobPage.keyboard.press('Enter');
  await bobPage.waitForTimeout(400);
  await bobPage.keyboard.press('h');
  await bobPage.waitForTimeout(500);
  check('bob can add subnetworks to prod', (await bobPage.locator('#detail button:has-text("Add subnetwork")').count()) === 1);
  check('bob cannot delete prod', (await bobPage.locator('#detail button:has-text("Delete")').count()) === 0);
  check('bob cannot grant on prod', (await bobPage.locator('.access button:has-text("Grant access")').count()) === 0);
  await bobPage.waitForSelector('#detail .history .event');
  check('bob sees prod history', (await bobPage.locator('#detail .history .event').count()) > 0);
  await bobPage.keyboard.press('g');
  await bobPage.keyboard.press('h');
  await bobPage.waitForSelector('#view-activity:not([hidden]) .event');
  await bobPage.click('#activity-nav button[data-key=since][data-value="all"]');
  await bobPage.waitForTimeout(600);
  const bobAct = await bobPage.locator('#activity-body').textContent();
  check('bob activity excludes other orgs and sign-ins', !bobAct.includes('corp.internal') && !bobAct.includes('vpc-main') && !bobAct.includes('signed in'), bobAct.slice(0, 300));
  check('bob has no admin kinds in the filter', (await bobPage.locator('#activity-nav button[data-value="user"]').count()) === 0);
  check('bob opens Status', await openStatus(bobPage));
  const bobRows = await bobPage.locator('.status-panel:has(h2:text-is("Closest to full")) .status-row').allTextContents();
  check('bob sees only his stage in Status', bobRows.length === 1 && bobRows[0].includes('prod'), bobRows.join(' | '));
  check('bob has no Links panel', (await bobPage.locator('.status-panel:has(h2:text-is("Links"))').count()) === 0);
  check('bob: no figures on the block above his stage', (await bobPage.locator('.map-cell-head .pct').count()) === 0);
  const bobMap = await bobPage.locator('.block-map').innerHTML();
  check('bob: the map shows his stage and no free space it cannot know',
    (await bobPage.locator('.block-map .tile.stage').count()) === 1 && (await bobPage.locator('.block-map .tile.free').count()) === 0
    && !bobMap.includes('10.0.64.0/19'));
  check('bob: one stage type bar', (await bobPage.locator('.vbars .vbar').count()) === 1);
  await bobPage.click('.block-map .tile.stage');
  await bobPage.waitForSelector('.block-map .tile.subnet');
  check('bob: selecting his stage maps its subnetworks', (await bobPage.locator('.block-map .tile.subnet').count()) >= 1);
  await bobPage.click('.map-title .crumb:has-text("Everything")');
  await bobPage.waitForSelector('.map-multi');
  await bobPage.setViewportSize({ width: 1440, height: 1500 });
  check('bob with one org gets no org picker', (await bobPage.locator('.org-pick').count()) === 0);
  await bobPage.screenshot({ path: `${OUT}/07b-bob-dashboard.png` });
  await bobPage.setViewportSize({ width: 1440, height: 860 });
  await bobPage.keyboard.press('g');
  await bobPage.keyboard.press('t');
  await bobPage.waitForTimeout(300);
  await bobPage.screenshot({ path: `${OUT}/05-bob.png` });

  // ── phone width
  const phone = await bobCtx.newPage();
  await phone.setViewportSize({ width: 390, height: 844 });
  watch(phone, 'phone');
  await phone.goto(BASE + '/explorer');
  await phone.waitForSelector('#tree .row');
  // open orgs and blocks until the prod stage shows, leaving the stage shut
  for (let i = 0; i < 4 && !(await phone.locator('#tree .row:has-text("prod")').count()); i++) await phone.locator('#tree .caret.shut').first().click();
  const prodCaret = phone.locator('#tree .row:has-text("prod") .caret').first();
  if (await prodCaret.evaluate((el) => el.classList.contains('open'))) await prodCaret.click(); // this context remembers open nodes
  check('the tab highlight sits on the active tab without Admin', await phone.evaluate(async () => {
    const bar = document.querySelector('.views'), a = bar.querySelector('.active').getBoundingClientRect(), s = getComputedStyle(bar, '::before');
    await Promise.all(document.getAnimations().map((x) => (x.effect.getComputedTiming().endTime === Infinity ? null : x.finished.catch(() => {}))));
    return bar.querySelector('[data-view=admin]').hidden && Math.abs(new DOMMatrix(s.transform).m41 - a.left) < 1 && Math.abs(parseFloat(s.width) - a.width) < 1;
  }));
  check('no horizontal page scroll at 390px', !(await phone.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)));
  await phone.screenshot({ path: `${OUT}/06-phone.png` });
  await phone.click('#tree .row:has-text("prod") .name');
  check('on a phone a node with children opens in the tree', (await phone.locator('#tree .row:has-text("k8s-nodes-a")').count()) === 1
    && await phone.locator('.tree-pane').isVisible());
  await phone.click('#tree .row.selected .row-open');
  await phone.waitForSelector('#detail .back-tree');
  check('on a phone a tapped node replaces the tree', !(await phone.locator('.tree-pane').isVisible()));
  await phone.screenshot({ path: `${OUT}/06b-phone-detail.png` });
  await phone.click('#detail .back-tree');
  check('Back shows the tree again', await phone.locator('.tree-pane').isVisible());
  await phone.keyboard.press('g');
  await phone.keyboard.press('s');
  await phone.waitForSelector('#view-status:not([hidden]) .status-panel');
  check('Dashboard has no horizontal scroll at 390px', !(await phone.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)));
  // main hides overflow, so also check that no row pushes its figures off-screen
  check('Dashboard rows fit at 390px', await phone.evaluate(() => [...document.querySelectorAll('#view-status .status-row .pct')]
    .every((el) => el.getBoundingClientRect().right <= window.innerWidth)));
  await phone.screenshot({ path: `${OUT}/08-status-phone.png` });

  // ── a second stage of the same type in one block
  const adminCtx = await browser.newContext({ viewport: { width: 1440, height: 860 }, deviceScaleFactor: 2 });
  const p2 = await adminCtx.newPage();
  watch(p2, 'admin2');
  await p2.goto(BASE + '/');
  await signIn(p2, ADMIN_EMAIL, ADMIN_PASSWORD);
  await expandToStages(p2);
  await p2.click('#tree .row:has-text("vpc-main") .name');
  await p2.waitForSelector('.map .seg.gap.free');
  await p2.click('.map .seg.gap.free');
  await p2.waitForSelector('.map-place-form select[name=stage_type]');
  await p2.selectOption('.map-place-form select[name=stage_type]', 'prod');
  check('the stage form offers a type already used in the block', (await p2.locator('.map-place-form select[name=stage_type]').inputValue()) === 'prod');
  await p2.click('.map-place-form button[type=submit]');
  await p2.waitForFunction(() => document.querySelector('#detail h1')?.textContent === 'prod-2');
  check('the second prod stage is named prod-2', (await title(p2)) === 'prod-2');
  check('the tree shows its type next to the name', (await p2.locator('#tree .row:has-text("prod-2") .tag').textContent()).includes('prod'));
  await p2.screenshot({ path: `${OUT}/14-second-stage.png` });

  // ── deletes wait a few seconds and can be undone meanwhile
  const prod2 = p2.locator('#tree .row:has-text("prod-2")');
  await p2.keyboard.press('x'); // a stage with nothing in it goes without a dialog
  check('the pending delete shows in the tree', (await p2.locator('#tree .row.pending-delete:has-text("prod-2")').count()) === 1);
  await p2.click('.toast button:has-text("Undo")');
  await p2.waitForTimeout(5600);
  check('Undo keeps the stage', (await prod2.count()) === 1);
  await p2.keyboard.press('x');
  await p2.waitForSelector('.toast:has-text("Deleted stage prod-2")', { timeout: 15000 });
  await p2.waitForTimeout(400);
  check('without Undo the stage is deleted', (await prod2.count()) === 0);

  // ── alert silences: start one from an alert, manage it in Admin, see it on the node page
  // A low warning threshold and a short interval make sure there is an alert to silence.
  const firing = await p2.evaluate(async () => {
    await fetch('/v1/settings', { method: 'PATCH', headers: { 'Content-Type': 'application/merge-patch+json' },
      body: JSON.stringify({ alert_eval_interval_seconds: 10, utilization_warning_threshold: 0.01 }) });
    for (let i = 0; i < 90; i++) {
      if ((await (await fetch('/v1/alerts')).json()).some((a) => a.labels.level === 'stage')) return true;
      await new Promise((r) => setTimeout(r, 1000));
    }
    return false;
  });
  check('a stage alert fires to silence', firing);
  await p2.reload();
  await p2.waitForSelector('#tree .row');
  await p2.click('#alerts-pill');
  await p2.waitForSelector('#modal[open]');
  const silenceBtn = p2.locator('#modal button:text-is("Silence")').first();
  check('the alerts list offers Silence', (await silenceBtn.count()) > 0);
  if (await silenceBtn.count()) {
    await silenceBtn.click();
    await p2.waitForSelector('#modal[open] textarea[name=reason]');
    check('the silence form suggests 30 days', (await p2.locator('#modal select[name=for]').inputValue()) === '30');
    await p2.fill('#modal textarea[name=reason]', 'full on purpose (ui test)');
    await p2.selectOption('#modal select[name=for]', '7');
    await p2.click('#modal button[type=submit]');
    await p2.waitForSelector('.toast:has-text("Silenced")');
    await p2.goto(BASE + '/admin/alert-silences');
    const row = p2.locator('#admin-body tr:has-text("full on purpose (ui test)")');
    await row.waitFor();
    check('the silence is listed as active', (await row.locator('td[data-label="State"] span').textContent()) === 'active');
    await p2.screenshot({ path: `${OUT}/15-alert-silences.png` });
    await row.locator('input[role=switch]').click();
    await row.locator('td[data-label="State"] span:text-is("off")').waitFor();
    check('the switch turns the silence off', true);
    await row.locator('input[role=switch]').click();
    await row.locator('td[data-label="State"] span:text-is("active")').waitFor();
    const [x] = (await p2.evaluate(() => fetch('/v1/alert-silences').then((r) => r.json()))).items;
    await p2.goto(`${BASE}/explorer/${x.node_kind}/${x.node}`);
    await p2.waitForSelector('#detail .silence-hint');
    check('the node page shows the silence next to its figures', /silenced until/.test(await p2.locator('#detail .silence-hint').first().textContent()));
  }

  // ── one alert per overlapping range, with its blocks; accepted ranges in the global settings
  const shared = await p2.evaluate(async () => {
    const post = (path, body) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }).then((r) => r.json());
    for (const n of ['one', 'two', 'three']) {
      const org = await post('/v1/orgs', { name: `shared-${n}.${n === 'one' ? 'a-long-name-for-an-org.' : ''}acme`, hyperscaler: 'aws' });
      await post(`/v1/orgs/${org.id}/blocks`, { name: 'default', cidr: '172.31.0.0/16' });
    }
    for (let i = 0; i < 90; i++) { // the evaluation before may still sleep for the old interval
      const hit = (await (await fetch('/v1/alerts')).json()).filter((a) => a.labels.cidr === '172.31.0.0/16' && a.nodes);
      if (hit.length) return hit;
      await new Promise((r) => setTimeout(r, 1000));
    }
    return [];
  });
  check('three orgs with one range give one alert', shared.length === 1 && shared[0].nodes_total === 3, JSON.stringify(shared));
  await p2.goto(BASE + '/explorer');
  await p2.waitForSelector('#tree .row');
  await p2.click('#alerts-pill');
  const sharedRow = p2.locator('#modal tr:has-text("172.31.0.0/16")');
  await sharedRow.locator('.alert-nodes summary').click();
  check('the alert lists the three blocks', (await sharedRow.locator('.alert-nodes li').count()) === 3);
  await sharedRow.locator('button:text-is("Silence")').click();
  await p2.waitForSelector('#modal select[name=node]');
  check('a silence asks which of the blocks', (await p2.locator('#modal select[name=node] option').count()) === 3);
  await p2.goto(BASE + '/admin/settings');
  await p2.fill('.settings-form textarea[name=accepted]', '172.31.0.0/16\n100.64.0.0/10');
  await p2.click('.settings-form button[type=submit]');
  await p2.waitForSelector('.toast:has-text("Global settings saved")');
  check('accepted overlaps are saved', JSON.stringify(await p2.evaluate(() => fetch('/v1/settings').then((r) => r.json()).then((s) => s.accepted_overlap_ranges))) === '["172.31.0.0/16","100.64.0.0/10"]');

  // ── a secondary range over another subnetwork of the block: the form warns, or refuses
  const gkeId = await p2.evaluate(async () => {
    const post = (path, body) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }).then((r) => r.json());
    const org = await post('/v1/orgs', { name: 'pods.acme', hyperscaler: 'gcp' });
    const block = await post(`/v1/orgs/${org.id}/blocks`, { name: 'core', cidr: '10.200.0.0/16' });
    const stage = await post(`/v1/blocks/${block.id}/stages`, { stage_type: 'dev', cidr: '10.200.0.0/20' });
    const subnet = (name, cidr) => post(`/v1/stages/${stage.id}/subnetworks`, { name, subnet_type: 'internal', cidr });
    await subnet('web', '10.200.0.0/24');
    return (await subnet('gke', '10.200.1.0/24')).id;
  });
  const typeRange = async () => {
    await p2.goto(`${BASE}/explorer/subnetwork/${gkeId}`);
    await p2.waitForSelector('#detail h1:has-text("gke")');
    await p2.keyboard.press('n');
    await p2.fill('dialog[open] input[name=cidr]', '10.200.0.0/26');
    await p2.waitForSelector('.verdict.warn, .verdict.bad');
    return p2.locator('.verdict').evaluate((el) => [el.className, el.textContent]);
  };
  const warned = await typeRange();
  check('the form warns about an overlap in the block', warned[0] === 'verdict warn' && warned[1].includes('core/dev/web'), warned.join(' | '));
  await p2.goto(BASE + '/admin/settings');
  await p2.selectOption('.settings-form select[name=secondary]', 'reject');
  await p2.click('.settings-form button[type=submit]');
  await p2.waitForSelector('.toast:has-text("Global settings saved")');
  const refused = await typeRange();
  check('  and refuses it once the setting says so', refused[0] === 'verdict bad' && refused[1].includes('core/dev/web'), refused.join(' | '));

  // ── a deleted subnetwork: its range waits and is marked, and the trash brings it back
  const gkeStage = await p2.evaluate(async (id) => {
    const net = await (await fetch(`/v1/subnetworks/${id}`)).json();
    await fetch('/v1/settings', { method: 'PATCH', headers: { 'Content-Type': 'application/merge-patch+json' }, body: JSON.stringify({ reuse_delay_days: 30 }) });
    await fetch(`/v1/subnetworks/${id}?recursive=true`, { method: 'DELETE' });
    return net.stage_id;
  }, gkeId);
  await p2.goto(`${BASE}/explorer/stage/${gkeStage}`);
  await p2.waitForSelector('.map .seg.gap.waiting');
  await p2.hover('.map .seg.gap.waiting');
  const waitText = await p2.locator('.map-info').textContent();
  check('the allocation bar marks the waiting range', (await p2.locator('.map .seg.gap.waiting').count()) === 1 && waitText.includes('10.200.1.0/24') && waitText.includes('auto-allocation skips it until'), waitText);
  await p2.screenshot({ path: `${OUT}/21-waiting.png` });
  await p2.goto(BASE + '/activity');
  await p2.click('#activity-filters button:has-text("Trash")');
  const gone = p2.locator('dialog[open] tr:has-text("pods.acme / core / dev")');
  await gone.waitFor();
  check('the trash names the subnetwork and its stage', (await gone.textContent()).includes('gke'));
  await gone.locator('button:has-text("Restore")').click();
  await gone.waitFor({ state: 'detached' });
  await p2.goto(`${BASE}/explorer/stage/${gkeStage}`);
  await p2.waitForSelector('.map .seg.item >> nth=1');
  check('restored, nothing waits any more', (await p2.locator('.map .seg.gap.waiting').count()) === 0);

  // ── every view on a phone, a small phone and a landscape phone, with touch
  await phoneChecks({ browser, BASE, OUT, check, email: ADMIN_EMAIL, password: ADMIN_PASSWORD });
  await apiFirstOpen({ browser, BASE, check, email: ADMIN_EMAIL, password: ADMIN_PASSWORD });

  check('no console errors / CSP violations', problems.length === 0, '\n  ' + problems.join('\n  '));
  await browser.close();
  console.log(`\n${passed} passed, ${failed} failed`);
  process.exit(failed ? 1 : 0);
})().catch((e) => { console.error(e); process.exit(2); });
