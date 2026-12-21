// The frame messages Kenwerk would rely on, and the origin checks in both directions:
//  - what the page sends (status, spinner, dialog, junk) and what comes back;
//  - openLink for a cell link and a link inside a label;
//  - messages from other windows to the page (the page's check is the real fromFrame), and from
//    other windows to the editor (does the editor obey a window that is not its parent?).
import { openEditor, start, save, sleep } from './lib.mjs';

const BOARD = `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>
<UserObject label="Cell link" link="https://example.org/cell" id="a"><mxCell style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="80" y="80" width="140" height="60" as="geometry"/></mxCell></UserObject>
<mxCell id="b" value="&lt;a href=&quot;https://example.org/label&quot;&gt;label link&lt;/a&gt;" style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="300" y="80" width="140" height="60" as="geometry"/></mxCell>
<UserObject label="Script link" link="javascript:alert(1)" id="c"><mxCell style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="80" y="220" width="140" height="60" as="geometry"/></mxCell></UserObject>
<UserObject label="Action link" link="data:action/json,{&quot;actions&quot;:[{&quot;open&quot;:&quot;https://example.org/action&quot;}]}" id="d"><mxCell style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="300" y="220" width="140" height="60" as="geometry"/></mxCell></UserObject>
</root></mxGraphModel>`;

const results = {};
const editor = await openEditor({
  mode: 'policy',
  params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
});
const popups = [];
editor.context.on('page', (p) => popups.push(p.url()));
await start(editor, { config: {}, load: { xml: BOARD, autosave: 1, title: 'Board' } });
await sleep(3000);

// 1. Messages the page sends.
const names = () => editor.log().then((l) => l.map((e) => e.message?.event ?? `raw: ${String(e.raw).slice(0, 80)}`));
const before = (await names()).length;
await editor.send({ action: 'status', message: 'Saved', modified: false });
await editor.send({ action: 'spinner', show: true, messageKey: 'saving' });
await sleep(500);
await editor.page.screenshot({ path: '/out/t10-spinner.png' });
await editor.send({ action: 'spinner', show: false });
await editor.send({ action: 'dialog', title: 'Taken over', message: 'Another person took over this board.', button: 'OK', modified: true });
await sleep(800);
await editor.page.screenshot({ path: '/out/t10-dialog.png' });
await editor.editorFrame().getByRole('button', { name: 'OK', exact: true }).click();
await sleep(500);
await editor.send({ action: 'nonsense', x: 1 });
await sleep(800);
results.pageToFrame = { eventsAfter: (await names()).slice(before) };
results.dialogEvents = (await editor.events('dialog')).map((e) => Object.keys(e.message));

// 2. openLink, from a cell link and from a label link (read-only first: what readers do).
await editor.send({ action: 'load', xml: BOARD, readOnly: 1, title: 'Board' });
await sleep(2500);
const frame = editor.editorFrame();
results.anchorsInDom = (
  await frame.evaluate(() =>
    [...document.querySelectorAll('a')].map((a) => ({ href: a.getAttribute('href') ?? a.getAttribute('xlink:href'), text: a.textContent.slice(0, 30) })),
  )
).slice(0, 10);
for (const target of ['label link', 'Cell link', 'Script link', 'Action link']) {
  const n = (await editor.events('openLink')).length;
  try {
    await frame.getByText(target, { exact: false }).first().click({ timeout: 4000, modifiers: ['Control'] });
    await sleep(1200);
  } catch (e) {
    results[`click_${target}`] = `click failed: ${String(e.message).split('\n')[0]}`;
  }
  results[`openLink_${target}`] = (await editor.events('openLink')).slice(n).map((e) => e.message);
}
results.openedPages = popups;

// 3. Other windows that talk to the page. The page's check is the real fromFrame.
const logBefore = (await editor.log()).length;
await editor.page.evaluate(
  ({ editorOrigin }) => {
    const sibling = document.createElement('iframe');
    sibling.setAttribute('sandbox', 'allow-scripts');
    sibling.srcdoc = `<script>parent.postMessage(JSON.stringify({event:'autosave',xml:'<mxfile>sibling</mxfile>'}),'*')<\/script>`;
    document.body.appendChild(sibling);
    const lookalike = document.createElement('iframe');
    lookalike.setAttribute('sandbox', 'allow-scripts allow-same-origin');
    lookalike.src = `${editorOrigin}/?embed=1&proto=json&offline=1&stealth=1&plugins=0&ui=sketch`;
    document.body.appendChild(lookalike);
  },
  { editorOrigin: editor.origin },
);
await sleep(6000);
results.siblingsToPage = {
  acceptedEventsAfter: (await editor.log()).slice(logBefore).map((e) => e.message?.event),
  rejected: await editor.rejected(),
};

// 4. Another window talks to the editor: a sibling frame posts `load` straight to it.
const loadsBefore = (await editor.events('load')).length;
await editor.page.evaluate(() => {
  const sibling = document.createElement('iframe');
  sibling.setAttribute('sandbox', 'allow-scripts');
  sibling.srcdoc = `<script>
    const editor = parent.frames[0];
    editor.postMessage(JSON.stringify({action:'load', xml:'<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="evil" value="FROM SIBLING" vertex="1" parent="1"><mxGeometry x="10" y="10" width="100" height="40" as="geometry"/></mxCell></root></mxGraphModel>'}), '*');
  <\/script>`;
  document.body.appendChild(sibling);
});
await sleep(3000);
const SIBLING_BOARD =
  '<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="evil" value="FROM SIBLING" vertex="1" parent="1"><mxGeometry x="10" y="10" width="100" height="40" as="geometry"/></mxCell></root></mxGraphModel>';
results.siblingToEditor = {
  editorLoadedSiblingsBoard: await frame.evaluate(() => document.body.innerText.includes('FROM SIBLING')),
  loadEventsAdded: (await editor.events('load')).length - loadsBefore,
};
// The same board from the parent, in the same state: it must apply, or the test above proves nothing.
await editor.send({ action: 'load', xml: SIBLING_BOARD, title: 'Board' });
await sleep(2000);
results.positiveControl = {
  parentsLoadApplied: await frame.evaluate(() => document.body.innerText.includes('FROM SIBLING')),
};

// A sibling that answers the editor's `configure` request before the parent does.
{
  const early = await openEditor({
    mode: 'policy',
    params: { ui: 'sketch', sketch: '0', libs: 'general', configure: '1', lang: 'en' },
  });
  await early.waitEvent('configure');
  await early.page.evaluate(() => {
    const sibling = document.createElement('iframe');
    sibling.setAttribute('sandbox', 'allow-scripts');
    sibling.srcdoc = `<script>parent.frames[0].postMessage(JSON.stringify({action:'configure', config:{}}), '*');<\/script>`;
    document.body.appendChild(sibling);
  });
  await sleep(5000);
  results.siblingAnswersConfigure = {
    editorWentOnToInit: (await early.events('init')).length > 0,
    note: 'true would mean the editor takes its configuration from a window that is not its parent',
  };
  await early.close();
}

results.console = editor.consoleLines.filter((l) => !/allow-same-origin/.test(l)).slice(0, 10);
save('t10-messages', results);
await editor.close();
