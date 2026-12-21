// What `configure` can change: the font written on new shapes, and whether its `css` can hide
// parts of the editor (the file menu cannot be switched off by a documented setting).
import { openEditor, start, EMPTY_BOARD, save, sleep } from './lib.mjs';

const results = {};
const FONT_SOURCE = 'fontSource=https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter;';

async function newShapeStyle(config) {
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', libs: 'general', configure: '1', lang: 'en' },
  });
  await start(editor, { config, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' } });
  await sleep(2500);
  await editor.page.mouse.click(42, 339);
  await editor.page.mouse.click(500, 300);
  await sleep(2500);
  const saves = await editor.events('autosave');
  const style = saves.length ? saves[saves.length - 1].message.xml.match(/ style="([^"]*)"/)?.[1] ?? null : null;
  const menuButtonVisible = await editor.editorFrame().evaluate(() => {
    const e = document.querySelector('.geSketchMainMenu');
    return !!e && e.offsetParent !== null;
  });
  await editor.close();
  return { style, hasGoogleFontSource: style ? style.includes(FONT_SOURCE) : null, menuButtonVisible };
}

results.none = await newShapeStyle({});
results.defaultVertexStyleHelvetica = await newShapeStyle({ defaultVertexStyle: { fontFamily: 'Helvetica' } });
results.defaultVertexStyleEmptyFontSource = await newShapeStyle({ defaultVertexStyle: { fontSource: '' } });
results.cssHidesMainMenu = await newShapeStyle({ css: '.geSketchMainMenu { display: none !important; }' });
save('t15-configure', results);
