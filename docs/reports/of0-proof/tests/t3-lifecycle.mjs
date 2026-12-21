// One scenario of a document's life, chosen by SCENARIO. The host stub's log is the oracle.
import { launch, newPerson, openHost, engineFrame, messages, shot, report, sleep, stubJson, typeText, saveNow, loaded, BASE } from './lib.mjs';

const scenario = process.env.SCENARIO;
const via = process.env.VIA || 'B';
const doc = process.env.DOC || 'doc1';
const browser = await launch();

async function person(user, opts = {}) {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via, ...opts });
  await loaded(page);
  await sleep(1500);
  return page;
}

async function menuLabels(page) {
  const frame = engineFrame(page);
  await frame.getByText('File', { exact: true }).first().click().catch(() => {});
  await sleep(1200);
  const labels = await frame.evaluate(() => [...document.querySelectorAll('button, .menu-entry, [role=menuitem], .unotoolbutton, .ui-content label, .unolabel')]
    .filter((e) => e.offsetParent !== null)
    .map((e) => (e.innerText || e.getAttribute('aria-label') || e.title || '').trim())
    .filter((t) => /print|download|export|save as|copy|share/i.test(t)));
  return [...new Set(labels)];
}

if (scenario === 'autosave') {
  // Bob types and nobody presses Save: which token does the engine use for the autosave, and when?
  const alice = await person('alice');
  const bob = await person('bob');
  await typeText(bob, 'BOB-AUTOSAVE ');
  const t0 = Date.now();
  report('typed at', new Date().toISOString());
  await sleep(50000);
  report('after 50 s idle', { seconds: (Date.now() - t0) / 1000 });
  void alice;
} else if (scenario === 'exit') {
  // Alice types, Bob joins; both leave. When do PutFile and Unlock come, and for whom?
  const alice = await person('alice');
  const bob = await person('bob');
  await typeText(alice, 'ALICE-BEFORE-EXIT ');
  await sleep(2000);
  report('alice leaves', new Date().toISOString());
  await alice.close();
  await sleep(8000);
  await typeText(bob, 'BOB-LAST ');
  await sleep(1500);
  report('bob leaves', new Date().toISOString());
  await bob.close();
  await sleep(25000);
} else if (scenario === 'conflict') {
  const alice = await person('alice');
  await typeText(alice, 'ALICE-CONFLICT ');
  await sleep(1000);
  report('external edit', await stubJson(`/api/external-edit?doc=${doc}`));
  await saveNow(alice);
  await sleep(6000);
  await shot(alice, 'conflict-alice');
  report('alice messages after conflicting save', (await messages(alice)).slice(-8).map((m) => `${m.id} ${m.values.slice(0, 160)}`));
  const text = await engineFrame(alice).evaluate(() => document.body.innerText.slice(0, 400));
  report('visible text', text);
} else if (scenario === 'view') {
  const flags = process.env.FLAGS || '';
  const reader = await person('carol', { perm: 'view', flags });
  await typeText(reader, 'CAROL-TRIES-TO-WRITE ');
  await sleep(1500);
  await saveNow(reader);
  await sleep(4000);
  await shot(reader, `view-${flags || 'plain'}`);
  const views = await reader.evaluate(() => (window.__msgs || []).filter((m) => m.id === 'Views_List').map((m) => m.values).slice(-1));
  report('views list', views);
  report('modified status', (await messages(reader)).filter((m) => m.id === 'Doc_ModifiedStatus').map((m) => m.values));
  report('file menu', await menuLabels(reader));
} else if (scenario === 'menu') {
  const flags = process.env.FLAGS || '';
  const p = await person('alice', { flags });
  report(`file menu with flags [${flags}]`, await menuLabels(p));
  await shot(p, `menu-${flags || 'none'}`);
} else if (scenario === 'revoke') {
  const alice = await person('alice');
  const bob = await person('bob');
  await typeText(alice, 'BEFORE-REVOKE ');
  await sleep(1000);
  report('revoked tokens', await stubJson(`/api/revoke?doc=${doc}`));
  await typeText(bob, 'AFTER-REVOKE ');
  await sleep(1000);
  await saveNow(bob);
  await sleep(8000);
  await shot(bob, 'revoke-bob');
  report('bob messages', (await messages(bob)).slice(-8).map((m) => `${m.id} ${m.values.slice(0, 160)}`));
  report('visible text', await engineFrame(bob).evaluate(() => document.body.innerText.slice(0, 300)));
}
report('state', await stubJson('/api/state'));
await browser.close();
void BASE;
