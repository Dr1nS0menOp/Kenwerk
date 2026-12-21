// Pictures dropped on a board: do they stay inside the drawing, in what form, does draw.io offer
// to shrink large ones (and what do both answers give), and how big does the saved board get
// against the 5 MiB board and 2 MiB picture limits of spec 128.
import { openEditor, start, EMPTY_BOARD, save, sleep, makePng, pngSize } from './lib.mjs';

const MIB = 1024 * 1024;
const cases = [
  { name: 'png-flat-small', bytes: makePng(128, 128), type: 'image/png', file: 'small.png' },
  { name: 'png-noise-300k', bytes: makePng(320, 320, { noise: true }), type: 'image/png', file: 'n300k.png' },
  { name: 'png-noise-1_5M', bytes: makePng(700, 700, { noise: true }), type: 'image/png', file: 'n1500k.png' },
  { name: 'png-noise-3M', bytes: makePng(1000, 1000, { noise: true }), type: 'image/png', file: 'n3m.png' },
  { name: 'png-noise-6M', bytes: makePng(1450, 1450, { noise: true }), type: 'image/png', file: 'n6m.png' },
  { name: 'png-flat-large-dimensions', bytes: makePng(3000, 2000), type: 'image/png', file: 'flat3000.png' },
  {
    name: 'svg-with-script',
    bytes: Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60"><script>window.top.x=1</script><rect width="100" height="60" fill="red" onload="alert(1)"/></svg>'),
    type: 'image/svg+xml',
    file: 'hostile.svg',
  },
];

const RESIZE_QUESTION = 'resize large images';

async function drop(frame, c) {
  await frame.evaluate(
    async ({ b64, type, file }) => {
      const bin = Uint8Array.from(atob(b64), (ch) => ch.charCodeAt(0));
      const dt = new DataTransfer();
      dt.items.add(new File([bin], file, { type }));
      const target = document.querySelector('.geDiagramContainer');
      for (const name of ['dragenter', 'dragover', 'drop']) {
        target.dispatchEvent(new DragEvent(name, { bubbles: true, cancelable: true, dataTransfer: dt, clientX: 500, clientY: 300 }));
      }
    },
    { b64: c.bytes.toString('base64'), type: c.type, file: c.file },
  );
}

async function run(c, answer, config = {}) {
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
  });
  await start(editor, { config, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
  await sleep(2500);
  const frame = editor.editorFrame();
  await drop(frame, c);
  await sleep(2500);
  const asked = await frame.evaluate((q) => document.body.innerText.toLowerCase().includes(q), RESIZE_QUESTION);
  if (asked) {
    await frame.getByRole('button', { name: answer, exact: true }).click();
    await sleep(3500);
  }
  await sleep(asked ? 4000 : 0);
  const saves = await editor.events('autosave');
  if (!saves.length) await editor.page.screenshot({ path: `/out/t9-refused-${c.name}-${answer.replace(' ', '')}.png` });
  const entry = { fileBytes: c.bytes.length, askedToResize: asked, answered: asked ? answer : null, autosaves: saves.length };
  entry.editorLimits = await frame.evaluate(() => ({
    maxImageBytes: window.EditorUi?.prototype.maxImageBytes ?? null,
    maxImageSize: window.EditorUi?.prototype.maxImageSize ?? null,
  }));
  // A refusal shows as words in the editor. Keep any line that talks about a size or a limit.
  entry.console = editor.consoleLines.filter((l) => !/Failed to load resource|Download the React/.test(l)).slice(0, 5);
  entry.sizeWords = await frame.evaluate(() =>
    document.body.innerText.split('\n').filter((l) => /too large|maximum|limit|exceed|MB|KB|bytes/i.test(l)).slice(0, 5),
  );
  if (saves.length) {
    const xml = saves[saves.length - 1].message.xml;
    const value = xml.match(/image=(data:[^;"]*)/)?.[1] ?? '';
    const comma = value.indexOf(',');
    entry.imageStyleForm = value.slice(0, comma + 1);
    entry.autosaveXmlBytes = xml.length;
    entry.xmlMiB = +(xml.length / MIB).toFixed(2);
    entry.imageDecodedBytes = Math.round(((value.length - comma - 1) * 3) / 4);
    entry.overBoardLimit = xml.length > 5 * MIB;
    entry.overPictureLimit = entry.imageDecodedBytes > 2 * MIB;
    if (value.startsWith('data:image/png')) {
      const png = Buffer.from(value.slice(comma + 1), 'base64');
      entry.storedPngSize = pngSize(png);
    }
    entry.hasScript = /<script|onload=/.test(Buffer.from(value.slice(comma + 1), 'base64').toString('latin1'));
    const geometry = xml.match(/<mxGeometry[^>]*width="([\d.]+)"[^>]*height="([\d.]+)"/);
    entry.cellSize = geometry ? { width: +geometry[1], height: +geometry[2] } : null;
  }
  await editor.close();
  return entry;
}

const results = {};
const only = process.env.ONLY?.split(',');
for (const c of cases.filter((x) => !only || only.includes(x.name))) {
  results[c.name] = { actualSize: await run(c, 'Actual Size'), resize: await run(c, 'Resize') };
}

// The editor's own limit on a picture (the length of its data address) can be set by `configure`.
// 2 MiB of picture is 2,796,203 characters of base64: the limit spec 128 wants, kept in the editor.
const TWO_MIB_AS_BASE64 = Math.ceil((2 * MIB * 4) / 3);
const configured = [
  { name: 'png-noise-1_9M', bytes: makePng(800, 800, { noise: true }), type: 'image/png', file: 'n1900k.png' },
  { name: 'png-noise-2_3M', bytes: makePng(880, 880, { noise: true }), type: 'image/png', file: 'n2300k.png' },
  cases.find((x) => x.name === 'png-noise-3M'),
];
results.withMaxImageBytes = { configured: { maxImageBytes: TWO_MIB_AS_BASE64 } };
for (const c of configured.filter((x) => !only || only.includes('configured'))) {
  results.withMaxImageBytes[c.name] = await run(c, 'Actual Size', { maxImageBytes: TWO_MIB_AS_BASE64 });
}
save('t9-images', results);
