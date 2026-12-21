// First look: the Sketch theme in embed mode, the events at start, the palettes on offer.
import { openEditor, start, EMPTY_BOARD, save, sleep, outsideRequests } from './lib.mjs';

const params = {
  ui: 'sketch',
  sketch: '0',
  libs: 'general;flowchart;basic',
  configure: '1',
  lang: 'en',
  dark: '0',
};
const editor = await openEditor({ mode: 'policy', params });
await start(editor, {
  config: {},
  load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board' },
});
await sleep(4000);
const frame = editor.editorFrame();
const info = await frame.evaluate(() => ({
  theme: window.Editor?.currentTheme ?? null,
  bodyClass: document.body.className,
  titles: [...document.querySelectorAll('.geSidebarContainer .geTitle, .geSidebar .geTitle')].map((e) => e.textContent.trim()),
  buttons: [...document.querySelectorAll('button, a.geButton, .geToolbarButton')].slice(0, 60).map((e) => (e.title || e.textContent || '').trim()).filter(Boolean),
}));
await editor.page.screenshot({ path: '/out/t1-sketch.png' });
save('t1-explore', {
  events: (await editor.log()).map((e) => ({ at: e.at, event: e.message?.event, keys: e.message ? Object.keys(e.message) : [] })),
  info,
  outside: outsideRequests(editor),
  rejected: await editor.rejected(),
});
await editor.close();
