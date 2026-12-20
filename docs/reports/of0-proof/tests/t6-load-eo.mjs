// Resource use of Euro-Office with 1, 3 and 10 open documents, then more people in one document.
// The script only marks the stages in /out/stage.log; sample.sh measures the container.
import fs from 'node:fs';
import { launch, newPerson, openHost, report, sleep, stubJson } from './lib.mjs';

const via = process.env.VIA || 'B';
const settle = Number(process.env.SETTLE || 25) * 1000;
// Word documents only: spreadsheets and slides do not open in the pinned image (report 5.5).
const sources = ['doc1'];
const mark = (name) => fs.appendFileSync('/out/stage.log', `${Math.floor(Date.now() / 1000)} ${name}\n`);
fs.writeFileSync('/out/stage.log', '');

const browser = await launch();
const pages = [];

function hostFrame(page) {
  return page.frames().find((f) => f !== page.mainFrame() && /_kenwerk\/eo-host/.test(f.url()));
}

async function ready(page, timeout = 240000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    const f = hostFrame(page);
    if (f) {
      const names = await f.evaluate(() => (window.__events || []).map((e) => e.n)).catch(() => []);
      if (names.includes('onDocumentReady')) return;
      if (names.includes('onError')) throw new Error('onError');
    }
    await sleep(1000);
  }
  throw new Error('editor not ready');
}

async function openDoc(i, user = `user${i}`, doc = `L${i}`) {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via });
  await ready(page);
  pages.push(page);
  return page;
}

async function typeInEditor(page, text) {
  const size = page.viewportSize();
  await page.mouse.click(size.width / 2, size.height / 2 - 100);
  await sleep(400);
  await page.keyboard.type(text, { delay: 40 });
}

for (let i = 1; i <= 10; i++) {
  await fetch(`http://kenwerk:8080/api/newdoc?from=${sources[(i - 1) % sources.length]}&id=L${i}`);
}
mark('idle');
await sleep(settle);
mark('idle-settled');

const first = await openDoc(1);
await sleep(settle);
mark('1doc');
await typeInEditor(first, 'The quick brown fox jumps over the lazy dog. '.repeat(8));
mark('1doc-typed');
await sleep(settle / 2);

for (let i = 2; i <= 3; i++) await openDoc(i);
await sleep(settle);
mark('3docs');

for (let i = 4; i <= 10; i++) await openDoc(i);
await sleep(settle);
mark('10docs');

for (let p = 1; p <= 5; p++) await openDoc(1, `extra${p}`, 'L1');
await sleep(settle);
mark('10docs-and-5-more-people-in-L1');
await typeInEditor(pages[0], 'MORE-TYPING '.repeat(20));
await sleep(settle / 2);
mark('typing-with-6-people');

for (const p of pages) await p.close();
await sleep(settle + 15000);
mark('all-closed');
report('state', await stubJson('/api/state'));
await browser.close();
