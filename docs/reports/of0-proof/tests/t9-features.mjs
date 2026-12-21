// What the File menu offers under each CheckFileInfo flag, and which relayed paths an export needs.
import { launch, newPerson, openHost, shot, report, sleep, loaded, engineFrame } from './lib.mjs';

const via = process.env.VIA || 'B';
const flags = process.env.FLAGS || '';
const doc = process.env.DOC || 'doc1';
const browser = await launch();
const ctx = await newPerson(browser, 'alice');
const page = await openHost(ctx, { doc, user: 'alice', via, flags });
await loaded(page, 150000);
await sleep(3000);
const frame = engineFrame(page);

async function visibleLabels() {
  return frame.evaluate(() => [...document.querySelectorAll('*')]
    .filter((e) => e.children.length === 0 && e.offsetParent !== null && (e.innerText || '').trim().length > 0 && (e.innerText || '').trim().length < 50)
    .map((e) => e.innerText.trim()));
}

await frame.getByText('File', { exact: true }).first().click();
await sleep(1500);
const labels = [...new Set(await visibleLabels())];
report(`File tab labels with flags [${flags}]`, labels.filter((t) => /print|download|export|save|copy|pdf|share|properties|rename|print/i.test(t)));
await shot(page, `features-${flags || 'none'}-file`);

if (process.env.EXPORT === '1') {
  const downloadPromise = page.waitForEvent('download', { timeout: 60000 }).catch((e) => e);
  try {
    await frame.getByText('Download', { exact: true }).first().click({ timeout: 5000 });
    await sleep(800);
    report('after Download', [...new Set(await visibleLabels())].filter((t) => /pdf|odt|docx|epub|txt|html|document/i.test(t)));
    await frame.getByText('PDF Document', { exact: false }).first().click({ timeout: 5000 });
    await sleep(1500);
    // an export dialog may ask for options
    await frame.getByRole('button', { name: /^(Export|OK)$/ }).first().click({ timeout: 3000 }).catch(() => {});
  } catch (e) {
    report('export click failed', String(e).slice(0, 200));
  }
  const dl = await downloadPromise;
  report('download', dl instanceof Error ? String(dl).slice(0, 200) : { name: dl.suggestedFilename() });
  await shot(page, 'features-export');
}
if (process.env.COPY === '1') {
  await ctx.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: process.env.BASE || 'http://localhost:8080' }).catch(() => {});
  await page.keyboard.press('Escape');
  await page.mouse.click(700, 330);
  await page.keyboard.type('COPYME', { delay: 40 });
  await page.keyboard.press('Control+A');
  await page.keyboard.press('Control+C');
  await sleep(1500);
  const clip = await page.evaluate(() => navigator.clipboard.readText().catch((e) => `ERR ${e.name}`));
  report(`clipboard after Ctrl+C with flags [${flags}]`, clip);
  await shot(page, `features-copy-${flags || 'none'}`);
}
await browser.close();
