// Throwaway proof of wave OF0 (spec 126). Helpers shared by the browser scripts.
import { chromium } from 'playwright';
import fs from 'node:fs';

export const BASE = process.env.BASE || 'http://localhost:8080';
export const SECOND = process.env.SECOND || 'http://office.localhost:8080';
export const OUT = process.env.OUT || '/out';
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export async function launch() {
  // The browser says localhost and office.localhost, which are secure contexts over plain http, as
  // a real installation behind TLS would be. Its resolver sends both names to the stand-in host's
  // container, which is the only thing the browser's network holds.
  return chromium.launch({
    args: ['--no-sandbox', '--host-resolver-rules=MAP localhost kenwerk, MAP office.localhost kenwerk'],
  });
}

export async function newPerson(browser, user) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } });
  const page = await ctx.newPage();
  await page.goto(`${BASE}/login?user=${user}`);
  await page.close();
  return ctx;
}

/** Opens the host page for one document and collects what goes wrong. */
export async function openHost(ctx, { doc, user, perm = 'edit', via = 'C', flags = '' }) {
  const page = await ctx.newPage();
  page.problems = [];
  page.on('console', (m) => {
    if (['error', 'warning'].includes(m.type())) page.problems.push(`console.${m.type()}: ${m.text().slice(0, 240)} @ ${m.location().url.slice(0, 120)}`);
  });
  page.on('pageerror', (e) => page.problems.push(`pageerror: ${String(e).slice(0, 500)} | ${String(e.stack || '').split('\n').slice(1, 3).join(' / ').slice(0, 300)}`));
  page.on('requestfailed', (r) => page.problems.push(`requestfailed: ${r.method()} ${r.url().slice(0, 160)} ${r.failure()?.errorText}`));
  page.on('response', (r) => {
    if (r.status() >= 400) page.problems.push(`http ${r.status()}: ${r.request().method()} ${r.url().slice(0, 160)}`);
  });
  const q = new URLSearchParams({ doc, user, perm, via, flags });
  await page.goto(`${BASE}/host?${q}`);
  return page;
}

export function engineFrame(page) {
  return page.frames().find((f) => f !== page.mainFrame() && /office-engine|office\.kenwerk/.test(f.url()));
}

/** Waits until the host page has seen a postMessage with this id (and, optionally, a value text). */
export async function waitMessage(page, id, text = '', timeout = 90000) {
  await page.waitForFunction(([i, t]) => (window.__msgs || []).some((m) => m.id === i && m.values.includes(t)), [id, text], { timeout });
}

export async function messages(page) {
  return page.evaluate(() => window.__msgs || []);
}

export async function shot(page, name) {
  fs.mkdirSync(`${OUT}/shots`, { recursive: true });
  await page.screenshot({ path: `${OUT}/shots/${name}.png` });
}

/** What a script inside the engine's frame can reach of Kenwerk's origin. */
export async function probeFrame(frame) {
  return frame.evaluate(async () => {
    const out = { origin: window.origin, secure: window.isSecureContext };
    try { out.cookie = document.cookie; } catch (e) { out.cookie = `ERR ${e.name}`; }
    try { out.localStorage = String(localStorage.length); } catch (e) { out.localStorage = `ERR ${e.name}`; }
    try {
      const r = await fetch(`${window.location.protocol}//${window.location.host}/api/whoami`, { credentials: 'include' });
      out.whoami = r.status;
    } catch (e) { out.whoami = `ERR ${e.name}`; }
    try { out.parentCookie = window.parent.document.cookie; } catch (e) { out.parentCookie = `ERR ${e.name}`; }
    return out;
  });
}

/** Clicks into the document area so the next keys are typed into the document. */
export async function focusDocument(page, offsetY = 120) {
  const frame = engineFrame(page);
  for (const sel of ['#document-container', '#map', 'canvas']) {
    const el = frame.locator(sel).first();
    if (await el.count()) {
      const box = await el.boundingBox();
      if (box) {
        await page.mouse.click(box.x + box.width / 2, box.y + offsetY);
        return sel;
      }
    }
  }
  return null;
}

export async function typeText(page, text, { end = false } = {}) {
  await focusDocument(page);
  if (end) await page.keyboard.press('Control+End');
  await page.keyboard.type(text, { delay: 40 });
}

export async function saveNow(page) {
  await page.evaluate(() => window.__send({ MessageId: 'Action_Save', Values: { DontTerminateEdit: true, DontSaveIfUnmodified: false, Notify: true } }));
}

export async function stubJson(path) {
  // The script itself, unlike the browser, reaches the stand-in host by its container name.
  const r = await fetch(`http://kenwerk:8080${path}`);
  return r.json();
}

export async function loaded(page, timeout = 120000) {
  await waitMessage(page, 'App_LoadingStatus', 'Document_Loaded', timeout);
}

export function report(title, obj) {
  console.log(`## ${title}\n${JSON.stringify(obj, null, 1)}`);
}
