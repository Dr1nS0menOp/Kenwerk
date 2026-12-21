// One person keeps one document open for HOLD seconds, so the engine's lock refresh can be seen.
import { launch, newPerson, openHost, report, sleep, stubJson, loaded } from './lib.mjs';

const doc = process.env.DOC || 'doc1';
const holdSeconds = Number(process.env.HOLD || 70);
const browser = await launch();
try {
  const ctx = await newPerson(browser, 'alice');
  const page = await openHost(ctx, { doc, user: 'alice', via: process.env.VIA || 'B' });
  await loaded(page, 150000);
  await sleep(holdSeconds * 1000);
  await page.close();
  await sleep(12000);
  report('held', { doc, holdSeconds, docs: (await stubJson('/api/state')).docs.filter((d) => d.id === doc) });
} catch (e) {
  report('hold failed', String(e).slice(0, 300));
}
await browser.close();
