// Stand-in for Kenwerk's page. It checks every message with the real fromFrame of
// web/src/components/frame-messages.ts, keeps what passed in window.__log with a time, and keeps
// what the check dropped in window.__rejected. send() posts as postToFrame does.
import { fromFrame, postToFrame } from '/frame-messages.js';

const params = new URLSearchParams(location.search);
// The editor's address comes from a fixed table, never from the page's own address.
const EDITORS = {
  policy: 'http://drawio-policy:8080',
  bare: 'http://drawio-bare:8080',
};
const origin = EDITORS[params.get('editor')];
const frame = document.getElementById('editor');

window.__log = [];
window.__rejected = [];
window.__t0 = performance.now();

function parsed(data) {
  if (typeof data !== 'string') return null;
  try {
    return JSON.parse(data);
  } catch {
    return null;
  }
}

window.addEventListener('message', (event) => {
  const at = Math.round(performance.now() - window.__t0);
  // The origin is compared here too, in plain sight, besides the real fromFrame of Kenwerk.
  if (event.origin === origin && fromFrame(event, frame.contentWindow, origin)) {
    const message = parsed(event.data);
    window.__log.push({ at, raw: event.data, message });
  } else {
    window.__rejected.push({ at, origin: event.origin, data: String(event.data).slice(0, 200) });
  }
});

window.send = (message) => postToFrame(frame.contentWindow, origin, JSON.stringify(message));
if (origin) frame.src = `${origin}/?${new URLSearchParams(params.get('query'))}`;
