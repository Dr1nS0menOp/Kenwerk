// A read-only view: which switch works in 32.8.0, what the reader can still do, and whether a
// newer save can reach a reader's frame while the reader keeps the view (zoom and position).
import { openEditor, start, save, sleep } from './lib.mjs';

const BOARD = `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>
<mxCell id="a" value="First note" style="shape=note;whiteSpace=wrap;html=1;fillColor=#FFF9B2;" vertex="1" parent="1"><mxGeometry x="80" y="80" width="160" height="160" as="geometry"/></mxCell>
<mxCell id="b" value="Second" style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="400" y="120" width="120" height="60" as="geometry"/></mxCell>
</root></mxGraphModel>`;
const BOARD_2 = BOARD.replace('</root>', '<mxCell id="c" value="Added later" style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="400" y="300" width="120" height="60" as="geometry"/></mxCell></root>');

/** What the reader can do: try to change the board in the ways a person would. */
async function tryToChange(editor) {
  const mouse = editor.page.mouse;
  const counts = {};
  const changes = async (name, act) => {
    const before = (await editor.events('autosave')).length;
    await act();
    await sleep(1200);
    counts[name] = (await editor.events('autosave')).length - before;
  };
  await mouse.click(700, 700); // empty canvas, so the keys go to the diagram
  await changes('selectAllArrow', async () => {
    await editor.page.keyboard.press('Control+a');
    await editor.page.keyboard.press('ArrowRight');
  });
  await changes('selectAllDelete', async () => {
    await editor.page.keyboard.press('Control+a');
    await editor.page.keyboard.press('Delete');
  });
  await changes('undoDelete', async () => editor.page.keyboard.press('Control+z'));
  await changes('toolbarRectangle', async () => {
    await mouse.click(42, 339);
    await mouse.click(500, 500);
  });
  return counts;
}

async function uiOf(editor) {
  return editor.editorFrame().evaluate(() => ({
    bodyClass: document.body.className,
    visibleToolbars: [...document.querySelectorAll('.geToolbarContainer, .geSidebarContainer, .geFormatContainer, .geMenubarContainer, .geToolbar')].filter((e) => e.offsetParent !== null && e.getBoundingClientRect().width > 0).map((e) => e.className),
  }));
}

const results = {};
const variants = {
  loadReadOnlyCamel: { params: {}, load: { readOnly: 1 } },
  loadReadonlyLower: { params: {}, load: { readonly: 1 } },
  chrome0: { params: { chrome: '0' }, load: {} },
  chrome0ReadOnly: { params: { chrome: '0' }, load: { readOnly: 1 } },
  control: { params: {}, load: {} },
};
for (const [name, v] of Object.entries(variants)) {
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en', ...v.params },
  });
  await start(editor, { config: {}, load: { xml: BOARD, autosave: 1, title: 'Board', ...v.load } });
  await sleep(3000);
  const loadEvent = (await editor.events('load'))[0]?.message;
  const autosavesWhenTrying = await tryToChange(editor);
  await editor.page.screenshot({ path: `/out/t7-${name}.png` });
  // Zero autosaves is not proof that nothing changed: ask for the diagram and compare it.
  await editor.send({ action: 'export', format: 'xml' });
  const exported = (await editor.waitEvent('export', { timeout: 10_000 }))[0].message.xml;
  const cellValues = [...exported.matchAll(/ value="([^"]*)"/g)].map((m) => m[1]).sort();
  results[name] = {
    autosavesWhenTrying,
    boardUnchangedAfterTrying: JSON.stringify(cellValues) === JSON.stringify(['First note', 'Second']) && exported.includes('x="80"'),
    ui: await uiOf(editor),
    loadScale: loadEvent?.scale,
  };
  await editor.close();
}

// Updating a reader's frame with a newer save, keeping their view: `load` again, or `merge`.
{
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
  });
  await start(editor, { config: {}, load: { xml: BOARD, readOnly: 1, title: 'Board' } });
  await sleep(2500);
  await editor.page.mouse.move(600, 400);
  await editor.page.keyboard.down('Control');
  for (let i = 0; i < 4; i++) {
    await editor.page.mouse.wheel(0, -300); // zoom in
    await sleep(150);
  }
  await editor.page.keyboard.up('Control');
  await editor.page.mouse.wheel(0, 200); // scroll
  await sleep(500);
  // Where the cell "Second" is on the screen and how wide: the zoom and the position of the view.
  const view = () => editor.editorFrame().evaluate(() => {
    const c = document.querySelector('.geDiagramContainer');
    const texts = [...c.querySelectorAll('*')].filter((e) => e.children.length === 0 && e.textContent.trim() !== '');
    const second = texts.find((e) => e.textContent.trim() === 'Second');
    const box = second?.getBoundingClientRect();
    return {
      scrollLeft: Math.round(c.scrollLeft),
      scrollTop: Math.round(c.scrollTop),
      secondLeft: box ? Math.round(box.left) : null,
      secondTop: box ? Math.round(box.top) : null,
      secondWidth: box ? Math.round(box.width) : null,
      hasAddedLater: texts.some((e) => e.textContent.includes('Added later')),
    };
  });
  const zoomLabel = async () => null;
  const v0 = { ...(await view()), zoom: await zoomLabel() };
  await editor.send({ action: 'load', xml: BOARD_2, readOnly: 1, title: 'Board' });
  await sleep(2500);
  const v1 = { ...(await view()), zoom: await zoomLabel() };
  await editor.page.screenshot({ path: '/out/t7-after-load.png' });
  const loads = await editor.events('load');
  // Now with merge: the view must stay.
  await editor.send({ action: 'load', xml: BOARD, readOnly: 1, title: 'Board' });
  await sleep(2000);
  await editor.page.mouse.move(600, 400);
  await editor.page.keyboard.down('Control');
  await editor.page.mouse.wheel(0, -300);
  await editor.page.keyboard.up('Control');
  await sleep(500);
  const v2 = { ...(await view()), zoom: await zoomLabel() };
  await editor.send({ action: 'merge', xml: BOARD_2 });
  await sleep(2500);
  const v3 = { ...(await view()), zoom: await zoomLabel() };
  await editor.page.screenshot({ path: '/out/t7-after-merge.png' });
  const mergeAnswer = (await editor.events('merge'))[0]?.message;
  results.reloadKeepsView = { v0, afterLoad: v1, zoomedAgain: v2, afterMerge: v3, loadEvents: loads.length, mergeAnswer, events: (await editor.log()).map((e) => e.message?.event) };
  await editor.close();
}
save('t7-readonly', results);
