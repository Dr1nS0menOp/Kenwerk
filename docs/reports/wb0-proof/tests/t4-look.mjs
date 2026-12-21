// The look: clean shapes by default (sketch=0) and the hand-drawn style one click away.
// Also what the new shapes get as a style with sketch=1 (the theme's own default), rough, dark, lang.
import { openEditor, start, EMPTY_BOARD, save, sleep } from './lib.mjs';

const lastXml = async (editor) => {
  const saves = await editor.events('autosave');
  return saves.length ? saves[saves.length - 1].message.xml : null;
};
const styles = (xml) => [...(xml ?? '').matchAll(/ style="([^"]*)"/g)].map((m) => m[1]);

async function run(label, params) {
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', libs: 'general;flowchart;basic', configure: '1', lang: 'en', ...params },
  });
  await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
  await sleep(2500);
  const mouse = editor.page.mouse;
  await mouse.click(42, 339); // rectangle tool
  await mouse.click(500, 300);
  await sleep(300);
  await editor.page.keyboard.press('Escape');
  await mouse.click(42, 301); // note tool
  await mouse.click(300, 450);
  await sleep(3500);
  const out = { params, newStyles: styles(await lastXml(editor)), theme: await editor.editorFrame().evaluate(() => window.Editor?.currentTheme) };
  await editor.page.screenshot({ path: `/out/t4-${label}.png` });
  return { editor, out };
}

const results = {};
{
  const { editor, out } = await run('clean', { sketch: '0' });
  results.clean = out;
  // The rectangle is selected after a click on it: look at the Style tab for the way to hand-drawn.
  await editor.page.mouse.click(500, 300);
  await sleep(800);
  await editor.page.screenshot({ path: '/out/t4-clean-selected.png' });
  const frame = editor.editorFrame();
  results.clean.sketchControls = await frame.evaluate(() =>
    [...document.querySelectorAll('label, button, a, div')]
      .filter((e) => e.children.length === 0 && /sketch|hand|rough|comic/i.test(e.textContent))
      .map((e) => `${e.tagName}:${e.textContent.trim()}`)
      .slice(0, 20),
  );
  await editor.close();
}
for (const [label, params] of [['sketch1', { sketch: '1' }], ['default', {}], ['rough', { sketch: '0', rough: '1' }], ['dark', { sketch: '0', dark: '1' }], ['nl', { sketch: '0', lang: 'nl' }]]) {
  const { editor, out } = await run(label, params);
  results[label] = out;
  await editor.close();
}
save('t4-look', results);
