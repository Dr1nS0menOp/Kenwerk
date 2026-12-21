// Two people, two tokens, one document: each types a line, both see the other's cursor, saves reach the host.
import { launch, newPerson, openHost, engineFrame, waitMessage, messages, shot, report, sleep } from './lib.mjs';

const doc = process.env.DOC || 'doc1';
const via = process.env.VIA || 'C';

async function focusDocument(page) {
  const frame = engineFrame(page);
  for (const sel of ['#document-container', '#map', 'canvas']) {
    const el = frame.locator(sel).first();
    if (await el.count()) {
      const box = await el.boundingBox();
      if (box) {
        await page.mouse.click(box.x + box.width / 2, box.y + 120);
        return sel;
      }
    }
  }
  return null;
}

const browser = await launch();
const people = {};
for (const user of ['alice', 'bob']) {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via });
  people[user] = page;
}
for (const [user, page] of Object.entries(people)) {
  await waitMessage(page, 'App_LoadingStatus', 'Document_Loaded', 120000);
  console.log(user, 'loaded');
}
await sleep(2000);
report('focus', { alice: await focusDocument(people.alice) });
await people.alice.keyboard.type('ALICELINE ', { delay: 50 });
await sleep(1500);
report('focus', { bob: await focusDocument(people.bob) });
await people.bob.keyboard.press('Control+End');
await people.bob.keyboard.type('BOBLINE ', { delay: 50 });
await sleep(3000);
await shot(people.alice, `t2-${via}-alice`);
await shot(people.bob, `t2-${via}-bob`);
const views = await people.alice.evaluate(() => (window.__msgs || []).filter((m) => m.id === 'Views_List' || m.id === 'View_Added').map((m) => m.values));
report('alice sees views', views.slice(-3));
for (const [user, page] of Object.entries(people)) {
  await page.evaluate(() => window.__send({ MessageId: 'Action_Save', Values: { DontTerminateEdit: true, DontSaveIfUnmodified: false, Notify: true } }));
  await sleep(3000);
  report(`${user} messages`, (await messages(page)).slice(-6).map((m) => `${m.id} ${m.values.slice(0, 60)}`));
}
await browser.close();
