// Can a reader's zoom and position survive a newer save? Tries the options a `load` could carry.
import { openEditor, start, save, sleep } from './lib.mjs';

const BOARD = `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>
<mxCell id="b" value="Second" style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="400" y="120" width="120" height="60" as="geometry"/></mxCell>
</root></mxGraphModel>`;

const editor = await openEditor({
  mode: 'policy',
  params: { ui: 'sketch', sketch: '0', libs: 'general', configure: '1', lang: 'en' },
});
await start(editor, { config: {}, load: { xml: BOARD, readOnly: 1, title: 'Board' } });
await sleep(2500);
const probe = () => editor.editorFrame().evaluate(() => {
  const leaf = [...document.querySelectorAll('.geDiagramContainer *')].find((e) => e.children.length === 0 && e.textContent.trim() === 'Second');
  const r = leaf?.getBoundingClientRect();
  return r ? { left: Math.round(r.left), top: Math.round(r.top), width: Math.round(r.width) } : null;
});
const zoomIn = async () => {
  await editor.page.mouse.move(600, 400);
  await editor.page.keyboard.down('Control');
  for (let i = 0; i < 3; i++) {
    await editor.page.mouse.wheel(0, -300);
    await sleep(150);
  }
  await editor.page.keyboard.up('Control');
  await sleep(500);
};
const results = { initial: await probe() };
const variants = {
  plain: {},
  scaleOnly: { scale: 2 },
  scaleTranslate: { scale: 2, translate: { x: -50, y: -20 } },
  zoom: { zoom: 2 },
};
for (const [name, extra] of Object.entries(variants)) {
  await zoomIn();
  const zoomed = await probe();
  await editor.send({ action: 'load', xml: BOARD, readOnly: 1, title: 'Board', ...extra });
  await sleep(2000);
  results[name] = { zoomedBefore: zoomed, after: await probe() };
}
// What the load event reports about the view: can the page keep it itself?
const loads = await editor.events('load');
results.lastLoadEvent = Object.fromEntries(Object.entries(loads[loads.length - 1].message).filter(([k]) => k !== 'xml'));
save('t7b-keepview', results);
await editor.close();
