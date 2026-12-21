// Hand-drawn one click away: select a clean rectangle and find the control in the Format panel.
import { openEditor, start, EMPTY_BOARD, save, sleep, outsideRequests } from './lib.mjs';

const editor = await openEditor({
  mode: 'policy',
  params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
});
await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
await sleep(2500);
const mouse = editor.page.mouse;
await mouse.click(42, 339); // rectangle tool
await mouse.click(500, 300);
await sleep(600);
await editor.page.keyboard.press('Escape');
await editor.page.keyboard.press('Control+a');
await sleep(500);
await editor.page.screenshot({ path: '/out/t5-selected.png' });
const frame = editor.editorFrame();
// Style tab of the format panel.
await frame.getByText('Style', { exact: true }).first().click();
await sleep(700);
await editor.page.screenshot({ path: '/out/t5-style-tab.png' });
const controls = await frame.evaluate(() =>
  [...document.querySelectorAll('.geFormatContainer *')]
    .filter((e) => e.children.length === 0 && e.textContent.trim())
    .map((e) => `${e.tagName}:${e.textContent.trim()}`)
    .slice(0, 80),
);
const before = (await editor.events('autosave')).length;
await frame.getByText('Effects', { exact: true }).first().click();
await sleep(500);
await frame.getByText('Sketch', { exact: true }).first().click();
await sleep(3500);
await editor.page.screenshot({ path: '/out/t5-after-sketch.png' });
const saves = await editor.events('autosave');
const styleOf = (e) => [...e.message.xml.matchAll(/ style="([^"]*)"/g)].map((m) => m[1]);
save('t5-handdrawn', {
  controls: controls.filter((c) => /Sketch|Rounded|Glass|Shadow/.test(c)),
  outsideRequestsWithHandDrawn: outsideRequests(editor),
  autosavesBefore: before,
  autosavesAfter: saves.length,
  styleAfter: saves.length ? styleOf(saves[saves.length - 1]) : null,
});
await editor.close();
