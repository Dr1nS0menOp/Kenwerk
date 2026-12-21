// Opens one document in the engine's frame, types a line, saves, and probes the frame.
import { launch, newPerson, openHost, engineFrame, waitMessage, messages, shot, probeFrame, report, sleep } from './lib.mjs';

const doc = process.env.DOC || 'doc1';
const via = process.env.VIA || 'C';
const text = process.env.TEXT || 'alice-was-here';

const browser = await launch();
const ctx = await newPerson(browser, 'alice');
const page = await openHost(ctx, { doc, user: 'alice', via });
let loaded = true;
try {
  await waitMessage(page, 'App_LoadingStatus', 'Document_Loaded', 90000);
} catch {
  loaded = false;
}
await sleep(2000);
const frame = engineFrame(page);
report('loaded', { loaded, frameUrl: frame ? frame.url().replace(/access_token=[^&]+/, 'access_token=<x>').slice(0, 200) : null });
await shot(page, `t1-${doc}-${via}`);
if (frame) report('probe', await probeFrame(frame));
if (loaded && process.env.TYPE !== '0') {
  await page.mouse.click(700, 400);
  await sleep(500);
  await page.keyboard.type(text, { delay: 40 });
  await sleep(1500);
  await page.evaluate(() => window.__send({ MessageId: 'Action_Save', Values: { DontTerminateEdit: true, DontSaveIfUnmodified: false, Notify: true } }));
  await sleep(4000);
  await shot(page, `t1-${doc}-${via}-typed`);
}
report('messages', (await messages(page)).map((m) => `${m.id} ${m.values.slice(0, 80)} fromFrame=${m.fromFrame} origin=${m.origin}`));
report('problems', page.problems.slice(0, 40));
await browser.close();
