// Autosave through the embed protocol: its payload, how soon it follows a change, how often it
// repeats while changes go on, what typing into a label does, and what draw.io's own Save does.
import { openEditor, start, EMPTY_BOARD, save, sleep } from './lib.mjs';

const now = (editor) => editor.page.evaluate(() => Math.round(performance.now() - window.__t0));
const times = async (editor, name) => (await editor.events(name)).map((e) => e.at);

async function open(loadExtra = {}, params = {}) {
  const editor = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en', ...params },
  });
  await start(editor, { config: {}, load: { xml: EMPTY_BOARD, autosave: 1, title: 'Board', ...loadExtra } });
  await sleep(2500);
  return editor;
}

const results = {};

// A. One change: how long until the autosave.
{
  const editor = await open();
  const mouse = editor.page.mouse;
  // A click on the rectangle tool of the Sketch toolbar places the shape at once. The clock is read
  // just before that click, so the delay below is an upper bound: it includes the time the
  // browser needs to deliver the click.
  const changedAt = await now(editor);
  await mouse.click(42, 339);
  await editor.waitEvent('autosave', { timeout: 30_000 });
  const saves = await editor.events('autosave');
  results.oneChange = {
    changedAt,
    autosaveAt: saves[0].at,
    latencyUpperBoundMs: saves[0].at - changedAt,
    keys: Object.keys(saves[0].message),
    xmlBytes: saves[0].message.xml.length,
    startsWith: saves[0].message.xml.slice(0, 60),
    compressed: !saves[0].message.xml.includes('<mxGraphModel'),
  };
  await editor.close();
}

// B. Changes that go on for 30 s (a nudge of the selected shape every 700 ms): when do autosaves come?
{
  const editor = await open();
  const mouse = editor.page.mouse;
  await mouse.click(42, 339);
  await mouse.click(500, 300);
  await editor.waitEvent('autosave', { timeout: 30_000 });
  const start = await now(editor);
  const before = (await times(editor, 'autosave')).length;
  for (let i = 0; i < 43; i++) {
    await editor.page.keyboard.press(i % 2 ? 'ArrowLeft' : 'ArrowRight');
    await sleep(700);
  }
  const all = await times(editor, 'autosave');
  const during = all.slice(before).map((t) => t - start);
  results.continuous = {
    durationMs: (await now(editor)) - start,
    autosaveCount: during.length,
    atMs: during,
    gapsMs: during.slice(1).map((t, i) => t - during[i]),
  };
  await editor.close();
}

// C. Typing into a note: nothing is committed until the label editing ends.
{
  const editor = await open();
  const mouse = editor.page.mouse;
  await mouse.click(42, 301);
  await mouse.click(400, 300);
  await editor.waitEvent('autosave', { timeout: 30_000 });
  const before = (await times(editor, 'autosave')).length;
  await sleep(500);
  await editor.page.keyboard.press('F2'); // edit the label of the selected note
  const typingStart = await now(editor);
  for (let i = 0; i < 14; i++) {
    await editor.page.keyboard.type(`word${i} `);
    await sleep(900);
  }
  const midTyping = (await times(editor, 'autosave')).length - before;
  const typingEnd = await now(editor);
  // Does asking for the diagram while a label is being edited give the typed words?
  let exportedWhileTyping = null;
  const exportsBefore = (await editor.events('export')).length;
  await editor.send({ action: 'export', format: 'xml' });
  const exported = await editor.waitEvent('export', { count: exportsBefore + 1, timeout: 10_000 });
  exportedWhileTyping = String(exported[exported.length - 1].message.xml).includes('word13');
  await editor.page.mouse.click(300, 700); // click out of the label: commits it
  await sleep(4000);
  const after = await editor.events('autosave');
  results.typing = {
    typingMs: typingEnd - typingStart,
    autosavesWhileTyping: midTyping,
    exportXmlWhileTypingHasTheWords: exportedWhileTyping,
    autosavesAfterClickOut: after.length - before - midTyping,
    firstAfterClickOutMs: after.length > before + midTyping ? after[before + midTyping].at - typingEnd : null,
    labelInLastSave: /word13/.test(after[after.length - 1].message.xml),
  };
  await editor.close();
}

// D. The Save of draw.io: its menu entry, and the event Ctrl+S sends, with and without noSaveBtn.
for (const [label, extra] of [['plain', {}], ['noSaveBtn', { noSaveBtn: 1 }], ['saveAndExit', { saveAndExit: 1 }], ['noExitBtn', { noExitBtn: 1 }]]) {
  const editor = await open(extra);
  const mouse = editor.page.mouse;
  await mouse.click(42, 339);
  await mouse.click(500, 300);
  await editor.waitEvent('autosave', { timeout: 30_000 });
  await editor.page.keyboard.press('Control+s');
  await sleep(2500);
  const saves = await editor.events('save');
  // The menu: what it offers about saving and exiting.
  await mouse.click(45, 40);
  await sleep(800);
  const menu = await editor.editorFrame().evaluate(() =>
    [...document.querySelectorAll('.mxPopupMenu td, .geMenubarContainer a, .geToolbarContainer a')]
      .map((e) => e.textContent.trim())
      .filter(Boolean)
      .slice(0, 60),
  );
  await editor.page.screenshot({ path: `/out/t6-menu-${label}.png` });
  results[`save_${label}`] = {
    saveEvents: saves.length,
    saveKeys: saves[0] ? Object.keys(saves[0].message) : null,
    saveHasXml: saves[0] ? typeof saves[0].message.xml === 'string' : null,
    exitFlag: saves[0]?.message.exit ?? null,
    menu: menu.filter((t) => /save|exit|close|done|file|open|export|import|print|new/i.test(t)),
    events: (await editor.log()).map((e) => e.message?.event),
  };
  await editor.close();
}
save('t6-autosave', results);
