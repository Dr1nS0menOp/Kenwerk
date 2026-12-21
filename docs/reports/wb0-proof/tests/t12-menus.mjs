// What `libs` and `configure` do to the shape libraries and the menus, what the File menu still
// offers inside a frame without popups, the Exit event, the sketch font without its fontSource,
// and any request that ends in an error status.
import { openEditor, start, EMPTY_BOARD, save, sleep } from './lib.mjs';

const results = {};
const visibleTitles = (frame) =>
  frame.evaluate(() =>
    [...document.querySelectorAll('.geSidebar .geTitle, .geSidebarContainer .geTitle')]
      .filter((e) => e.offsetParent !== null)
      .map((e) => e.textContent.trim())
      .filter(Boolean),
  );

async function open(params, config = {}, load = {}) {
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', configure: '1', lang: 'en', ...params },
  });
  await start(editor, { config, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board', ...load } });
  await sleep(2500);
  return editor;
}

// 1. libs and the shapes sidebar (Ctrl+Shift+K).
for (const [name, params, config] of [
  ['libsGeneralFlowchartBasic', { libs: 'general;flowchart;basic' }, {}],
  ['libsGeneralOnly', { libs: 'general' }, {}],
  ['noLibs', {}, {}],
  ['configEnabledLibraries', { libs: 'general;flowchart;basic' }, { enabledLibraries: ['general', 'flowchart', 'basic'], defaultLibraries: 'general;flowchart' }],
]) {
  const editor = await open(params, config);
  await editor.page.mouse.click(700, 700);
  await editor.page.keyboard.press('Control+Shift+k');
  await sleep(1500);
  const titles = await visibleTitles(editor.editorFrame());
  results[name] = { visibleSidebarTitles: titles.slice(0, 30), count: titles.length };
  await editor.page.screenshot({ path: `/out/t12-${name}.png` });
  await editor.close();
}

// 2. The menus, and what File offers.
{
  const editor = await open({ libs: 'general;flowchart;basic' });
  const frame = editor.editorFrame();
  const rows = () =>
    frame.evaluate(() =>
      [...new Set([...document.querySelectorAll('.mxPopupMenu tr')].map((e) => e.textContent.trim().replace(/\s+/g, ' ')).filter((t) => t && t.length < 60))],
    );
  await editor.page.mouse.click(45, 40);
  await sleep(600);
  const menus = { top: await rows() };
  for (const entry of ['Settings', 'File', 'Export as', 'Import from', 'Help']) {
    try {
      await editor.page.keyboard.press('Escape');
      await editor.page.mouse.click(45, 40);
      await sleep(400);
      const before = new Set(await rows());
      await frame.locator('.mxPopupMenu tr', { hasText: new RegExp(`^\\s*${entry}\\s*$`) }).first().click({ timeout: 3000 });
      await sleep(500);
      menus[entry] = (await rows()).filter((r) => !before.has(r));
    } catch (e) {
      menus[entry] = `could not open: ${String(e.message).split('\n')[0]}`;
    }
  }
  results.menus = menus;
  await editor.page.screenshot({ path: '/out/t12-menu.png' });
  await editor.close();
}

// 3. Exit and Export as, from the File menu.
{
  const editor = await open({ libs: 'general' });
  const frame = editor.editorFrame();
  await editor.page.mouse.click(42, 339);
  await editor.page.mouse.click(500, 300);
  await sleep(500);
  await editor.page.mouse.click(45, 40);
  await sleep(400);
  await frame.locator('.mxPopupMenu tr', { hasText: /^\s*Exit\s*$/ }).first().click();
  await sleep(1500);
  const exits = (await editor.events('exit')).map((e) => e.message);
  const dialogs = await frame.evaluate(() => [...document.querySelectorAll('.geDialog')].map((d) => d.innerText.slice(0, 160)));
  results.exit = { exitEvents: exits, dialogs, events: (await editor.log()).map((e) => e.message?.event ?? e.raw) };
  await editor.close();
}

// 4. The sketch font without its fontSource: does the picture look the same?
{
  const note = (source) =>
    `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="a" value="Handwriting test" style="shape=note;whiteSpace=wrap;html=1;fillColor=#FFF9B2;strokeColor=none;fontFamily=Architects Daughter;${source}" vertex="1" parent="1"><mxGeometry x="40" y="40" width="200" height="120" as="geometry"/></mxCell></root></mxGraphModel>`;
  const withSource = note('fontSource=https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter;');
  const without = note('');
  const pictures = {};
  for (const [name, xml] of [['withFontSource', withSource], ['withoutFontSource', without]]) {
    const editor = await open({ libs: 'general' }, {}, { xml });
    await editor.send({ action: 'export', format: 'png', spinKey: 'x' });
    const got = await editor.waitEvent('export', { timeout: 20_000 });
    pictures[name] = got[0].message.data;
    const { writeFileSync } = await import('node:fs');
    writeFileSync(`/out/t12-font-${name}.png`, Buffer.from(pictures[name].split(',')[1], 'base64'));
    results[`font_${name}_requests`] = editor.requests.filter((r) => /font|\.ttf|\.woff/i.test(r.url)).map((r) => `${r.status} ${r.url}`);
    await editor.close();
  }
  results.sketchFontWithoutSource = {
    pictureIdentical: pictures.withFontSource === pictures.withoutFontSource,
    lengths: [pictures.withFontSource.length, pictures.withoutFontSource.length],
  };
}

// 5. Requests that ended in an error status during a normal session.
{
  const editor = await open({ libs: 'general;flowchart;basic' });
  await editor.page.mouse.click(42, 301);
  await editor.page.mouse.click(400, 300);
  await sleep(2000);
  results.errorStatuses = editor.requests.filter((r) => r.status && r.status >= 400).map((r) => `${r.status} ${r.url}`);
  await editor.close();
}
save('t12-menus', results);
