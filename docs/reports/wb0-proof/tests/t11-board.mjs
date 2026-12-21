// What a stored board can make the editor do, and what the editor writes back:
//  A. a hostile board (outside addresses in styles and labels) in both editors: which of them are
//     requested at all, and which the policy of deploy/drawing/drawio.env stops;
//  B. the element and attribute names draw.io writes, and which parts of a hostile label survive
//     into what it saves (the gate's allow-lists);
//  C. a compressed <diagram>, as .drawio files on disk have it: loaded, and saved back how.
import { deflateRawSync } from 'node:zlib';
import { openEditor, start, save, sleep, outsideRequests } from './lib.mjs';

const TRACKER_HOST = 'tracker.example.org';
const OUT_URL = `https://${TRACKER_HOST}`;
const cell = (id, value, style, x, y) =>
  `<mxCell id="${id}" value="${value}" style="${style}" vertex="1" parent="1"><mxGeometry x="${x}" y="${y}" width="120" height="60" as="geometry"/></mxCell>`;
const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

// Each cell names one outside address in a different place.
const HOSTILE_CELLS = {
  styleImage: cell('h1', '', `shape=image;image=${OUT_URL}/style-image.png;`, 40, 40),
  styleImageProtocolRelative: cell('h2', '', 'shape=image;image=//tracker.example.org/protocol-relative.png;', 200, 40),
  fontSource: cell('h3', 'font', `fontFamily=Tracker Font;fontSource=${encodeURIComponent(`${OUT_URL}/css?family=Tracker`)};`, 360, 40),
  labelImg: cell('h4', esc(`<img src="${OUT_URL}/label-img.png">`), 'whiteSpace=wrap;html=1;', 520, 40),
  labelBackground: cell('h5', esc(`<div style="background:url(${OUT_URL}/label-bg.png)">bg</div>`), 'whiteSpace=wrap;html=1;', 680, 40),
  labelLinkStylesheet: cell('h6', esc(`<link rel="stylesheet" href="${OUT_URL}/label.css">x`), 'whiteSpace=wrap;html=1;', 40, 140),
  labelSvgImage: cell('h7', esc(`<svg xmlns="http://www.w3.org/2000/svg"><image href="${OUT_URL}/label-svg.png"/></svg>`), 'whiteSpace=wrap;html=1;', 200, 140),
  imageBackgroundStyle: cell('h8', 'x', `shape=label;image=${OUT_URL}/label-shape.png;imageBackground=#fff;`, 360, 140),
  imageBorderUrl: cell('h9', 'x', `shape=image;image=data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg"><image href="${OUT_URL}/inside-data-svg.png"/></svg>`)};`, 520, 140),
};
const hostileBoard = `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>${Object.values(HOSTILE_CELLS).join('')}</root></mxGraphModel>`;

async function open(mode, xml, extra = {}) {
  const editor = await openEditor({
    mode,
    params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en', ...extra.params },
  });
  await start(editor, { config: extra.config ?? {}, load: { xml, autosave: 1, title: 'Board', ...extra.load } });
  await sleep(4000);
  return editor;
}

const results = {};

/** One change that makes the editor save: a rectangle from the toolbar, on empty canvas. */
async function nudge(editor) {
  await editor.page.mouse.click(42, 339);
  await editor.page.mouse.click(1000, 700);
  await sleep(300);
}

// A. hostile addresses
results.hostile = {};
for (const mode of ['bare', 'policy']) {
  const editor = await open(mode, hostileBoard);
  results.hostile[mode] = {
    outsideRequests: outsideRequests(editor).filter((r) => new URL(r.url).hostname === TRACKER_HOST),
    violations: (await editor.violations()).map((v) => `${v.directive} ${String(v.blocked).slice(0, 80)}`),
  };
  await editor.close();
}

// B. what draw.io writes: load a board with many kinds of parts, change it once, read what it saves.
const richBoard = `<mxfile><diagram id="p1" name="First"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>
<object label="Data cell" tooltip="A tip" placeholders="1" owner="x" id="o1"><mxCell style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="40" y="40" width="120" height="60" as="geometry"/></mxCell></object>
<UserObject label="Linked" link="https://example.org/" id="u1"><mxCell style="rounded=1;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="240" y="40" width="120" height="60" as="geometry"/></mxCell></UserObject>
<mxCell id="g" value="Group" style="swimlane;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="40" y="160" width="240" height="140" as="geometry"/></mxCell>
<mxCell id="in" value="Inside" style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="g"><mxGeometry x="20" y="40" width="100" height="40" as="geometry"/></mxCell>
<mxCell id="e1" style="edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;" edge="1" parent="1" source="o1" target="u1"><mxGeometry relative="1" as="geometry"><Array as="points"><mxPoint x="200" y="120"/></Array><mxPoint x="1" y="1" as="offset"/></mxGeometry></mxCell>
<mxCell id="l" value="" style="shape=image;image=img/lib/clip_art/computers/Server_128x128.png;" vertex="1" parent="1"><mxGeometry x="400" y="40" width="64" height="64" as="geometry"/></mxCell>
<mxCell id="x1" value="${esc('<b>bold</b> <i>it</i> <font color="#ff0000">red</font><br><ul><li>one</li></ul><a href="https://example.org/a" target="_blank">a</a>')}" style="text;html=1;" vertex="1" parent="1"><mxGeometry x="400" y="160" width="160" height="80" as="geometry"/></mxCell>
<mxCell id="x2" value="${esc('<script>top.x=1</script><img src=x onerror="top.x=2"><iframe src="about:blank"></iframe><form action="/x"><input></form><svg onload="top.x=3"></svg><style>b{color:red}</style><p onclick="top.x=4">p</p><a href="javascript:top.x=5">js</a>')}" style="text;html=1;" vertex="1" parent="1"><mxGeometry x="400" y="260" width="160" height="80" as="geometry"/></mxCell>
</root></mxGraphModel></diagram><diagram id="p2" name="Second"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="s" value="Page two" style="rounded=0;" vertex="1" parent="1"><mxGeometry x="40" y="40" width="100" height="40" as="geometry"/></mxCell></root></mxGraphModel></diagram></mxfile>`;
{
  const editor = await open('policy', richBoard);
  await nudge(editor);
  await sleep(2500);
  await editor.page.screenshot({ path: '/out/t11-rich.png' });
  const saves = await editor.events('autosave');
  if (!saves.length) {
    save('t11-debug', { events: (await editor.log()).map((e) => e.message?.event ?? e.raw), console: editor.consoleLines });
    throw new Error('the rich board produced no autosave');
  }
  const xml = saves[saves.length - 1].message.xml;
  const names = (re) => [...new Set([...xml.matchAll(re)].map((m) => m[1]))].sort();
  const x2 = xml.match(/<mxCell[^>]*id="x2"[^>]*value="([^"]*)"/);
  const x1 = xml.match(/<mxCell[^>]*id="x1"[^>]*value="([^"]*)"/);
  results.written = {
    xmlBytes: xml.length,
    elementNames: names(/<([A-Za-z][A-Za-z0-9]*)[\s/>]/g),
    attributeNames: names(/\s([A-Za-z][A-Za-z0-9_:-]*)="/g),
    mxGraphModelAttributes: [...(xml.match(/<mxGraphModel([^>]*)>/)?.[1] ?? '').matchAll(/\s([A-Za-z]+)=/g)].map((m) => m[1]),
    pagesWritten: [...xml.matchAll(/<diagram [^>]*name="([^"]*)"/g)].map((m) => m[1]),
    diagramContentCompressed: !xml.includes('<mxGraphModel'),
    benignLabelSavedAs: x1 ? x1[1].slice(0, 300) : null,
    hostileLabelSavedAs: x2 ? x2[1].slice(0, 600) : null,
    hostileLabelKeepsScript: x2 ? /script|onerror|onload|onclick|javascript:|iframe|<form/i.test(x2[1].replace(/&lt;/g, '<')) : null,
    libraryImagePathKept: xml.includes('img/lib/clip_art/computers/Server_128x128.png'),
  };
  await editor.close();
}

// C. a compressed diagram, as a .drawio file on disk holds it (base64 of raw deflate of the
// URL-encoded model), loaded as a file, and saved back by the editor.
{
  const model = '<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="z" value="Compressed" style="rounded=0;" vertex="1" parent="1"><mxGeometry x="40" y="40" width="100" height="40" as="geometry"/></mxCell></root></mxGraphModel>';
  const packed = deflateRawSync(Buffer.from(encodeURIComponent(model))).toString('base64');
  const file = `<mxfile><diagram id="c1" name="Packed">${packed}</diagram></mxfile>`;
  const editor = await open('policy', file);
  const shown = await editor.editorFrame().evaluate(() => document.body.innerText.includes('Compressed'));
  await nudge(editor);
  await sleep(2000);
  const saves = await editor.events('autosave');
  const xml = saves.length ? saves[saves.length - 1].message.xml : '';
  results.compressedInput = {
    loadedAndShown: shown,
    savedBackCompressed: saves.length ? !xml.includes('<mxGraphModel') : null,
    savedBackStart: xml.slice(0, 120),
  };
  await editor.close();
  // And with compressXml on in the configuration.
  const editor2 = await open('policy', file, { config: { compressXml: true } });
  await nudge(editor2);
  await sleep(2000);
  const saves2 = await editor2.events('autosave');
  const xml2 = saves2.length ? saves2[saves2.length - 1].message.xml : '';
  results.compressXmlTrue = { savedBackCompressed: saves2.length ? !xml2.includes('<mxGraphModel') : null, start: xml2.slice(0, 100) };
  await editor2.close();
}
save('t11-board', results);
