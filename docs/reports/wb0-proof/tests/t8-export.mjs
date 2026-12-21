// Export through the embed protocol: the PNG for pictures, the drawing file (xml, xmlpng), the SVG
// for downloads. What each answer looks like, how long it takes, how large it is, and what an SVG
// carries (an address would be a leak in a file Kenwerk's person downloads).
import { openEditor, start, save, sleep, makePng, pngSize } from './lib.mjs';

const picture = makePng(64, 64).toString('base64');
const BOARD = `<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>
<mxCell id="a" value="A note with words" style="shape=note;whiteSpace=wrap;html=1;fillColor=#FFF9B2;strokeColor=none;shadow=1;fontFamily=Architects Daughter;fontSource=https%3A%2F%2Ffonts.googleapis.com%2Fcss%3Ffamily%3DArchitects%2BDaughter;" vertex="1" parent="1"><mxGeometry x="80" y="80" width="160" height="160" as="geometry"/></mxCell>
<mxCell id="b" value="Hand drawn" style="rounded=0;whiteSpace=wrap;html=1;sketch=1;curveFitting=1;jiggle=2;" vertex="1" parent="1"><mxGeometry x="300" y="100" width="140" height="70" as="geometry"/></mxCell>
<mxCell id="c" value="" style="shape=image;imageAspect=0;aspect=fixed;image=data:image/png,${picture};" vertex="1" parent="1"><mxGeometry x="500" y="100" width="64" height="64" as="geometry"/></mxCell>
<mxCell id="d" value="" style="endArrow=classic;html=1;" edge="1" parent="1" source="a" target="b"><mxGeometry relative="1" as="geometry"/></mxCell>
</root></mxGraphModel>`;

const editor = await openEditor({
  mode: 'policy',
  params: { ui: 'sketch', sketch: '0', libs: 'general;flowchart;basic', configure: '1', lang: 'en' },
});
await start(editor, { config: {}, load: { xml: BOARD, autosave: 1, title: 'Board' } });
await sleep(3000);

const results = {};
let seen = (await editor.events('export')).length;
async function ask(name, request) {
  const t0 = await editor.page.evaluate(() => Math.round(performance.now() - window.__t0));
  await editor.send({ action: 'export', ...request });
  const got = await editor.waitEvent('export', { count: seen + 1, timeout: 30_000 });
  seen += 1;
  const message = got[got.length - 1];
  const data = message.message.data;
  const entry = {
    ms: message.at - t0,
    keys: Object.keys(message.message).filter((k) => k !== 'data'),
    format: message.message.format,
    dataType: typeof data,
    dataLength: typeof data === 'string' ? data.length : null,
    dataStart: typeof data === 'string' ? data.slice(0, 70) : null,
    xmlFieldLength: typeof message.message.xml === 'string' ? message.message.xml.length : null,
    xmlFieldStart: typeof message.message.xml === 'string' ? message.message.xml.slice(0, 90) : null,
    xmlFieldCompressed: typeof message.message.xml === 'string' ? !message.message.xml.includes('<mxGraphModel') : null,
  };
  if (typeof data === 'string' && data.startsWith('data:image/png;base64,')) {
    const bytes = Buffer.from(data.slice('data:image/png;base64,'.length), 'base64');
    entry.pngBytes = bytes.length;
    entry.pngSize = pngSize(bytes);
    entry.pngHasXmlChunk = bytes.includes(Buffer.from('mxfile')) || bytes.includes(Buffer.from('mxGraphModel'));
    if (name === 'png') {
      // The exported picture goes to the scratch folder, not into the repository.
      const { writeFileSync } = await import('node:fs');
      writeFileSync('/out/t8-export.png', bytes);
    }
  }
  if (typeof data === 'string' && /svg/.test(data.slice(0, 120))) {
    const text = data.startsWith('data:') ? Buffer.from(data.split(',')[1], 'base64').toString() : data;
    entry.svgBytes = text.length;
    entry.svgAddresses = [...new Set([...text.matchAll(/https?:\/\/[^"')\s<]+/g)].map((m) => m[0]))].slice(0, 10);
    entry.svgHasFontFace = /@font-face|@import/.test(text);
    entry.svgHasForeignObject = text.includes('foreignObject');
    entry.svgHasEmbeddedImage = text.includes('data:image/png');
    entry.svgFontFace = [...text.matchAll(/@font-face[^}]{0,200}\}/g)].map((m) => m[0].slice(0, 200)).slice(0, 3);
    entry.svgFontFamilies = [...new Set([...text.matchAll(/font-family:\s*([^;"]+)/g)].map((m) => m[1].trim()))].slice(0, 6);
    const { writeFileSync } = await import('node:fs');
    writeFileSync('/out/t8-export.svg', text);
  }
  results[name] = entry;
}
await ask('png', { format: 'png', spinKey: 'export' });
await ask('pngScaled', { format: 'png', scale: 2, border: 10, background: '#ffffff' });
await ask('pngTransparent', { format: 'png', transparent: true });
await ask('xmlpng', { format: 'xmlpng', spinKey: 'export' });
await ask('svg', { format: 'svg', spinKey: 'export' });
await ask('svgEmbedFonts', { format: 'svg', embedFonts: true });
await ask('xml', { format: 'xml' });
await ask('xmlCompressed', { format: 'xml', compress: true });
await ask('jpeg', { format: 'jpeg' });
await ask('html', { format: 'html' });
results.rejected = await editor.rejected();
save('t8-export', results);
await editor.close();
