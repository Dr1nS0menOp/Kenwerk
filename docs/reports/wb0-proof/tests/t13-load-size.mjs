// A reader's cold load (time and bytes), and the size of boards as draw.io saves them.
import { gzipSync } from 'node:zlib';
import { openEditor, start, EMPTY_BOARD, save, sleep, pngSize, originOf } from './lib.mjs';

const results = {};
const READER = { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' };

const note = (id, i) =>
  `<mxCell id="n${id}" value="Idea ${i}: a sentence of about forty characters" style="shape=note;whiteSpace=wrap;html=1;backgroundOutline=1;fontColor=#000000;darkOpacity=0.05;fillColor=#FFF9B2;strokeColor=none;fillStyle=solid;direction=west;gradientDirection=north;gradientColor=#FFF2A1;shadow=1;size=20;autosizeText=1;fontFamily=Architects Daughter;fontSource=https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter;" vertex="1" parent="1"><mxGeometry x="${(i % 20) * 180}" y="${Math.floor(i / 20) * 180}" width="160" height="160" as="geometry"/></mxCell>`;
const edge = (id, from, to) =>
  `<mxCell id="e${id}" style="edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;" edge="1" parent="1" source="n${from}" target="n${to}"><mxGeometry relative="1" as="geometry"/></mxCell>`;
const board = (notes, edges) => {
  const cells = [];
  for (let i = 0; i < notes; i++) cells.push(note(i, i));
  for (let i = 0; i < edges; i++) cells.push(edge(i, i, (i + 1) % notes));
  return `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>${cells.join('')}</root></mxGraphModel>`;
};

async function measure(editor) {
  await start(editor, { config: {}, load: { xml: board(40, 20), readOnly: 1, title: 'Board' } });
  const loadEvent = await editor.waitEvent('load', { timeout: 60_000 });
  await sleep(1500);
  const log = await editor.log();
  const at = (name) => log.find((e) => e.message?.event === name)?.at ?? null;
  const own = editor.requests.filter((r) => originOf(r.url) === editor.origin);
  return {
    initMs: at('init'),
    boardShownMs: loadEvent[0].at,
    requests: own.length,
    transferredKiB: Math.round(own.reduce((sum, r) => sum + r.bytes, 0) / 1024),
    byType: Object.fromEntries(
      [...new Set(own.map((r) => r.type))].map((t) => [t, Math.round(own.filter((r) => r.type === t).reduce((s, r) => s + r.bytes, 0) / 1024)]),
    ),
  };
}

// Cold load of the reader's frame: from the page's start to `init` and to the board shown.
results.coldLoad = {};
for (const [name, throttle] of [['unthrottled', false], ['about50Mbit20ms', true]]) {
  const runs = [];
  for (let i = 0; i < 3; i++) {
    const editor = await openEditor({ mode: 'policy', params: READER, cold: true, throttle });
    runs.push(await measure(editor));
    await editor.close();
  }
  results.coldLoad[name] = runs;
}

// Warm: the same context, a second frame, cache on.
{
  const editor = await openEditor({ mode: 'policy', params: READER });
  await start(editor, { config: {}, load: { xml: board(40, 20), readOnly: 1, title: 'Board' } });
  await editor.waitEvent('load');
  await sleep(1000);
  const reload = await editor.context.newPage();
  const requestsBefore = editor.requests.length;
  await reload.goto(editor.page.url());
  await reload.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));
  await sleep(500);
  results.warmSecondFrame = { newRequests: editor.requests.length - requestsBefore };
  await editor.close();
}

// Size of boards as draw.io saves them (an autosave after one more note), and how they compress.
results.boardSizes = [];
for (const [notes, edges] of [[10, 5], [50, 30], [150, 100], [500, 300], [1500, 900]]) {
  const editor = await openEditor({ mode: 'policy', params: READER });
  await start(editor, { config: {}, load: { xml: board(notes, edges), autosave: 1, title: 'Board' } });
  await sleep(3000);
  await editor.page.mouse.click(42, 339);
  await editor.page.mouse.click(1100, 760);
  await sleep(2500);
  const saves = await editor.events('autosave');
  // The picture of the same board against the limits of spec 128 (4,096 x 4,096 px, 8 MiB).
  const picture = {};
  for (const [label, extra] of [['default', {}], ['widthOption4096', { width: 4096 }], ['scaleHalf', { scale: 0.5 }]]) {
    const seen = (await editor.events('export')).length;
    const t0 = await editor.page.evaluate(() => Math.round(performance.now() - window.__t0));
    await editor.send({ action: 'export', format: 'png', ...extra });
    try {
      const got = await editor.waitEvent('export', { count: seen + 1, timeout: 60_000 });
      const data = got[got.length - 1].message.data;
      const bytes = Buffer.from(String(data).split(',')[1] ?? '', 'base64');
      picture[label] = { ms: got[got.length - 1].at - t0, pngKiB: Math.round(bytes.length / 1024), ...(bytes.length > 24 ? pngSize(bytes) : {}) };
    } catch (e) {
      picture[label] = { error: String(e.message).slice(0, 80) };
    }
  }
  if (saves.length) {
    const xml = saves[saves.length - 1].message.xml;
    results.boardSizes.push({
      picture,
      notes,
      edges,
      cells: notes + edges + 1,
      xmlKiB: +(xml.length / 1024).toFixed(1),
      bytesPerCell: Math.round(xml.length / (notes + edges + 1)),
      gzipKiB: +(gzipSync(xml).length / 1024).toFixed(1),
    });
  } else {
    results.boardSizes.push({ notes, edges, error: 'no autosave' });
  }
  await editor.close();
}

// Exit: with unsaved changes draw.io asks; after `status` with modified false it should not.
{
  const editor = await openEditor({ mode: 'policy', params: READER });
  await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
  await sleep(2000);
  await editor.page.mouse.click(42, 339);
  await editor.page.mouse.click(500, 300);
  await sleep(800);
  await editor.send({ action: 'status', message: 'Saved', modified: false });
  await sleep(500);
  await editor.page.mouse.click(45, 40);
  await sleep(400);
  await editor.editorFrame().locator('.mxPopupMenu tr', { hasText: /^\s*Exit\s*$/ }).first().click();
  await sleep(1500);
  results.exitAfterStatusSaved = {
    exitEvents: (await editor.events('exit')).map((e) => e.message),
    discardDialogShown: await editor.editorFrame().evaluate(() => document.body.innerText.includes('All changes will be lost')),
  };
  await editor.close();
}
save('t13-load-size', results);
