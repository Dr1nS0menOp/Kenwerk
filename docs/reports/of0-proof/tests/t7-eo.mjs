// Euro-Office through the Document Server API: two people open one document, both type, the
// callback saves. SCENARIO: coedit (default), probe, view.
import { launch, newPerson, openHost, shot, report, sleep, stubJson } from './lib.mjs';

const doc = process.env.DOC || 'doc1';
const via = process.env.VIA || 'B';
const scenario = process.env.SCENARIO || 'coedit';
const browser = await launch();

function hostFrame(page) {
  return page.frames().find((f) => f !== page.mainFrame() && /_kenwerk\/eo-host/.test(f.url()));
}

async function ready(page, timeout = 180000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    const f = hostFrame(page);
    if (f) {
      const ev = await f.evaluate(() => (window.__events || []).map((e) => e.n)).catch(() => []);
      if (ev.includes('onDocumentReady')) return ev;
      if (ev.includes('onError')) throw new Error(`onError: ${JSON.stringify(await f.evaluate(() => window.__events))}`);
    }
    await sleep(1000);
  }
  throw new Error('editor not ready');
}

async function open(user, perm = 'edit', flags = '') {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via, perm, flags });
  try {
    await ready(page);
  } catch (e) {
    const f = hostFrame(page);
    report(`${user} not ready`, { err: String(e).slice(0, 400), events: f ? await f.evaluate(() => window.__events).catch(() => null) : null, problems: page.problems.slice(0, 12) });
    await shot(page, `eo-${user}-notready`);
    throw e;
  }
  await sleep(2000);
  return page;
}

async function typeInEditor(page, text) {
  const w = page.viewportSize();
  await page.mouse.click(w.width / 2, w.height / 2 - 100);
  await sleep(400);
  await page.keyboard.type(text, { delay: 40 });
  // A spreadsheet cell keeps what was typed only after Enter.
  await page.keyboard.press('Enter');
}

try {
  if (scenario === 'probe') {
    const p = await open('alice');
    const f = hostFrame(p);
    report('events', await f.evaluate(() => window.__events));
    const probe = await f.evaluate(async () => {
      const out = { origin: window.origin, secure: window.isSecureContext };
      try { out.cookie = document.cookie; } catch (e) { out.cookie = `ERR ${e.name}`; }
      try { out.localStorage = String(localStorage.length); } catch (e) { out.localStorage = `ERR ${e.name}`; }
      try { out.parentCookie = window.parent.document.cookie; } catch (e) { out.parentCookie = `ERR ${e.name}`; }
      return out;
    });
    report('probe of the host page frame', probe);
    const inner = f.childFrames().map((c) => c.url().replace(/\?.*/, ''));
    report('child frames', inner);
    await shot(p, `eo-probe-${via}`);
    report('problems', p.problems.slice(0, 20));
  } else if (scenario === 'coedit') {
    const alice = await open('alice');
    const bob = await open('bob');
    await shot(alice, `eo-coedit-${via}-alice-open`);
    await typeInEditor(alice, 'ALICEEO ');
    await sleep(1500);
    await typeInEditor(bob, 'BOBEO ');
    await sleep(3000);
    await shot(bob, `eo-coedit-${via}-bob`);
    report('alice problems', alice.problems.slice(0, 10));
    await sleep(2000);
    await alice.close();
    await sleep(15000);
    await bob.close();
    await sleep(25000);
  } else if (scenario === 'command') {
    // The command service: who is in the document, a save on demand, and sending a person away.
    const alice = await open('alice');
    const bob = await open('bob');
    await typeInEditor(alice, 'CMDALICE ');
    await sleep(3000);
    const { key } = await stubJson(`/api/eo/key?doc=${doc}`);
    report('info', await stubJson(`/api/eo/command?c=info&key=${key}`));
    report('forcesave', await stubJson(`/api/eo/command?c=forcesave&key=${key}`));
    await sleep(6000);
    report('saves after forcesave', (await stubJson('/api/state')).docs.filter((d) => d.id === doc));
    report('drop alice', await stubJson(`/api/eo/command?c=drop&key=${key}&users=alice`));
    await sleep(6000);
    for (const [name, page] of [['alice', alice], ['bob', bob]]) {
      const f = hostFrame(page);
      report(`${name} events after the drop`, f ? (await f.evaluate(() => window.__events).catch(() => null))?.map((e) => e.n) : null);
    }
    await shot(alice, 'eo-command-alice-after-drop');
    await bob.close();
    await sleep(25000);
    report('info after everyone left', await stubJson(`/api/eo/command?c=info&key=${key}`));
  } else if (scenario === 'view') {
    const reader = await open('carol', 'view');
    await typeInEditor(reader, 'CAROLEO ');
    await sleep(2000);
    await shot(reader, `eo-view-${via}`);
    await reader.close();
    await sleep(15000);
  }
} catch (e) {
  report('scenario failed', String(e).slice(0, 400));
}
report('state', await stubJson('/api/state'));
await browser.close();
