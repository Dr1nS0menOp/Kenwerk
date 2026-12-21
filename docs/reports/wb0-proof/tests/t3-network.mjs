// What leaves the editor. A whole session on the Sketch theme (open, add a note with the note
// tool, type into it, add a rectangle), on an editor with the
// policy of deploy/drawing/drawio.env and on one with the image's own. Every request that is not
// the editor's own or the host's is listed with how it ended; the network has no way out, so an
// outside request can only fail, and failing is not the same as not being tried.
import { openEditor, start, EMPTY_BOARD, save, sleep, outsideRequests } from './lib.mjs';

const results = {};
for (const mode of ['policy', 'bare']) {
  const editor = await openEditor({
    mode,
    params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en', dark: '0' },
  });
  await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
  await sleep(2500);
  const mouse = editor.page.mouse;
  await mouse.click(42, 301); // the note tool
  await mouse.click(400, 300); // on the canvas
  await sleep(800);
  await editor.page.keyboard.type('A note on the board');
  await editor.page.keyboard.press('Escape');
  await mouse.click(42, 339); // the rectangle tool
  await mouse.click(700, 300);
  await sleep(2500);
  await editor.page.screenshot({ path: `/out/t3-${mode}.png` });
  const frame = editor.editorFrame();
  results[mode] = {
    outside: outsideRequests(editor),
    violations: await editor.violations(),
    fontsLoaded: await frame.evaluate(() => [...document.fonts].map((f) => `${f.family}:${f.status}`)),
    requestCount: editor.requests.length,
    fontRequests: editor.requests.filter((r) => /font|\.woff|\.ttf/i.test(r.url) || r.type === 'font').map((r) => `${r.type} ${r.url} ${r.status}`),
    cssRequests: editor.requests.filter((r) => r.type === 'stylesheet').map((r) => `${r.url} ${r.status}`),
  };
  await editor.close();
}
save('t3-network', results);
