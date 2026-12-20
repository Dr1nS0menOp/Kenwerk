// Home mode's ceilings: the 11th open document and the 21st connection. It records what the person
// sees (a screenshot), what the engine sends as errors and what the host page is told.
import { launch, newPerson, openHost, messages, shot, report, sleep, loaded } from './lib.mjs';

const via = process.env.VIA || 'B';
const maxDocs = Number(process.env.DOCS || 11);
const maxConnections = Number(process.env.CONNECTIONS || 22);
const browser = await launch();
const pages = [];

async function open(user, doc) {
  const ctx = await newPerson(browser, user);
  const page = await openHost(ctx, { doc, user, via });
  // The engine's refusals come as text frames on the WebSocket, such as "error: cmd=... kind=...".
  page.engineErrors = [];
  page.on('websocket', (ws) => {
    ws.on('framereceived', (f) => {
      const text = typeof f.payload === 'string' ? f.payload : '';
      // Only "error:" is meant to start the frame; "limit" (also in "limitreached") and "too many" may be anywhere.
      if (/^error:/i.test(text) || /limit|too many/i.test(text)) page.engineErrors.push(text.slice(0, 300));
    });
  });
  pages.push(page);
  return page;
}

async function status(page, label) {
  const msgs = await messages(page).catch(() => []);
  const names = msgs.map((m) => `${m.id}:${String(m.values).slice(0, 60)}`).slice(-6);
  report(label, { engineErrors: page.engineErrors, lastMessages: names });
  await shot(page, label.replace(/[^a-z0-9]+/gi, '-').toLowerCase());
}

try {
  for (let i = 1; i <= maxDocs; i++) {
    await fetch(`http://kenwerk:8080/api/newdoc?from=doc1&id=H${i}`);
  }
  let connections = 0;
  for (let i = 1; i <= maxDocs; i++) {
    const page = await open(`user${i}`, `H${i}`);
    connections += 1;
    try {
      await loaded(page, i <= 10 ? 150000 : 45000);
      if (process.env.VERBOSE) {
        // Prompts of a non-home build come a few seconds after the load.
        await sleep(20000);
        await shot(page, `popups-${process.env.VERBOSE}`);
      }
      if (i >= 10 || process.env.VERBOSE) await status(page, `document ${i} loaded (connection ${connections})`);
    } catch {
      await sleep(3000);
      await status(page, `document ${i} did NOT load (connection ${connections})`);
      await shot(page, `limit-doc-${i}`);
    }
  }
  // More people into one of the open documents, up to the connection ceiling.
  while (connections < maxConnections) {
    const page = await open(`more${connections}`, 'H1');
    connections += 1;
    try {
      await loaded(page, 45000);
    } catch {
      await sleep(3000);
      await status(page, `connection ${connections} did NOT load`);
      await shot(page, `limit-conn-${connections}`);
      break;
    }
    if (connections >= 19) await status(page, `connection ${connections} loaded`);
  }
} catch (e) {
  report('limits failed', String(e).slice(0, 300));
}
await browser.close();
