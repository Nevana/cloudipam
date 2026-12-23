// Records the README's tour of the web UI as a GIF, against the seeded server that scripts/demo.sh starts:
//   node demo/video.js <url> <desktop|mobile> <dark|light> <out.gif>
// Needs ffmpeg. Env: PLAYWRIGHT_MODULE (path to playwright or playwright-core), CHROME_PATH (browser binary).
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const [, , BASE, DEVICE, MODE, OUT] = process.argv;
const PHONE = DEVICE === 'mobile';
const SIZE = PHONE ? { width: 390, height: 780 } : { width: 1200, height: 720 };
const SCALE = PHONE ? 1.5 : 1;
const FPS = 12;

// Headless browsers draw no pointer: a cursor on the desktop, a dot under the finger on a phone.
function drawPointer(phone) {
  const el = document.createElement('div');
  el.popover = 'manual'; // the top layer, so that dialogs do not cover it
  el.style.cssText = `position:fixed;inset:auto;margin:0;padding:0;border:0;overflow:visible;background:none;pointer-events:none;left:0;top:0;${phone ? 'opacity:0;transition:opacity .15s' : ''}`;
  el.innerHTML = phone
    ? '<div style="width:36px;height:36px;margin:-18px;border-radius:50%;background:#8888;border:2px solid #fffb;box-sizing:border-box;box-shadow:0 0 0 1px #0006"></div>'
    : '<svg width="20" height="24" style="display:block"><path d="M2 1v17l4.5-4 3 7 3-1.3-3-6.700h6z" fill="#fff" stroke="#000" stroke-width="1.3"/></svg>';
  document.body.append(el);
  window.pointer = {
    at(x, y) { if (el.matches(':popover-open')) el.hidePopover(); el.showPopover(); el.style.translate = `${x}px ${y}px`; },
    show(on) { el.style.opacity = on ? 1 : 0; },
  };
}

(async () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'video-'));
  const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || undefined });
  try {
    const context = await browser.newContext({
      baseURL: BASE,
      viewport: SIZE, deviceScaleFactor: SCALE, isMobile: PHONE, hasTouch: PHONE,
    });
    const login = await context.request.post('/v1/auth/login', { headers: { Origin: BASE }, data: { email: 'lena@acme.example', password: 'demo-password-123' } });
    if (!login.ok()) throw new Error(`sign-in failed: ${login.status()}`);
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    await page.addInitScript((mode) => localStorage.setItem('ipam.prefs', JSON.stringify({ mode })), MODE);
    await page.goto('/dashboard');
    const map = page.locator('.status-panel', { has: page.getByRole('heading', { name: 'Allocation map' }) });
    await map.waitFor();
    await page.waitForTimeout(2000);
    await page.evaluate(drawPointer, PHONE);

    // ── Camera: one screenshot after the other, each shown until the next different one ──
    const cdp = await context.newCDPSession(page);
    const frames = [];
    let rolling = true, last;
    const camera = (async () => {
      while (rolling) {
        const at = Date.now();
        const { data } = await cdp.send('Page.captureScreenshot', { format: 'png', optimizeForSpeed: true, clip: { x: 0, y: 0, ...SIZE, scale: SCALE } });
        if (data !== last) {
          const file = path.join(tmp, `${frames.length}.png`);
          fs.writeFileSync(file, data, 'base64');
          frames.push({ at, file });
          last = data;
        }
        await new Promise((r) => setTimeout(r, Math.max(0, 1000 / FPS - (Date.now() - at))));
      }
    })();
    camera.catch(() => {}); // when a step fails, report that and not the camera it takes down

    // ── Hands ──
    const rest = (ms) => page.waitForTimeout(ms);
    let x = 600, y = 420;
    const press = async (target) => {
      const el = (typeof target === 'string' ? page.locator(target) : target).first();
      await el.waitFor();
      await el.scrollIntoViewIfNeeded();
      const box = await el.boundingBox();
      const [toX, toY] = [box.x + Math.min(box.width / 2, 90), box.y + box.height / 2];
      if (PHONE) {
        await page.evaluate(([a, b]) => { window.pointer.at(a, b); window.pointer.show(true); }, [toX, toY]);
        await rest(280);
        await el.tap();
        await page.evaluate(() => window.pointer.show(false));
      } else {
        const [fromX, fromY] = [x, y];
        for (let i = 1; i <= 8; i++) {
          const t = i / 8, ease = t * t * (3 - 2 * t);
          [x, y] = [fromX + (toX - fromX) * ease, fromY + (toY - fromY) * ease];
          await page.mouse.move(x, y);
          await page.evaluate(([a, b]) => window.pointer.at(a, b), [x, y]);
          await rest(35);
        }
        await rest(150);
        await page.mouse.click(x, y);
      }
      await rest(450);
    };
    const type = (text) => page.keyboard.type(text, { delay: 90 });
    const scrollTo = async (target) => {
      await target.evaluate((el, block) => el.scrollIntoView({ behavior: 'smooth', block }), PHONE ? 'start' : 'center');
      await rest(900);
    };
    const row = (kind, name) => page.locator(`#tree .row:has(.k-${kind})`).filter({ has: page.getByText(name, { exact: true }) });

    // ── The tour ──
    if (!PHONE) await page.evaluate(([a, b]) => window.pointer.at(a, b), [x, y]);
    await rest(1500);
    await scrollTo(map);
    await rest(2000);

    await press('.views [data-view=tree]');
    await press(row('org', 'aws.acme.internal').locator('.caret'));
    await press(row('block', 'aws-main').locator('.caret'));
    await press(row('stage', 'dev').locator('.name'));
    if (PHONE) await press(row('stage', 'dev').locator('.row-open')); // on a phone the first tap stays in the tree
    await rest(1300);

    await press(page.getByRole('button', { name: 'Add subnetwork' }));
    await type('payments');
    await rest(300);
    await page.selectOption('#modal [name=subnet_type]', 'internal');
    await rest(500);
    await press('#modal [name=auto-prefix]');
    await page.keyboard.press('ControlOrMeta+a');
    await type('24');
    const verdict = await page.locator('#modal .verdict.ok', { hasText: '/24' }).textContent();
    const cidr = verdict.match(/[\d.]+\/24/)[0];
    await rest(1700);
    await press('#modal button[type=submit]');
    await page.locator('#detail h1', { hasText: 'payments' }).waitFor();
    await page.locator('#detail', { hasText: cidr }).waitFor();
    await rest(2300);

    await press('#palette-btn');
    await type(cidr.replace(/0\/24$/, '17'));
    await page.locator('.pal-item', { hasText: 'payments' }).waitFor();
    await rest(1900);
    await press('dialog[open] .icon.x');

    await press('.views [data-view=activity]');
    await page.locator('#activity-body', { hasText: 'payments' }).waitFor();
    await rest(2500);

    rolling = false;
    await camera;
    const end = Date.now();
    const list = frames.map((f, i) => `file '${f.file}'\nduration ${((frames[i + 1]?.at ?? end) - f.at) / 1000}`);
    fs.writeFileSync(path.join(tmp, 'list'), `${list.join('\n')}\nfile '${frames.at(-1).file}'\n`);
    execFileSync('ffmpeg', ['-v', 'error', '-y', '-f', 'concat', '-safe', '0', '-i', path.join(tmp, 'list'), '-filter_complex',
      `fps=${FPS},split[a][b];[a]palettegen=max_colors=128[p];[b][p]paletteuse=dither=none:diff_mode=rectangle`, OUT]);
    console.log(`${OUT}: ${frames.length} frames, ${((end - frames[0].at) / 1000).toFixed(0)} s, ${(fs.statSync(OUT).size / 1e6).toFixed(1)} MB`);
  } finally {
    await browser.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
})().catch((e) => { console.error(e); process.exit(1); });
