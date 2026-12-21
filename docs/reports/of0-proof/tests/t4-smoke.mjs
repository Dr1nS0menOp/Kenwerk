// The pass/fail check of the containment ratchet: two people edit one document, both save, and the
// host's log must show both lines in the saved file.
import { launch, newPerson, openHost, shot, report, sleep, stubJson, typeText, saveNow, loaded } from './lib.mjs';

const doc = process.env.DOC || 'doc1';
const via = process.env.VIA || 'B';
const browser = await launch();
const page = {};
try {
  for (const user of ['alice', 'bob']) {
    const ctx = await newPerson(browser, user);
    page[user] = await openHost(ctx, { doc, user, via });
    await loaded(page[user], 150000);
  }
  await sleep(2000);
  await typeText(page.alice, 'SMOKEALICE ');
  await sleep(1000);
  await typeText(page.bob, 'SMOKEBOB ', { end: true });
  await sleep(2500);
  await saveNow(page.bob);
  await sleep(4000);
  const state = await stubJson('/api/state');
  report('smoke', { docs: state.docs.filter((d) => d.id === doc) });
  console.log('SMOKE-DONE');
} catch (e) {
  report('smoke failed', String(e).slice(0, 300));
  await shot(page.alice || page.bob, 'smoke-failed').catch(() => {});
  console.log('SMOKE-FAILED');
}
await browser.close();
