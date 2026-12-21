// Resource use with 1, 3 and 10 open documents, then more people in one document. The script only
// marks the stages in /out/stage.log; sample.sh measures the container.
import fs from 'node:fs';
import { launch, newPerson, openHost, report, sleep, stubJson, typeText, loaded } from './lib.mjs';

const via = process.env.VIA || 'B';
const settle = Number(process.env.SETTLE || 25) * 1000;
const sources = ['doc1', 'deck1', 'sheet1'];
const mark = (name) => fs.appendFileSync('/out/stage.log', `${Math.floor(Date.now() / 1000)} ${name}\n`);
fs.writeFileSync('/out/stage.log', '');

const browser = await launch();
const pages = [];

async function openDoc(i, user = `user${i}`, doc = `L${i}`) {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via });
  await loaded(page, 180000);
  pages.push(page);
  return page;
}

for (let i = 1; i <= 10; i++) {
  await fetch(`http://kenwerk:8080/api/newdoc?from=${sources[(i - 1) % 3]}&id=L${i}`);
}
mark('idle');
await sleep(settle);
mark('idle-settled');

const first = await openDoc(1);
await sleep(settle);
mark('1doc');
await typeText(first, 'The quick brown fox jumps over the lazy dog. '.repeat(8));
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
await typeText(pages[0], 'MORE-TYPING '.repeat(20));
await sleep(settle / 2);
mark('typing-with-6-people');

for (const p of pages) await p.close();
await sleep(settle + 15000);
mark('all-closed');
report('state', await stubJson('/api/state'));
await browser.close();
