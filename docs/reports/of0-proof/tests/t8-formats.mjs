// Opens a slide deck and a spreadsheet, types into each, saves, so the saved files can be read back.
import { launch, newPerson, openHost, shot, report, sleep, loaded, saveNow, engineFrame } from './lib.mjs';

const via = process.env.VIA || 'B';
const browser = await launch();

async function open(doc, user) {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via });
  await loaded(page, 150000);
  await sleep(3000);
  return page;
}

// Spreadsheet: type a value in the selected cell and move on.
const sheet = await open('sheet1', 'alice');
await shot(sheet, `fmt-sheet-${via}-open`);
await sheet.mouse.click(300, 330);
await sleep(500);
await sheet.keyboard.type('SHEETWORD', { delay: 40 });
await sheet.keyboard.press('Enter');
await sleep(1500);
await shot(sheet, `fmt-sheet-${via}-typed`);
await saveNow(sheet);
await sleep(3000);

// Slides: double-click the title placeholder, type.
const deck = await open('deck1', 'alice');
await shot(deck, `fmt-deck-${via}-open`);
const text = await engineFrame(deck).evaluate(() => document.body.innerText.slice(0, 200));
report('deck visible text', text);
await deck.mouse.dblclick(Number(process.env.X || 700), Number(process.env.Y || 330));
await sleep(800);
await deck.keyboard.type('SLIDEWORD', { delay: 40 });
await sleep(1500);
await shot(deck, `fmt-deck-${via}-typed`);
await saveNow(deck);
await sleep(3000);
report('deck problems', deck.problems.slice(0, 6));
report('sheet problems', sheet.problems.slice(0, 6));
await browser.close();
