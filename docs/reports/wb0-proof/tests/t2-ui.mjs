// Look at the Sketch theme's own toolbar: the note tool, the shapes popup, the "+" for more shapes.
import { openEditor, start, EMPTY_BOARD, save, sleep } from './lib.mjs';

const editor = await openEditor({
  mode: 'policy',
  params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
});
await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
await sleep(3000);
const mouse = editor.page.mouse;
// The note tool, then a click on the canvas.
await mouse.click(42, 301);
await sleep(500);
await mouse.click(400, 300);
await sleep(2500);
await editor.page.screenshot({ path: '/out/t2-after-note.png' });
// The shapes popup.
await mouse.click(42, 492);
await sleep(1500);
await editor.page.screenshot({ path: '/out/t2-shapes.png' });
await editor.page.keyboard.press('Escape');
await mouse.click(42, 530);
await sleep(1500);
await editor.page.screenshot({ path: '/out/t2-plus.png' });
const frame = editor.editorFrame();
save('t2-ui', {
  events: (await editor.log()).map((e) => ({ at: e.at, event: e.message?.event, xml: e.message?.xml?.slice(0, 900) })),
  html: (await frame.evaluate(() => document.body.innerHTML)).length,
});
await editor.close();
