// A first look at the keyboard (WCAG 2.2: 2.1.1 Keyboard, 2.5.7 Dragging Movements) in the Sketch
// theme: which drawing actions work without a mouse drag, and whether Tab can leave the frame.
import { openEditor, start, EMPTY_BOARD, save, sleep } from './lib.mjs';

const results = {};
const editor = await openEditor({
  mode: 'policy',
  params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
});
await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
await sleep(2500);
const frame = editor.editorFrame();
const kb = editor.page.keyboard;
const cellsNow = async () => {
  const saves = await editor.events('autosave');
  if (!saves.length) return [];
  return [...saves[saves.length - 1].message.xml.matchAll(/<mxCell id="([^"]+)"([^>]*)>/g)]
    .filter((m) => !['0', '1'].includes(m[1]))
    .map((m) => (/edge="1"/.test(m[2]) ? 'edge' : /shape=note/.test(m[2]) ? 'note' : /ellipse/.test(m[2]) ? 'ellipse' : 'shape'));
};
async function tryKeys(name, act) {
  const before = (await cellsNow()).length;
  await act();
  await sleep(1500);
  const after = await cellsNow();
  results[name] = { cellsBefore: before, cellsAfter: after.length, newest: after.slice(-2) };
}

await editor.page.mouse.click(700, 700); // empty canvas: focus
// Shortcuts that add shapes, as printed under the tools of the toolbar.
await tryKeys('keyD_rectangle', () => kb.press('d'));
await tryKeys('keyS_note', () => kb.press('s'));
await tryKeys('keyF_ellipse', () => kb.press('f'));
// Shapes can be moved, edited and connected without a drag.
await tryKeys('altShiftArrow_cloneConnected', async () => {
  await kb.press('Escape');
  await kb.press('Control+a');
  await kb.press('Escape');
  await kb.press('Tab'); // selects a cell
  await kb.press('Alt+Shift+ArrowRight');
});
await tryKeys('f2_editLabel_then_type', async () => {
  await kb.press('F2');
  await kb.type('typed by keyboard');
  await kb.press('Control+Enter');
});
results.labelTypedSaved = (await editor.events('autosave')).some((e) => e.message.xml.includes('typed by keyboard'));

// Tab order and a possible trap: where does focus go over 60 presses of Tab from the top?
await editor.page.keyboard.press('Escape');
await frame.evaluate(() => document.activeElement?.blur());
await editor.page.evaluate(() => document.getElementById('editor').blur());
const stops = [];
for (let i = 0; i < 60; i++) {
  await kb.press('Tab');
  stops.push(
    await editor.page.evaluate(() => {
      const top = document.activeElement;
      return top?.tagName === 'IFRAME' ? 'IFRAME' : `HOST:${top?.tagName}`;
    }),
  );
}
const inside = await frame.evaluate(() => {
  const a = document.activeElement;
  return `${a?.tagName}:${(a?.title || a?.getAttribute('aria-label') || a?.textContent || '').trim().slice(0, 30)}`;
});
results.tabbing = {
  hostFocusAfterEachTab: [...new Set(stops)],
  everLeftTheFrame: stops.some((s) => s.startsWith('HOST:') && s !== 'HOST:BODY'),
  activeInsideAfter60: inside,
};
// Which controls take focus at all?
results.focusableCount = await frame.evaluate(() => document.querySelectorAll('button, a[href], input, select, textarea, [tabindex]:not([tabindex="-1"])').length);
await editor.page.screenshot({ path: '/out/t14-keyboard.png' });
save('t14-keyboard', results);
await editor.close();
