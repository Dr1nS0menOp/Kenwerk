// SPDX-License-Identifier: Apache-2.0
// Editing together, in two real browsers (spec 015, part 5). These need the service:
//   E2E_COLLAB=1 scripts/e2e collab.spec.ts
import type { Browser, Page } from '@playwright/test';
import type { Editor } from '@tiptap/core';
import { HocuspocusProvider, HocuspocusProviderWebsocket } from '@hocuspocus/provider';
import * as Y from 'yjs';
import {
  ADMIN,
  createUser,
  EDITOR,
  VIEWER,
  expect,
  grant,
  holdFailingPublish,
  login,
  needsEditingService,
  newSpace,
  paragraph,
  PASSWORD,
  publishedPage,
  test,
  unique,
  publishFromEditor,
  checkAccessibility,
} from './helpers';

const SYNC = { timeout: 15_000 };

async function asPerson(browser: Browser, email: string): Promise<Page> {
  const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
  const page = await context.newPage();
  await login(page, email, PASSWORD);
  return page;
}

async function openEditor(page: Page, id: string) {
  await page.goto(`/pages/${id}/edit`);
  await expect(page.locator('.prose.editing')).toBeVisible(SYNC);
  await expect(page.getByText('Saved for everyone')).toBeVisible(SYNC);
}

async function typeAtEnd(page: Page, text: string) {
  await page.locator('.prose.editing').click();
  await page.keyboard.press('Control+End');
  await page.keyboard.type(text);
}

const editorOf = (page: Page) => page.locator('.prose.editing');

/**
 * Waits for the answer to a publish: the editor leaves for the page only then. The step closes
 * before it, and the text a test can see is still the editor's own until then.
 */
async function published(page: Page) {
  await expect(page).not.toHaveURL(/\/edit\b/, SYNC);
}

/** The choice PAG-023 promises when someone else published in between. */
const conflictOf = (page: Page) => page.getByRole('dialog', { name: 'Someone else published' });

/** A version that arrives without the editor, as a script or an assistant sends it. */
async function publishOutside(page: Page, id: string, base: number, text: string) {
  const res = await page.request.post(`/api/v1/pages/${id}/publish`, {
    data: { title: 'Shared', document: paragraph(text), base_version: base },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
}

/** Lets a publish make its version, which `made` waits for, and holds its answer until `answer`. */
async function holdPublish(page: Page, id: string) {
  let answer = () => {};
  const asked = new Promise<void>((resolve) => (answer = resolve));
  let noteMade = () => {};
  const made = new Promise<void>((resolve) => (noteMade = resolve));
  await page.route(`**/api/v1/pages/${id}/publish*`, async (route) => {
    const response = await route.fetch();
    noteMade();
    await asked;
    await route.fulfill({ response });
  });
  return { made, answer: () => answer() };
}

/** The current version of a page as its JSON, to see which text readers get. */
async function publishedText(page: Page, id: string): Promise<string> {
  const res = await page.request.get(`/api/v1/pages/${id}`);
  return JSON.stringify((await res.json()) as unknown);
}

/** The shared document as plain JSON, to look for what the gate refuses. */
function sharedJSON(doc: Y.Doc): unknown {
  return doc.getXmlFragment('default').toJSON();
}

/** A WebSocket outside the browser that carries the session of `page`, as a browser's would. */
async function sessionSocket(page: Page) {
  const cookies = await page.context().cookies();
  const cookie = cookies.map((c) => `${c.name}=${c.value}`).join('; ');
  const origin = 'http://localhost:8080';
  // Node's WebSocket takes extra headers, which a browser would add by itself.
  return class SessionSocket extends WebSocket {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, { protocols, headers: { cookie, origin } } as unknown as string[]);
    }
  };
}

/** Opens a socket for one page and asks to join the document of another (spec 067). */
async function joinThroughAnotherPage(page: Page, socketPage: string, documentName: string) {
  let refused = false;
  let synced = false;
  const socket = new HocuspocusProviderWebsocket({
    url: `ws://localhost:8080/collab?page=${socketPage}&level=2`,
    WebSocketPolyfill: await sessionSocket(page),
  });
  const provider = new HocuspocusProvider({
    websocketProvider: socket,
    name: documentName,
    document: new Y.Doc(),
    token: 'session',
    onAuthenticationFailed: () => {
      refused = true;
    },
    onSynced: () => {
      synced = true;
    },
  });
  provider.attach();
  await expect.poll(() => refused || synced, SYNC).toBe(true);
  provider.destroy();
  socket.destroy();
  return { refused, synced };
}

/**
 * A client outside the browser that holds a real session of `page` and speaks the protocol of the
 * service directly, so nothing in the editor stops what it sends (SEC-546).
 */
async function hostileClient(page: Page, pageId: string) {
  const doc = new Y.Doc();
  const socket = new HocuspocusProviderWebsocket({
    url: `ws://localhost:8080/collab?page=${pageId}&level=2`,
    WebSocketPolyfill: await sessionSocket(page),
  });
  const provider = new HocuspocusProvider({
    websocketProvider: socket,
    name: pageId,
    document: doc,
    token: 'session',
  });
  // A socket made outside the provider is not joined by itself.
  provider.attach();
  await expect.poll(() => provider.isSynced, SYNC).toBe(true);
  return {
    doc,
    json: () => sharedJSON(doc),
    pose: (user: { id: string; name: string }) => provider.setAwarenessField('user', user),
    close: () => {
      provider.destroy();
      socket.destroy();
    },
  };
}

/** The id of the person signed in on `page`. */
async function myId(page: Page): Promise<string> {
  const me = (await (await page.request.get('/api/v1/me')).json()) as { user: { id: string } };
  return me.user.id;
}

/** Leaves what this browser kept of a private text from before the page was edited together. */
async function keepPrivateText(page: Page, id: string, title = 'Shared') {
  await page.evaluate(([key, text]) => localStorage.setItem(key, text), [
    `kenwerk.person.${await myId(page)}.unsaved.${id}`,
    JSON.stringify({
      title,
      document: paragraph('Never saved.'),
      at: new Date().toISOString(),
      saved: Date.now(),
    }),
  ] as const);
}

/** Whether this browser still keeps the text of `keepPrivateText`. */
const keepsPrivateText = (page: Page, id: string) =>
  page.evaluate(
    (of) =>
      Object.entries(localStorage).some(
        ([key, text]) => key.includes(`.unsaved.${of}`) && String(text).includes('Never saved.'),
      ),
    id,
  );

// Longer than the 20 seconds after which a text put back counts as stored.
const STORED = { timeout: 45_000 };

/** Whether the server still has a private draft of the person signed in on `page`. */
const hasPrivateDraft = async (page: Page, id: string) =>
  (await page.request.get(`/api/v1/pages/${id}/draft`)).ok();

/** Makes a private draft, as from before the page was edited together. */
async function makePrivateDraft(page: Page, id: string, title = 'Shared') {
  const draft = await page.request.put(`/api/v1/pages/${id}/draft`, {
    data: { title, document: paragraph('Mine alone.'), base_version: 1 },
  });
  expect(draft.ok(), await draft.text()).toBeTruthy();
}

/** Adds a block that the editor holds and the server refuses, so no store of the shared draft works. */
async function spoilShared(page: Page) {
  await page.evaluate(() => {
    const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
    editor.commands.insertContentAt(editor.state.doc.content.size, {
      type: 'heading',
      attrs: { level: 9 },
      content: [{ type: 'text', text: 'Refused.' }],
    });
  });
}

/** Lets a test cut the line to the service and mend it again. Going offline leaves a socket open. */
async function cuttableLine(page: Page) {
  let isCut = false;
  let closeLine = () => {};
  await page.routeWebSocket(/\/collab\?/, (socket) => {
    if (isCut) return void socket.close();
    const server = socket.connectToServer();
    closeLine = () => {
      void server.close();
      void socket.close();
    };
  });
  return {
    cut: async () => {
      isCut = true;
      closeLine();
      await expect(page.getByText('Offline. Keep this page open')).toBeVisible(SYNC);
    },
    mend: () => {
      isCut = false;
    },
  };
}

const useDraftButton = (page: Page) => page.getByRole('button', { name: 'Use it for everyone' });

const putBackButton = (page: Page) => page.getByRole('button', { name: 'Put it back' });

/**
 * Ids of proposals, as a browser makes them: new for each test, because an id stays with its page
 * for good, and the server refuses a page that names another page's proposal.
 */
function newProposalIds(): (n: number) => string {
  const made = new Map<number, string>();
  return (n) => {
    const id = made.get(n) ?? crypto.randomUUID();
    made.set(n, id);
    return id;
  };
}

/** The words of the editor of `page`, without the names that mark where other people are. */
const editorText = (page: Page) =>
  page.evaluate(() =>
    (document.querySelector('.prose.editing') as unknown as { editor: Editor }).editor.getText(),
  );

/** The text of the editor of `page` as JSON, as its schema holds it. */
const editorJSON = (page: Page) =>
  page.evaluate(() =>
    (document.querySelector('.prose.editing') as unknown as { editor: Editor }).editor.getJSON(),
  );

/** The kind and the text of every top block, so that text in the wrong block shows. */
const editorBlocks = (page: Page) =>
  page.evaluate(() => {
    const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
    return editor.state.doc.children.map((block) => `${block.type.name}: ${block.textContent}`);
  });

/** Puts a whole text into the shared draft from the editor of `page`. */
async function replaceText(page: Page, doc: unknown) {
  await page.evaluate((json) => {
    (document.querySelector('.prose.editing') as unknown as { editor: Editor }).editor.commands.setContent(
      json as never,
    );
  }, doc);
}

/** Turns on Suggest changes, which folds into More tools where the row is narrow. */
async function startSuggesting(page: Page) {
  const row = page.getByRole('toolbar', { name: 'Formatting' });
  const more = row.getByRole('button', { name: 'More tools' });
  if (await more.isVisible()) await more.click();
  const tool = row.getByRole('button', { name: 'Suggest changes' });
  await tool.click();
  await expect(tool).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.edit-bar').getByText('Suggesting', { exact: true })).toBeVisible();
}

/** Leaves the editor of every person, so the service stores the shared draft and lets it go. */
async function everyoneLeaves(pages: Page[]) {
  // The service stores within two seconds of the last change, and before it lets a document go.
  await pages[0]?.waitForTimeout(3000);
  for (const p of pages) await p.goto('/');
  await pages[0]?.waitForTimeout(2000);
}

test.describe('editing together', () => {
  let target = '';
  let spaceId = '';
  let colleagueId = '';
  let colleagueEmail = '';

  test.beforeEach(async ({ browser, page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Together');
    spaceId = space.id;
    colleagueEmail = `${unique('colleague')}@example.com`;
    colleagueId = await createUser(browser, colleagueEmail);
    await grant(page, space.id, { type: 'user', id: colleagueId }, EDITOR);
    target = await publishedPage(page, space.id, 'Shared', 'Start.');
    await needsEditingService(page, target);
  });

  const privateDraftOffer = (page: Page) => page.getByText('You have a private draft from before.');

  test('a new page with a text of its own, such as from a template, opens with that text', async ({
    page,
  }) => {
    const made = await page.request.post('/api/v1/pages', { data: { space_id: spaceId, title: 'Agenda' } });
    expect(made.ok(), await made.text()).toBeTruthy();
    const { id } = (await made.json()) as { id: string };
    const draft = await page.request.put(`/api/v1/pages/${id}/draft`, {
      data: { title: 'Agenda', document: paragraph('From the template.'), base_version: 0 },
    });
    expect(draft.ok(), await draft.text()).toBeTruthy();
    await openEditor(page, id);
    await expect(editorOf(page)).toHaveText('From the template.');
    await expect(privateDraftOffer(page)).toHaveCount(0);
    await typeAtEnd(page, ' And typed.');
    // Longer than the service waits before it stores.
    await page.waitForTimeout(3000);
    await page.reload();
    await expect(editorOf(page)).toHaveText('From the template. And typed.', SYNC);
    await expect(privateDraftOffer(page)).toHaveCount(0);
    await publishFromEditor(page);
    await published(page);
    expect(await publishedText(page, id)).toContain('From the template. And typed.');
    expect((await page.request.get(`/api/v1/pages/${id}/draft`)).status()).toBe(404);
  });

  test('a private draft of a published page is offered, and does not fill the shared one', async ({
    page,
  }) => {
    const draft = await page.request.put(`/api/v1/pages/${target}/draft`, {
      data: { title: 'Shared', document: paragraph('Mine alone.'), base_version: 1 },
    });
    expect(draft.ok(), await draft.text()).toBeTruthy();
    await openEditor(page, target);
    await expect(editorOf(page)).toHaveText('Start.');
    await expect(privateDraftOffer(page)).toBeVisible();
    await page.getByRole('button', { name: 'Use it for everyone' }).click();
    await expect(editorOf(page)).toHaveText('Mine alone.');
  });

  test('publishing the shared draft leaves a private draft, which stays offered', async ({ page }) => {
    await makePrivateDraft(page, target);
    await openEditor(page, target);
    await expect(privateDraftOffer(page)).toBeVisible();
    await typeAtEnd(page, ' Together.');
    await publishFromEditor(page);
    await published(page);
    expect(await publishedText(page, target)).toContain('Start. Together.');
    expect(await hasPrivateDraft(page, target)).toBe(true);
    await openEditor(page, target);
    await expect(privateDraftOffer(page)).toBeVisible();
  });

  test('subscript and superscript are kept in the shared draft and published', async ({ page }) => {
    await openEditor(page, target);
    await typeAtEnd(page, ' H');
    await page.keyboard.press('Control+,');
    await page.keyboard.type('2');
    await page.keyboard.press('Control+,');
    await page.keyboard.type('O and m');
    await page.keyboard.press('Control+.');
    await page.keyboard.type('3');
    await expect(editorOf(page).locator('sub')).toHaveText('2');
    await expect(editorOf(page).locator('sup')).toHaveText('3');
    await everyoneLeaves([page]);
    await openEditor(page, target);
    await expect(editorOf(page)).toHaveText('Start. H2O and m3', SYNC);
    await expect(editorOf(page).locator('sub')).toHaveText('2');
    await expect(editorOf(page).locator('sup')).toHaveText('3');
    await publishFromEditor(page);
    await published(page);
    const text = await publishedText(page, target);
    expect(text).toContain('"type":"subscript"');
    expect(text).toContain('"type":"superscript"');
  });
  test('two people type in one line, each sees the other, and nothing is lost', async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await expect(page.getByText('one shared draft')).toBeVisible();
    await typeAtEnd(page, ' Mine.');
    await expect(editorOf(colleague)).toContainText('Start. Mine.', SYNC);
    await typeAtEnd(colleague, ' Theirs.');
    await expect(editorOf(page)).toContainText('Start. Mine. Theirs.', SYNC);
    await expect(page.locator('.collab-caret-name')).toBeVisible(SYNC);
    await expect(page.getByRole('button', { name: /^Go to / })).toBeVisible(SYNC);
    await colleague.context().close();
  });

  test('two people type in one code block, one empties it, and nothing goes elsewhere', async ({
    browser,
    page,
  }) => {
    await openEditor(page, target);
    await typeAtEnd(page, '');
    await page.keyboard.press('Enter');
    await page.keyboard.type('/Code block');
    await page
      .getByRole('option', { name: /^Code block/ })
      .first()
      .click();
    await page.keyboard.type('mine');
    const other = await asPerson(browser, colleagueEmail);
    await openEditor(other, target);
    const code = editorOf(other).locator('pre');
    await expect(code).toContainText('mine', SYNC);
    // The cursor of the first person stands in the block all the time.
    await expect(code.locator('.collab-caret')).toBeVisible(SYNC);
    await code.getByText('mine').click();
    await other.keyboard.press('End');
    await other.keyboard.type(' too');
    for (const letter of 'mine too') {
      await other.keyboard.press('Backspace');
      expect(await editorText(other), `after taking back “${letter}”`).toContain('Start.');
    }
    await other.keyboard.type('kept');
    // An empty paragraph always follows a code block that comes last.
    const blocks = ['paragraph: Start.', 'codeBlock: kept', 'paragraph: '];
    for (const each of [other, page]) await expect.poll(() => editorBlocks(each), SYNC).toEqual(blocks);
    await publishFromEditor(other);
    await published(other);
    expect(await publishedText(page, target)).toContain('"text":"kept"');
  });
  test('undo takes back only your own work', async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await typeAtEnd(page, ' Mine.');
    await expect(editorOf(colleague)).toContainText('Mine.', SYNC);
    await typeAtEnd(colleague, ' Theirs.');
    await expect(editorOf(page)).toContainText('Theirs.', SYNC);
    await page.locator('.prose.editing').click();
    await page.keyboard.press('Control+z');
    await expect(editorOf(page)).not.toContainText('Mine.', SYNC);
    await expect(editorOf(page)).toContainText('Theirs.');
    await colleague.context().close();
  });

  test("one person's change does not light another person's Undo (EDT-170)", async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    const undoOf = (who: Page) =>
      who.getByRole('toolbar', { name: 'Formatting' }).getByRole('button', { name: 'Undo', exact: true });
    await expect(undoOf(colleague)).toHaveAttribute('aria-disabled', 'true');
    await typeAtEnd(page, ' Mine.');
    await expect(editorOf(colleague)).toContainText('Mine.', SYNC);
    await expect(undoOf(page)).not.toHaveAttribute('aria-disabled', 'true');
    await expect(undoOf(colleague)).toHaveAttribute('aria-disabled', 'true');
    await colleague.context().close();
  });

  test('restoring a version from History reaches the other person, and Undo takes it back', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await typeAtEnd(page, ' Mine.');
    await expect(editorOf(colleague)).toContainText('Start. Mine.', SYNC);
    await page.getByRole('toolbar', { name: 'Formatting' }).getByRole('button', { name: 'History' }).click();
    const panel = page.getByRole('complementary', { name: 'History' });
    await panel.getByRole('button', { name: /^Version 1/ }).click();
    await panel.getByRole('button', { name: 'Restore into the draft' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'in the shared draft now' })).toBeVisible();
    await expect(editorOf(colleague)).not.toContainText('Mine.', SYNC);
    await page.keyboard.press('Control+z');
    await expect(editorOf(colleague)).toContainText('Start. Mine.', SYNC);
    await colleague.context().close();
  });

  test('typing offline merges on return', async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await colleague.context().setOffline(true);
    await typeAtEnd(colleague, ' Offline.');
    await typeAtEnd(page, ' Online.');
    await colleague.context().setOffline(false);
    await expect(editorOf(page)).toContainText('Offline.', { timeout: 30_000 });
    await expect(editorOf(colleague)).toContainText('Online.', { timeout: 30_000 });
    await colleague.context().close();
  });

  test('text typed offline does not go to the next person who signs in', async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    // Going offline leaves an open socket open, so the test cuts it.
    let sockets = 0;
    let isCut = false;
    let cut = () => {};
    await colleague.routeWebSocket(/\/collab\?/, (socket) => {
      sockets += 1;
      if (isCut) return void socket.close();
      const server = socket.connectToServer();
      cut = () => {
        isCut = true;
        void server.close();
        void socket.close();
      };
    });
    await openEditor(page, target);
    await openEditor(colleague, target);
    await colleague.context().setOffline(true);
    cut();
    await expect(colleague.getByText('Offline. Keep this page open')).toBeVisible(SYNC);
    await typeAtEnd(colleague, ' Not for the next.');
    // Outside the browser, so it works while the tab is offline; the cookie is the browser's.
    const signedIn = await colleague.context().request.post('/api/v1/auth/login', { data: ADMIN });
    expect(signedIn.ok(), await signedIn.text()).toBeTruthy();
    isCut = false;
    await colleague.context().setOffline(false);
    const notice = colleague.getByRole('dialog', { name: 'Someone else signed in on this browser' });
    await expect(notice).toBeVisible({ timeout: 45_000 });
    const tried = sockets;
    // Longer than the wait between two attempts to connect.
    await colleague.waitForTimeout(5_000);
    expect(sockets, 'attempts to connect after the refusal').toBe(tried);
    await expect(editorOf(page)).not.toContainText('Not for the next.');
    await colleague.context().close();
  });

  test('signing in again as the same person keeps the editor open', async ({ browser, page }) => {
    // The service asks about every connection once a minute, and then the session before is over.
    test.setTimeout(150_000);
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    const again = colleague.waitForEvent('websocket', { timeout: 90_000 });
    const signedIn = await colleague
      .context()
      .request.post('/api/v1/auth/login', { data: { email: colleagueEmail, password: PASSWORD } });
    expect(signedIn.ok(), await signedIn.text()).toBeTruthy();
    await again;
    await expect(colleague.getByText('Saved for everyone')).toBeVisible(SYNC);
    await typeAtEnd(colleague, ' Still here.');
    await expect(editorOf(page)).toContainText('Still here.', SYNC);
    await colleague.context().close();
  });

  test('someone who loses the right to edit is removed at once', async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(colleague, target);
    await grant(page, spaceId, { type: 'user', id: colleagueId }, ['space.view']);
    await expect(colleague.getByText('You can no longer edit this page.')).toBeVisible({ timeout: 20_000 });
    await colleague.context().close();
  });

  test('a socket opened for one page cannot join the document of another', async ({ page }) => {
    const other = await publishedPage(page, spaceId, 'Elsewhere', 'Other text.');
    expect(await joinThroughAnotherPage(page, target, other)).toEqual({ refused: true, synced: false });
    expect(await joinThroughAnotherPage(page, other, other)).toEqual({ refused: false, synced: true });
  });

  test('a published version names everyone who took part', async ({ browser, page }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await typeAtEnd(colleague, ' Theirs.');
    await expect(editorOf(page)).toContainText('Theirs.', SYNC);
    // The service stores after a moment, and the list of authors comes with it.
    await page.waitForTimeout(3000);
    // Editing together there is no draft of one person to throw away, and Invite sits with the people.
    await expect(page.locator('.edit-strip-end').getByRole('button', { name: 'Invite' })).toBeVisible();
    await page.getByRole('button', { name: 'Publish…', exact: true }).click();
    const step = page.getByRole('dialog', { name: 'Publish', exact: true });
    await expect(step.getByRole('button', { name: /Discard draft|Revert to published/ })).toHaveCount(0);
    await page.keyboard.press('Escape');
    await publishFromEditor(page);
    await expect(page.getByRole('heading', { name: 'Shared' })).toBeVisible(SYNC);
    await expect(page.getByText('Start. Theirs.')).toBeVisible();
    const res = await page.request.get(`/api/v1/pages/${target}/version-authors`);
    const { authors } = (await res.json()) as { authors: Record<string, string[]> };
    expect(authors['2']?.length).toBe(2);
    await colleague.context().close();
  });

  test('what a hostile client sends past the gate never reaches a colleague, the draft or the page', async ({
    browser,
    page,
  }) => {
    const hostilePattern = /"(script|iframe)"|onerror|javascript:/;
    const colleague = await asPerson(browser, colleagueEmail);
    let alerted = false;
    colleague.on('dialog', async (d) => {
      alerted = true;
      await d.dismiss();
    });
    await openEditor(colleague, target);

    // A client that speaks the protocol itself, with a valid session, and skips every rule of the editor.
    const hostile = await hostileClient(page, target);
    // It poses as someone else first. Its cursor and its changes travel the same socket, in order.
    hostile.pose({ id: 'someone-else', name: 'Posing Name' });
    const words = new Y.XmlText();
    const link = new Y.XmlElement('paragraph');
    link.insert(0, [words]);
    const script = new Y.XmlElement('script');
    script.insert(0, [new Y.XmlText('alert(1)')]);
    const frame = new Y.XmlElement('iframe');
    frame.setAttribute('src', 'https://example.org/');
    const image = new Y.XmlElement('image');
    image.setAttribute('src', 'x');
    image.setAttribute('onerror', 'alert(1)');
    hostile.doc.transact(() => {
      hostile.doc.getXmlFragment('default').insert(0, [script, frame, image, link]);
      words.insert(0, 'click me', { link: { href: 'javascript:alert(1)' } });
    });

    await expect(editorOf(colleague)).toContainText('click me', SYNC);
    await expect(editorOf(colleague).locator('script, iframe, [onerror]')).toHaveCount(0);
    await expect(editorOf(colleague).locator('a[href^="javascript"]')).toHaveCount(0);
    expect(alerted).toBe(false);

    // The name a colleague sees is the one the session proved (SEC-544).
    const present = () =>
      colleague
        .locator('.presence button')
        .evaluateAll((buttons) => buttons.map((b) => b.getAttribute('aria-label')));
    await expect.poll(present, SYNC).toHaveLength(1);
    expect(await present()).not.toContain('Go to Posing Name');

    // The colleague's editor removes what its schema cannot hold, and the service keeps only what passes the gate.
    await expect.poll(() => JSON.stringify(hostile.json()), { timeout: 30_000 }).not.toMatch(hostilePattern);
    hostile.close();

    // The cleaned shared document passes the server's gate, so the draft is stored again for everyone.
    await typeAtEnd(colleague, ' After.');
    await expect(colleague.getByText('Saved for everyone')).toBeVisible(SYNC);

    // The image the hostile client left has no attachment, so the gate refuses to publish it, and says why.
    await publishFromEditor(colleague);
    await expect(colleague.getByRole('alert')).toContainText('images must point to an attachment', SYNC);
    const published = await page.request.get(`/api/v1/pages/${target}`);
    expect(JSON.stringify(await published.json())).not.toMatch(hostilePattern);
    expect(alerted).toBe(false);
    await colleague.context().close();
  });

  test('Publish asks before it replaces a version published through the API while the draft is open (spec 106)', async ({
    page,
  }) => {
    await openEditor(page, target);
    await typeAtEnd(page, ' Typed.');
    await publishOutside(page, target, 1, 'From the API.');
    await publishFromEditor(page);
    const conflict = conflictOf(page);
    await expect(conflict).toBeVisible(SYNC);
    expect(await publishedText(page, target)).toContain('From the API.');
    // Publishing anyway stays the person's choice, and then the shared draft is what is published.
    await conflict.getByRole('button', { name: 'Publish anyway' }).click();
    await expect(page.getByText('Start. Typed.')).toBeVisible(SYNC);
  });

  test('Publish asks before it replaces a version restored from the history (spec 106)', async ({ page }) => {
    await publishOutside(page, target, 1, 'Second.');
    await openEditor(page, target);
    await typeAtEnd(page, ' Typed.');
    const restored = await page.request.post(`/api/v1/pages/${target}/versions/1/restore`);
    expect(restored.ok(), await restored.text()).toBeTruthy();
    await publishFromEditor(page);
    await expect(conflictOf(page)).toBeVisible(SYNC);
    expect(await publishedText(page, target)).toContain('Start.');
    await conflictOf(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(editorOf(page)).toContainText('Second. Typed.');
  });

  test('a ticked task is not published over by a shared draft opened again later (spec 106)', async ({
    page,
  }) => {
    const task = (checked: boolean) => ({
      type: 'doc',
      content: [
        {
          type: 'taskList',
          content: [
            {
              type: 'taskItem',
              attrs: { checked },
              content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Book the room' }] }],
            },
          ],
        },
        { type: 'paragraph', content: [{ type: 'text', text: 'Notes.' }] },
      ],
    });
    const withTask = await page.request.post(`/api/v1/pages/${target}/publish`, {
      data: { title: 'Shared', document: task(false), base_version: 1 },
    });
    expect(withTask.ok(), await withTask.text()).toBeTruthy();

    // Publishing the shared draft itself asks nothing: nobody published in between.
    await openEditor(page, target);
    await typeAtEnd(page, ' First.');
    await publishFromEditor(page);
    await expect(page.getByRole('heading', { name: 'Shared' })).toBeVisible(SYNC);
    await expect(page.getByText('Notes. First.')).toBeVisible();

    const mine = await page.request.get('/api/v1/me/tasks?tab=created');
    const { tasks } = (await mine.json()) as { tasks: { id: string; page_id: string }[] };
    const tick = tasks.find((t) => t.page_id === target);
    expect(tick).toBeDefined();
    const ticked = await page.request.post(`/api/v1/tasks/${tick?.id}/done`, { data: { done: true } });
    expect(ticked.ok(), await ticked.text()).toBeTruthy();

    // The shared draft still holds the task unticked; the page it was opened from does not.
    await openEditor(page, target);
    await typeAtEnd(page, ' Second.');
    await publishFromEditor(page);
    await expect(conflictOf(page)).toBeVisible(SYNC);
    expect(await publishedText(page, target)).toContain('"checked":true');
  });

  test('publishing the shared draft again after leaving it asks nothing (spec 106)', async ({ page }) => {
    await openEditor(page, target);
    await typeAtEnd(page, ' First.');
    await publishFromEditor(page);
    await published(page);
    await expect(page.getByText('Start. First.')).toBeVisible(SYNC);
    // Alone in the draft: the version this publish made must reach the service as the tab leaves.
    await openEditor(page, target);
    await typeAtEnd(page, ' Second.');
    await publishFromEditor(page);
    await published(page);
    await expect(page.getByText('Start. First. Second.')).toBeVisible(SYNC);
    await expect(conflictOf(page)).toHaveCount(0);
  });

  test('leaving while a publish is unanswered notes its version, and the answer does not pull the person back (spec 106)', async ({
    page,
  }) => {
    await openEditor(page, target);
    await typeAtEnd(page, ' First.');
    const held = await holdPublish(page, target);
    await publishFromEditor(page);
    await held.made;
    await page.getByRole('link', { name: 'Your tasks' }).click();
    await expect(page).toHaveURL(/\/tasks\b/);
    const answered = page.waitForResponse((res) => res.url().includes(`/pages/${target}/publish`));
    held.answer();
    await answered;
    // Longer than the editor took to go to the page when it still did.
    await page.waitForTimeout(2000);
    await expect(page).toHaveURL(/\/tasks\b/);
    await page.unrouteAll();
    await openEditor(page, target);
    await typeAtEnd(page, ' Second.');
    await publishFromEditor(page);
    await published(page);
    await expect(conflictOf(page)).toHaveCount(0);
    expect(await publishedText(page, target)).toContain('Start. First. Second.');
  });

  test('reloading while a publish is unanswered makes the next publish of nobody a conflict (spec 106, D15)', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(colleague, target);
    await openEditor(page, target);
    await typeAtEnd(page, ' First.');
    await expect(editorOf(colleague)).toContainText('First.', SYNC);
    const held = await holdPublish(page, target);
    await publishFromEditor(page);
    await held.made;
    // The answer never reaches the browser that asked.
    await page.reload();
    await page.unrouteAll();
    await expect(editorOf(page)).toContainText('First.', SYNC);

    await typeAtEnd(colleague, ' Second.');
    await publishFromEditor(colleague);
    await published(colleague);
    await expect(conflictOf(colleague)).toHaveCount(0);
    expect(await publishedText(page, target)).toContain('Start. First. Second.');
    await colleague.context().close();
  });

  test('a colleague publishing the shared draft is not a conflict for the other person (spec 106)', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await typeAtEnd(colleague, ' Theirs.');
    await expect(editorOf(page)).toContainText('Theirs.', SYNC);
    await publishFromEditor(page);
    await expect(page.getByRole('heading', { name: 'Shared' })).toBeVisible(SYNC);
    await typeAtEnd(colleague, ' More.');
    await publishFromEditor(colleague);
    await expect(colleague.getByRole('heading', { name: 'Shared' })).toBeVisible(SYNC);
    await expect(conflictOf(colleague)).toHaveCount(0);
    await expect(colleague.getByText('Start. Theirs. More.')).toBeVisible();
    await colleague.context().close();
  });

  test('a publish of the shared draft that fails after leaving says so, and starts no private draft', async ({
    page,
  }) => {
    await publishedPage(page, spaceId, 'Elsewhere', 'x');
    await openEditor(page, target);
    await typeAtEnd(page, ' Typed.');
    const publish = await holdFailingPublish(page, target);
    await publishFromEditor(page);
    await publish.asked;
    await page.getByRole('navigation', { name: 'Pages' }).getByRole('link', { name: 'Elsewhere' }).click();
    await expect(page.getByRole('heading', { name: 'Elsewhere' })).toBeVisible();
    publish.fail();
    await expect(page.getByText('The page was not published. Your text is kept.')).toBeVisible(SYNC);
    await page.getByRole('button', { name: 'Back to the editor' }).click();
    await expect(editorOf(page)).toHaveText('Start. Typed.', SYNC);
    expect((await page.request.get(`/api/v1/pages/${target}/draft`)).status()).toBe(404);
  });

  test('a private text that was never saved stays offered after Ctrl+S, a refused publish and leaving', async ({
    page,
  }) => {
    await publishedPage(page, spaceId, 'Elsewhere', 'x');
    const elsewhere = page
      .getByRole('navigation', { name: 'Pages' })
      .getByRole('link', { name: 'Elsewhere' })
      .first();
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    const offer = page.getByRole('button', { name: 'Put it back' });
    await openEditor(page, target);
    await expect(offer).toBeVisible();
    await typeAtEnd(page, ' Typed.');
    await page.keyboard.press('Control+s');
    const publish = await holdFailingPublish(page, target);
    await publishFromEditor(page);
    await publish.asked;
    publish.fail();
    await expect(page.getByRole('alert')).toBeVisible(SYNC);
    await elsewhere.click();
    await expect(page.getByRole('heading', { name: 'Elsewhere' })).toBeVisible();
    await openEditor(page, target);
    await expect(offer).toBeVisible();
  });

  test('a private text put back is in the editor before a publish holds it', async ({ page }) => {
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    await openEditor(page, target);
    await page.getByRole('button', { name: 'Put it back' }).click();
    await expect(page.getByRole('button', { name: 'Put it back' })).toHaveCount(0);
    await expect(editorOf(page)).toBeVisible();
    const shown = await editorOf(page).innerText();
    await publishFromEditor(page);
    await published(page);
    const readers = await publishedText(page, target);
    // Both in one answer, so a failure tells which text readers got.
    expect({ shown: shown.trim(), readersGetIt: readers.includes('Never saved.') }).toEqual({
      shown: 'Never saved.',
      readersGetIt: true,
    });
  });

  test('a private text put back reaches the other person, and Undo takes it back and offers it again', async ({
    browser,
    page,
  }) => {
    test.setTimeout(150_000);
    const colleague = await asPerson(browser, colleagueEmail);
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target, 'Kept title');
    await openEditor(page, target);
    await openEditor(colleague, target);
    await typeAtEnd(page, ' Mine.');
    await expect.poll(() => editorText(colleague), SYNC).toBe('Start. Mine.');
    const title = colleague.getByRole('textbox', { name: 'Title' });
    const message = page.getByRole('status').filter({ hasText: 'in the shared draft now' });

    await putBackButton(page).click();
    await expect(message).toBeVisible();
    await expect(putBackButton(page)).toHaveCount(0);
    await expect.poll(() => editorText(colleague), SYNC).toBe('Never saved.');
    await expect(title).toHaveValue('Kept title');
    await message.getByRole('button', { name: 'Undo' }).click();
    await expect.poll(() => editorText(colleague), SYNC).toBe('Start. Mine.');
    await expect(title).toHaveValue('Shared');
    await expect(putBackButton(page)).toBeVisible();

    // The keyboard does the same, also after the text is stored.
    await putBackButton(page).click();
    await expect.poll(() => editorText(colleague), SYNC).toBe('Never saved.');
    await expect.poll(() => keepsPrivateText(page, target), STORED).toBe(false);
    await page.keyboard.press('Control+z');
    await expect.poll(() => editorText(colleague), SYNC).toBe('Start. Mine.');
    await expect(putBackButton(page)).toBeVisible();
    await openEditor(page, target);
    await expect(putBackButton(page)).toBeVisible();
    await publishFromEditor(page);
    await published(page);
    const readers = await publishedText(page, target);
    expect(readers).toContain('Mine.');
    expect(readers).not.toContain('Never saved.');
    await colleague.context().close();
  });

  test('a private text put back is not offered at the next visit, once it is stored', async ({ page }) => {
    test.setTimeout(120_000);
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    await openEditor(page, target);
    await putBackButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Never saved.');
    await expect.poll(() => keepsPrivateText(page, target), STORED).toBe(false);
    await openEditor(page, target);
    await expect.poll(() => editorText(page)).toBe('Never saved.');
    await expect(putBackButton(page)).toHaveCount(0);
  });

  test('a private text put back while the line is down is offered again after leaving', async ({ page }) => {
    const line = await cuttableLine(page);
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    await openEditor(page, target);
    await line.cut();
    await putBackButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Never saved.');
    await expect(putBackButton(page)).toHaveCount(0);
    // Still down while the tab leaves, so the words have no way to the service.
    await page.goto('/');
    line.mend();
    await openEditor(page, target);
    await expect.poll(() => editorText(page)).toBe('Start.');
    await expect(putBackButton(page)).toBeVisible();
  });

  test('a private text put back is offered again when the shared draft could not be stored', async ({
    page,
  }) => {
    test.setTimeout(150_000);
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    await openEditor(page, target);
    await putBackButton(page).click();
    await spoilShared(page);
    await expect(putBackButton(page)).toHaveCount(0);
    await expect(page.getByText('Saved for everyone')).toBeVisible(SYNC);
    // Longer than the text needs to count as stored.
    await page.waitForTimeout(25_000);
    await everyoneLeaves([page]);
    await openEditor(page, target);
    await expect.poll(() => editorText(page)).toBe('Start.');
    await expect(putBackButton(page)).toBeVisible();
  });

  test('a private draft used for everyone reaches the other person, and Undo leaves the person with it', async ({
    browser,
    page,
  }) => {
    test.setTimeout(150_000);
    const colleague = await asPerson(browser, colleagueEmail);
    await makePrivateDraft(page, target, 'Draft title');
    await openEditor(page, target);
    await openEditor(colleague, target);
    const title = colleague.getByRole('textbox', { name: 'Title' });
    const message = page.getByRole('status').filter({ hasText: 'in the shared draft now' });

    await useDraftButton(page).click();
    await expect.poll(() => editorText(colleague), SYNC).toBe('Mine alone.');
    await expect(title).toHaveValue('Draft title');
    await expect(privateDraftOffer(page)).toHaveCount(0);
    expect(await hasPrivateDraft(page, target)).toBe(true);
    await message.getByRole('button', { name: 'Undo' }).click();
    await expect.poll(() => editorText(colleague), SYNC).toBe('Start.');
    await expect(title).toHaveValue('Shared');
    await expect(privateDraftOffer(page)).toBeVisible();

    // The draft goes once the shared one is stored, and Undo after that brings it back.
    await useDraftButton(page).click();
    await expect.poll(() => hasPrivateDraft(page, target), STORED).toBe(false);
    await editorOf(page).click();
    await page.keyboard.press('Control+z');
    await expect.poll(() => editorText(colleague), SYNC).toBe('Start.');
    await expect.poll(() => hasPrivateDraft(page, target), SYNC).toBe(true);
    await openEditor(page, target);
    await expect(privateDraftOffer(page)).toBeVisible();
    await colleague.context().close();
  });

  test('a private draft that the server does not take back after Undo stays offered in this browser', async ({
    page,
  }) => {
    test.setTimeout(150_000);
    await makePrivateDraft(page, target);
    await openEditor(page, target);
    await useDraftButton(page).click();
    await expect.poll(() => hasPrivateDraft(page, target), STORED).toBe(false);
    await page.route(`**/api/v1/pages/${target}/draft*`, (route) =>
      route.request().method() === 'PUT' ? route.fulfill({ status: 500, json: {} }) : route.fallback(),
    );
    await editorOf(page).click();
    await page.keyboard.press('Control+z');
    await expect.poll(() => editorText(page)).toBe('Start.');
    await expect(putBackButton(page)).toBeVisible();
    // A start of the app removes copies that are too old, or that do not say how old they are.
    await openEditor(page, target);
    await putBackButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Mine alone.');
  });

  test('a private text put back stays kept when another text takes its place', async ({ page }) => {
    test.setTimeout(150_000);
    await makePrivateDraft(page, target);
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    await openEditor(page, target);
    await putBackButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Never saved.');
    await useDraftButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Mine alone.');
    // The second text is stored by now, and so would the first one be.
    await expect.poll(() => hasPrivateDraft(page, target), STORED).toBe(false);
    await openEditor(page, target);
    await expect.poll(() => editorText(page)).toBe('Mine alone.');
    await expect(putBackButton(page)).toBeVisible();
  });

  test('a private draft used while the line is down is offered again after leaving', async ({ page }) => {
    const line = await cuttableLine(page);
    await makePrivateDraft(page, target);
    await openEditor(page, target);
    await line.cut();
    await useDraftButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Mine alone.');
    await expect(privateDraftOffer(page)).toHaveCount(0);
    await page.goto('/');
    line.mend();
    await openEditor(page, target);
    await expect.poll(() => editorText(page)).toBe('Start.');
    await expect(privateDraftOffer(page)).toBeVisible();
  });

  test('a private draft used for everyone is offered again when the shared draft could not be stored', async ({
    page,
  }) => {
    test.setTimeout(150_000);
    await makePrivateDraft(page, target);
    await openEditor(page, target);
    await useDraftButton(page).click();
    await spoilShared(page);
    await expect(privateDraftOffer(page)).toHaveCount(0);
    // Longer than the text needs to count as stored.
    await page.waitForTimeout(25_000);
    await everyoneLeaves([page]);
    await openEditor(page, target);
    await expect.poll(() => editorText(page)).toBe('Start.');
    await expect(privateDraftOffer(page)).toBeVisible();
  });

  test('a private text put back on an empty page is in the editor before a publish holds it', async ({
    page,
  }) => {
    const emptied = await page.request.post(`/api/v1/pages/${target}/publish`, {
      data: { title: 'Shared', document: { type: 'doc', content: [{ type: 'paragraph' }] }, base_version: 1 },
    });
    expect(emptied.ok(), await emptied.text()).toBeTruthy();
    await page.goto(`/pages/${target}`);
    await keepPrivateText(page, target);
    await openEditor(page, target);
    await putBackButton(page).click();
    await expect.poll(() => editorText(page)).toBe('Never saved.');
    await publishFromEditor(page);
    await published(page);
    expect(await publishedText(page, target)).toContain('Never saved.');
    // A publish stores the text as well, so it is not offered any more.
    await openEditor(page, target);
    await expect(putBackButton(page)).toHaveCount(0);
  });

  test('a publish that fails for another reason leaves no private draft beside the shared one (spec 106)', async ({
    page,
  }) => {
    await openEditor(page, target);
    await typeAtEnd(page, ' Typed.');
    const drafts: string[] = [];
    page.on('request', (r) => {
      if (r.method() === 'PUT' && r.url().includes(`/pages/${target}/draft`)) drafts.push(r.url());
    });
    await page.route(`**/api/v1/pages/${target}/publish*`, (route) =>
      route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Something went wrong.' } } }),
    );
    await publishFromEditor(page);
    await expect(page.getByRole('alert')).toBeVisible(SYNC);
    await page.locator('.edit-close').click();
    await expect(page.getByRole('heading', { name: 'Shared' })).toBeVisible(SYNC);
    expect(drafts).toEqual([]);
    const draft = await page.request.get(`/api/v1/pages/${target}/draft`);
    expect(draft.status()).toBe(404);
  });

  test('a scheduled publish publishes what was typed together, with the version the draft noted (spec 106, D8)', async ({
    page,
  }) => {
    // The task that publishes what is due runs once a minute.
    test.setTimeout(240_000);
    await openEditor(page, target);
    await typeAtEnd(page, ' Scheduled.');
    // The service stores after a moment, with the text and the version the draft noted.
    await page.waitForTimeout(3000);
    const at = new Date(Date.now() + 2000).toISOString();
    const scheduled = await page.request.put(`/api/v1/pages/${target}/schedule`, {
      data: { at, silent: true },
    });
    expect(scheduled.ok(), await scheduled.text()).toBeTruthy();
    await expect
      .poll(() => publishedText(page, target), { timeout: 200_000, intervals: [5000] })
      .toContain('Start. Scheduled.');
    // That version came from this draft, so publishing it by hand asks nothing (D15).
    await typeAtEnd(page, ' By hand.');
    await publishFromEditor(page);
    await published(page);
    expect(await publishedText(page, target)).toContain('Start. Scheduled. By hand.');
  });

  // Spec 105, wave SG2: the spike of gate G1. Nothing in the editor makes a proposal yet, so each
  // test puts one into the shared draft from a person's own editor, in one step as the rewriting
  // of wave SG3 will, and proves that the format travels, is stored and is decided.

  test('proposal marks on text survive typing by two people and a store (spec 105, spike a)', async ({
    browser,
    page,
  }) => {
    const me = await myId(page);
    const proposalId = newProposalIds();
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    await page.evaluate(
      ({ by, replaced, formatted }) => {
        const { state, view } = (document.querySelector('.prose.editing') as unknown as { editor: Editor })
          .editor;
        const { marks } = state.schema;
        const tr = state.tr;
        // "Start." is 1 to 7: "Start" is proposed to become "Begin", and the full stop bold.
        tr.addMark(1, 6, marks.proposedDeletion!.create({ id: replaced, by }));
        tr.insert(6, state.schema.text('Begin', [marks.proposedInsertion!.create({ id: replaced, by })]));
        tr.addMark(11, 12, marks.proposedFormat!.create({ id: formatted, by, was: [] }));
        tr.addMark(11, 12, marks.bold!.create());
        view.dispatch(tr);
      },
      { by: me, replaced: proposalId(1), formatted: proposalId(2) },
    );
    const seen = editorOf(colleague);
    await expect(seen.locator('del.diff-del')).toHaveText('Start', SYNC);
    await expect(seen.locator('ins.diff-ins')).toHaveText('Begin');
    await expect(seen.locator('.proposal-format')).toHaveText('.');
    // Both type, also right after a proposal: typing at its edge is never part of it.
    await colleague.evaluate(() =>
      (document.querySelector('.prose.editing') as unknown as { editor: Editor }).editor.commands.focus(11),
    );
    // Typing reaches the editor only once it holds the focus.
    await expect(editorOf(colleague)).toBeFocused();
    await colleague.keyboard.type('X');
    await expect(editorOf(colleague)).toContainText('BeginX.', SYNC);
    await typeAtEnd(colleague, ' Theirs.');
    await typeAtEnd(page, ' Mine.');
    await expect(editorOf(page)).toContainText('BeginX.', SYNC);
    await expect(editorOf(page)).toContainText('Mine.', SYNC);
    await expect(editorOf(page)).toContainText('Theirs.', SYNC);
    await expect(editorOf(page).locator('ins.diff-ins')).toHaveText('Begin');
    await expect(editorOf(page).locator('del.diff-del')).toHaveText('Start');
    // The store passed the working gate, so the shared draft comes back from the API with them.
    await everyoneLeaves([page, colleague]);
    await openEditor(page, target);
    await expect(editorOf(page).locator('del.diff-del')).toHaveText('Start', SYNC);
    await expect(editorOf(page).locator('ins.diff-ins')).toHaveText('Begin');
    await expect(editorOf(page).locator('.proposal-format')).toHaveText('.');
    // Readers get none of it.
    expect(await publishedText(page, target)).not.toMatch(/proposed|Begin/);
    await colleague.context().close();
  });

  test('the attribute of a proposal survives on every kind of node, through a store (spec 105, spike b)', async ({
    browser,
    page,
  }) => {
    const me = await myId(page);
    const proposalId = newProposalIds();
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    const on = (change: string, n: number, extra: Record<string, unknown> = {}) => ({
      proposal: { change, id: proposalId(n), by: me, ...extra },
    });
    const text = (t: string) => ({ type: 'text', text: t });
    const marked = {
      type: 'doc',
      content: [
        { type: 'paragraph', attrs: on('insert', 1), content: [text('A new paragraph.')] },
        {
          type: 'bulletList',
          content: [
            {
              type: 'listItem',
              attrs: on('delete', 2),
              content: [{ type: 'paragraph', content: [text('An item.')] }],
            },
          ],
        },
        {
          type: 'table',
          content: [
            {
              type: 'tableRow',
              attrs: on('insert', 3),
              content: [
                {
                  type: 'tableCell',
                  attrs: on('attrs', 4, { was: { attrs: {} } }),
                  content: [{ type: 'paragraph', content: [text('A cell.')] }],
                },
              ],
            },
          ],
        },
        { type: 'image', attrs: { attachment_id: proposalId(90), alt: 'A picture', ...on('delete', 5) } },
        {
          type: 'paragraph',
          content: [text('Ask '), { type: 'mention', attrs: { id: colleagueId, ...on('insert', 6) } }],
        },
      ],
    };
    await replaceText(page, marked);
    const proposalsIn = (json: unknown) => JSON.stringify(json).match(/"change":"\w+"/g) ?? [];
    await expect.poll(async () => proposalsIn(await editorJSON(colleague)).length, SYNC).toBe(6);
    expect(await editorJSON(colleague)).toEqual(await editorJSON(page));
    await expect(editorOf(colleague).locator('[data-proposal="insert"]').first()).toBeVisible();
    await everyoneLeaves([page, colleague]);
    await openEditor(colleague, target);
    await expect.poll(async () => proposalsIn(await editorJSON(colleague)).length, SYNC).toBe(6);
    await colleague.context().close();
  });

  test("one person's Undo takes back their own proposal and nothing else (spec 105, spike c)", async ({
    browser,
    page,
  }) => {
    const me = await myId(page);
    const proposalId = newProposalIds();
    const colleague = await asPerson(browser, colleagueEmail);
    // The colleague fills the new shared draft, so this person's Undo holds only the proposal.
    await openEditor(colleague, target);
    await openEditor(page, target);
    await page.evaluate(
      ({ by, id }) => {
        const { state, view } = (document.querySelector('.prose.editing') as unknown as { editor: Editor })
          .editor;
        const tr = state.tr.insert(
          7,
          state.schema.text(' Proposed.', [state.schema.marks.proposedInsertion!.create({ id, by })]),
        );
        view.dispatch(tr);
      },
      { by: me, id: proposalId(1) },
    );
    await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveText(' Proposed.', SYNC);
    await typeAtEnd(colleague, ' Theirs.');
    await expect(editorOf(page)).toContainText('Theirs.', SYNC);
    await editorOf(page).click();
    await page.keyboard.press('Control+z');
    await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveCount(0, SYNC);
    await expect.poll(() => editorText(colleague), SYNC).toBe('Start. Theirs.');
    await expect.poll(() => editorText(page), SYNC).toBe('Start. Theirs.');
    await colleague.context().close();
  });

  test('a paragraph break proposed and one proposed to go are accepted and rejected (spec 105, spike d)', async ({
    browser,
    page,
  }) => {
    const me = await myId(page);
    const proposalId = newProposalIds();
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(page, target);
    await openEditor(colleague, target);
    const breaks = {
      type: 'doc',
      content: [
        { type: 'paragraph', content: [{ type: 'text', text: 'One' }] },
        {
          type: 'paragraph',
          attrs: { proposal: { change: 'split', id: proposalId(1), by: me } },
          content: [{ type: 'text', text: 'two' }],
        },
        { type: 'paragraph', content: [{ type: 'text', text: 'Three' }] },
        {
          type: 'paragraph',
          attrs: { proposal: { change: 'join', id: proposalId(2), by: me } },
          content: [{ type: 'text', text: 'four' }],
        },
      ],
    };
    const decide = (who: Page, accept: string[], reject: string[]) =>
      who.evaluate(
        (decided) => {
          (
            document.querySelector('.prose.editing') as unknown as { editor: Editor }
          ).editor.commands.decideProposals(decided.accept, decided.reject);
        },
        { accept, reject },
      );
    const paragraphs = editorOf(page).locator('p');
    // The colleague accepts the break that was proposed and rejects the one proposed to go.
    await replaceText(page, breaks);
    await expect(editorOf(colleague).locator('[data-proposal]')).toHaveCount(2, SYNC);
    await decide(colleague, [proposalId(1)], [proposalId(2)]);
    await expect(editorOf(page).locator('[data-proposal]')).toHaveCount(0, SYNC);
    await expect(paragraphs).toHaveText(['One', 'two', 'Three', 'four']);
    // And the other way round: both breaks go.
    await replaceText(page, breaks);
    await expect(editorOf(colleague).locator('[data-proposal]')).toHaveCount(2, SYNC);
    await decide(colleague, [proposalId(2)], [proposalId(1)]);
    await expect(paragraphs).toHaveText(['Onetwo', 'Threefour'], SYNC);
    await colleague.context().close();
  });

  // Fact 3 of section 4.1, run: the binding takes out of the shared document, for everyone, what the
  // editor cannot build. Reporting instead (spike f) works, but would leave a shared draft stuck for
  // everyone on content the gate takes and the editor refuses, so it stays off (D59) and the format
  // level is what keeps a browser that does not know proposals away from them.
  test('what the editor cannot build is taken out of the shared document for everyone (spec 105, spike f)', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(colleague, target);
    // A list item must start with a paragraph in the editor; the gate takes it either way.
    const hostile = await hostileClient(page, target);
    const inner = new Y.XmlElement('bulletList');
    const innerItem = new Y.XmlElement('listItem');
    const innerParagraph = new Y.XmlElement('paragraph');
    innerParagraph.insert(0, [new Y.XmlText('Nested first.')]);
    innerItem.insert(0, [innerParagraph]);
    inner.insert(0, [innerItem]);
    const item = new Y.XmlElement('listItem');
    item.insert(0, [inner]);
    const list = new Y.XmlElement('bulletList');
    list.insert(0, [item]);
    hostile.doc.transact(() => hostile.doc.getXmlFragment('default').insert(0, [list]));
    await expect.poll(() => JSON.stringify(hostile.json()), SYNC).not.toContain('Nested first.');
    await expect(editorOf(colleague)).toContainText('Start.');
    hostile.close();
    await colleague.context().close();
  });

  // Undo right after the filling once emptied a new shared draft for everyone (spec 105, SG2).
  test('an Undo right after a new shared draft is filled leaves its text for everyone', async ({
    browser,
    page,
  }) => {
    await page.goto(`/pages/${target}/edit`);
    await expect(editorOf(page)).toContainText('Start.', SYNC);
    await editorOf(page).click();
    await page.keyboard.press('Control+z');
    const colleague = await asPerson(browser, colleagueEmail);
    await openEditor(colleague, target);
    await expect(editorOf(colleague)).toContainText('Start.');
    await expect(editorOf(page)).toContainText('Start.');
    await colleague.context().close();
  });

  test.describe('suggest mode (spec 105, wave SG3)', () => {
    // scripts/e2e turns every experimental part on, suggest mode with it.

    // The product owner keeps History apart from Suggest changes (D12, gate G3).
    test('History stays in the row at the width of the tests, and only Suggest changes folds into More tools', async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1280, height: 800 });
      await openEditor(page, target);
      const row = page.getByRole('toolbar', { name: 'Formatting' });
      const more = page.getByRole('group', { name: 'More tools' });
      await expect(row.getByRole('button', { name: 'History' })).toBeVisible();
      await expect(row.getByRole('button', { name: 'Suggest changes' })).toHaveCount(0);
      await row.getByRole('button', { name: 'More tools' }).click();
      await expect(more.getByRole('button', { name: 'Suggest changes' })).toBeVisible();
      await expect(more.getByRole('button', { name: 'History' })).toHaveCount(0);

      await page.setViewportSize({ width: 1920, height: 800 });
      await expect(row.getByRole('button', { name: 'More tools' })).toHaveCount(0);
      await expect(row.getByRole('button', { name: 'History' })).toBeVisible();
      await expect(row.getByRole('button', { name: 'Suggest changes' })).toBeVisible();
    });

    test('one person suggests, the other sees it with their name, accepts one, rejects one, and Undo brings one back', async ({
      browser,
      page,
    }) => {
      const colleague = await asPerson(browser, colleagueEmail);
      await openEditor(page, target);
      await openEditor(colleague, target);
      await startSuggesting(colleague);
      await typeAtEnd(colleague, ' One.');
      await colleague.keyboard.press('Control+Home');
      await colleague.keyboard.type('Two ');
      const seen = editorOf(page);
      await expect(seen.locator('ins.diff-ins')).toHaveText(['Two ', ' One.'], SYNC);
      expect(await publishedText(page, target)).not.toMatch(/One|Two/);

      await seen.locator('ins.diff-ins', { hasText: 'One' }).click();
      const card = page.getByRole('toolbar', { name: 'Proposal' });
      await expect(card).toContainText(`Added text by ${colleagueEmail.split('@')[0]}`);
      await checkAccessibility(page);
      // The card is reached from the text with the keyboard, as every floating bar is (D6).
      await page.keyboard.press('Alt+F10');
      await expect(card.getByRole('button', { name: 'Accept' })).toBeFocused();
      await page.keyboard.press('Enter');
      await seen.locator('ins.diff-ins', { hasText: 'Two' }).click();
      await card.getByRole('button', { name: 'Reject' }).click();
      await expect.poll(() => editorText(colleague), SYNC).toBe('Start. One.');
      await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveCount(0);

      // Undo takes back the rejection, and the proposal is there again for both.
      await page.keyboard.press('Control+z');
      await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveCount(1, SYNC);
      await expect.poll(() => editorText(colleague), SYNC).toBe('Two Start. One.');
      await colleague.context().close();
    });

    test('a private text is not put back while suggesting, and stays offered', async ({ page }) => {
      await page.goto(`/pages/${target}`);
      await keepPrivateText(page, target);
      await openEditor(page, target);
      await startSuggesting(page);
      await putBackButton(page).click();
      await expect(
        page.getByRole('status').filter({ hasText: 'waits until Suggest changes is off' }),
      ).toBeVisible();
      expect(await editorText(page)).toBe('Start.');
      await expect(putBackButton(page)).toBeVisible();
    });

    test('a private draft is not used while suggesting, and stays offered', async ({ page }) => {
      await makePrivateDraft(page, target);
      await openEditor(page, target);
      await startSuggesting(page);
      await useDraftButton(page).click();
      await expect(
        page.getByRole('status').filter({ hasText: 'waits until Suggest changes is off' }),
      ).toBeVisible();
      expect(await editorText(page)).toBe('Start.');
      await expect(privateDraftOffer(page)).toBeVisible();
      expect(await hasPrivateDraft(page, target)).toBe(true);
    });

    test('the editing commands people use become proposals, and rejecting them all gives the text back', async ({
      page,
    }) => {
      const para = (text: string) => ({ type: 'paragraph', content: [{ type: 'text', text }] });
      await openEditor(page, target);
      await replaceText(page, {
        type: 'doc',
        content: [para('Alpha beta.'), para('Gamma delta.'), para('Epsilon.')],
      });
      await expect.poll(() => editorText(page)).toBe('Alpha beta.\n\nGamma delta.\n\nEpsilon.');
      const before = await editorJSON(page);
      await startSuggesting(page);
      const ids = async () =>
        new Set(JSON.stringify(await editorJSON(page)).match(/"id":"[0-9a-f-]{36}"/g) ?? []).size;
      const at = (from: number, to = from) =>
        page.evaluate(
          ({ from, to }) =>
            (
              document.querySelector('.prose.editing') as unknown as { editor: Editor }
            ).editor.commands.setTextSelection({ from, to }),
          { from, to },
        );
      // Every step adds a proposal of its own and leaves the words there; from the end, so the
      // positions before it still hold. "Epsilon." is 28 to 36, " delta" starts at 19, "Alpha" 1 to 6.
      const steps: [string, () => Promise<void>][] = [
        [
          'a markdown shortcut taken back with Backspace',
          async () => {
            await at(36);
            await page.keyboard.press('Enter');
            await page.keyboard.type('# ');
            await page.keyboard.press('Backspace');
            await page.keyboard.type('Zeta');
          },
        ],
        [
          'a table',
          async () => {
            await page.keyboard.press('Enter');
            const table = page.getByRole('button', { name: 'Table', exact: true });
            if (!(await table.isVisible())) await page.getByRole('button', { name: 'More tools' }).click();
            await table.click();
          },
        ],
        [
          'a paragraph deleted',
          async () => {
            await at(28, 36);
            await page.keyboard.press('Backspace');
          },
        ],
        [
          'Enter in the middle of a paragraph',
          async () => {
            await at(19);
            await page.keyboard.press('Enter');
          },
        ],
        [
          'a word made bold',
          async () => {
            await at(1, 6);
            await page.keyboard.press('Control+b');
          },
        ],
      ];
      for (const [what, step] of steps) {
        const had = await ids();
        await editorOf(page).focus();
        await step();
        await expect.poll(ids, { message: what }).toBeGreaterThan(had);
      }
      await expect(editorOf(page).locator('del.diff-del')).toContainText('Epsilon.');
      await expect(editorOf(page).locator('.proposal-format')).toHaveText('Alpha');
      await expect(editorOf(page).locator('[data-proposal="split"]')).toHaveCount(1);
      await expect(
        editorOf(page).locator('table[data-proposal="insert"], [data-proposal="insert"] table'),
      ).toHaveCount(1);
      // The proposed break shows the paragraph as two, with every word still there.
      expect(await editorText(page)).toMatch(/Gamma\s+delta\./);

      await page.evaluate(() => {
        const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
        const all = new Set(JSON.stringify(editor.getJSON()).match(/[0-9a-f-]{36}(?=")/g) ?? []);
        editor.commands.decideProposals([], [...all]);
      });
      expect(await editorJSON(page)).toEqual(before);
    });

    test('words deleted while suggesting stay, struck through, and the title waits', async ({ page }) => {
      await openEditor(page, target);
      await startSuggesting(page);
      await expect(page.getByRole('textbox', { name: 'Title', exact: true })).toHaveAttribute('readonly', '');
      await editorOf(page).click();
      await page.keyboard.press('Control+End');
      await page.keyboard.press('Backspace');
      await expect(editorOf(page).locator('del.diff-del')).toHaveText('.');
      await expect.poll(() => editorText(page)).toBe('Start.');
    });

    test('typing with an input method that composes gives one proposal, not one per stroke', async ({
      page,
    }) => {
      await openEditor(page, target);
      await startSuggesting(page);
      await editorOf(page).click();
      await page.keyboard.press('Control+End');
      const cdp = await page.context().newCDPSession(page);
      for (const step of ['n', 'に', 'にほ', 'にほん']) {
        await cdp.send('Input.imeSetComposition', {
          text: step,
          selectionStart: step.length,
          selectionEnd: step.length,
        });
      }
      await cdp.send('Input.insertText', { text: '日本' });
      await expect(editorOf(page).locator('ins.diff-ins')).toHaveText('日本', SYNC);
      const ids = new Set(JSON.stringify(await editorJSON(page)).match(/"id":"[0-9a-f-]{36}"/g) ?? []);
      expect(ids.size).toBe(1);
    });

    test('publishing leaves open proposals out of the version and in the draft, or decides them all first', async ({
      browser,
      page,
    }) => {
      const colleague = await asPerson(browser, colleagueEmail);
      await openEditor(page, target);
      await openEditor(colleague, target);
      await startSuggesting(colleague);
      await typeAtEnd(colleague, ' Proposed.');
      await expect(editorOf(page).locator('ins.diff-ins')).toHaveText(' Proposed.', SYNC);

      await page.getByRole('button', { name: 'Publish…', exact: true }).click();
      const step = page.getByRole('dialog', { name: 'Publish', exact: true });
      await expect(step.getByText('The draft holds 1 open proposal.', { exact: false })).toBeVisible();
      await step.getByRole('button', { name: 'Publish', exact: true }).click();
      await expect.poll(() => publishedText(page, target), SYNC).not.toContain('Proposed.');
      await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveText(' Proposed.');
      // A person who may edit is told on the page that proposals wait.
      // The index follows the shared draft at each store, so the line may need one reload.
      await expect
        .poll(async () => {
          const res = await page.request.get(`/api/v1/pages/${target}/proposals?state=open`);
          return ((await res.json()) as { total: number }).total;
        }, SYNC)
        .toBe(1);
      await page.reload();
      await expect(page.getByText('1 proposal waits in the draft of this page.')).toBeVisible(SYNC);
      // A person who may only read is not told about a draft they cannot open.
      const readerEmail = `${unique('reader')}@example.com`;
      await grant(page, spaceId, { type: 'user', id: await createUser(browser, readerEmail) }, VIEWER);
      const reader = await asPerson(browser, readerEmail);
      await reader.goto(`/pages/${target}`);
      await expect(reader.locator('.prose').first()).toContainText('Start.');
      await expect(reader.getByText(/proposals? waits? in the draft/)).toHaveCount(0);
      await reader.context().close();

      await openEditor(page, target);
      await page.getByRole('button', { name: 'Publish…', exact: true }).click();
      await step.getByLabel('Accept all, then publish').check();
      await step.getByRole('button', { name: 'Publish', exact: true }).click();
      await expect.poll(() => publishedText(page, target), SYNC).toContain('Start. Proposed.');
      await colleague.context().close();
    });

    test('the panel follows the shared draft, takes a comment on a proposal, and Accept all is there for everyone', async ({
      browser,
      page,
    }) => {
      const colleague = await asPerson(browser, colleagueEmail);
      await openEditor(page, target);
      await openEditor(colleague, target);
      await page.goto(`/pages/${target}/edit?panel=proposals`);
      const panel = page.getByRole('complementary', { name: 'Proposals' });
      await expect(panel.getByText('No open proposals.', { exact: false })).toBeVisible(SYNC);
      await startSuggesting(colleague);
      await typeAtEnd(colleague, ' One.');
      await colleague.keyboard.press('Control+Home');
      await colleague.keyboard.type('Two ');
      await expect(panel.locator('.proposal-row')).toHaveCount(2, SYNC);
      // The index follows at the next store, and then a proposal can be commented on.
      const row = panel.locator('.proposal-row').filter({ hasText: 'One.' });
      await row.getByRole('button', { name: 'Comment', exact: true }).click({ timeout: 30_000 });
      await panel.getByRole('textbox', { name: 'Write a comment' }).fill('Say more');
      await panel.getByRole('button', { name: 'Post', exact: true }).click();
      await expect(panel.locator('.comment').getByText('Say more')).toBeVisible();
      await panel.getByRole('button', { name: 'Back to all proposals' }).click();
      await panel.getByRole('button', { name: 'Accept all' }).click();
      await page
        .getByRole('dialog', { name: 'Accept all' })
        .getByRole('button', { name: 'Accept all' })
        .click();
      await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveCount(0, SYNC);
      await expect.poll(() => editorText(colleague), SYNC).toBe('Two Start. One.');
      await colleague.context().close();
    });

    test('bringing in proposals of an older version takes their version and title along, so publishing asks', async ({
      page,
    }) => {
      await openEditor(page, target);
      await typeAtEnd(page, ' Newer.');
      await publishFromEditor(page);
      await expect.poll(() => publishedText(page, target), SYNC).toContain('Newer.');
      await openEditor(page, target);
      await typeAtEnd(page, ' Typed together.');
      await everyoneLeaves([page]);
      // What was shared while the service was away, on the version before.
      const by = await myId(page);
      const id = crypto.randomUUID();
      const kept = {
        type: 'text',
        text: ' Kept.',
        marks: [{ type: 'proposedInsertion', attrs: { id, by } }],
      };
      const content = [{ type: 'paragraph', content: [{ type: 'text', text: 'Start.' }, kept] }];
      await page.route('**/proposals/shared*', (route) =>
        route.fulfill({
          json: {
            generation: 1,
            base_version: 1,
            title: 'Earlier title',
            document: { type: 'doc', content },
            also_typed_together: false,
            unpublished_words: false,
          },
        }),
      );
      await openEditor(page, target);
      await expect(
        page.getByText('they are in the text of an older version', { exact: false }),
      ).toBeVisible();
      await page.getByRole('button', { name: 'Replace this draft with them' }).click();
      await expect(editorOf(page).locator('ins.diff-ins')).toHaveText(' Kept.');
      await expect(page.getByRole('textbox', { name: 'Title', exact: true })).toHaveValue('Earlier title');
      await publishFromEditor(page);
      await expect(conflictOf(page)).toBeVisible(SYNC);
      expect(await publishedText(page, target)).toContain('Newer.');
    });

    test('a second person who brings shared proposals in later undoes no words and no decision', async ({
      browser,
      page,
    }) => {
      // A shared draft with words of its own does not make way, so the editor offers.
      await openEditor(page, target);
      await typeAtEnd(page, ' Typed together.');
      await everyoneLeaves([page]);
      const by = await myId(page);
      const [first, second] = [crypto.randomUUID(), crypto.randomUUID()];
      const word = (text: string, id: string) => ({
        type: 'text',
        text,
        marks: [{ type: 'proposedInsertion', attrs: { id, by } }],
      });
      // What was shared while the service was away, and what is left of it after a decision.
      let words = [word(' First.', first), word(' Second.', second)];
      const colleague = await asPerson(browser, colleagueEmail);
      for (const who of [page, colleague])
        await who.route('**/proposals/shared*', (route) =>
          route.fulfill({
            json: {
              generation: 1,
              base_version: 1,
              title: 'Shared',
              document: {
                type: 'doc',
                content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Start.' }, ...words] }],
              },
              also_typed_together: false,
              unpublished_words: false,
            },
          }),
        );
      const offer = (who: Page) => who.getByRole('button', { name: 'Replace this draft with them' });
      await openEditor(page, target);
      await openEditor(colleague, target);
      await expect(offer(colleague)).toBeVisible();

      await offer(page).click();
      await expect(editorOf(page).locator('ins.diff-ins')).toHaveText([' First.', ' Second.']);
      await page.evaluate((id) => {
        const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
        editor.commands.decideProposals([], [id]);
      }, first);
      words = [word(' Second.', second)];
      await typeAtEnd(page, ' Typed on.');
      await expect(editorOf(colleague)).toContainText('Typed on.', SYNC);

      await offer(colleague).click();
      await expect(offer(colleague)).toHaveCount(0);
      for (const who of [page, colleague]) {
        await expect(editorOf(who)).toContainText('Second.');
        await expect(editorOf(who)).toContainText('Typed on.');
        await expect(editorOf(who)).not.toContainText('First.');
      }
      await colleague.context().close();
    });

    test('a proposed break whose paragraph before it went stays gone when a third person writes above it', async ({
      browser,
      page,
    }) => {
      const thirdEmail = `${unique('third')}@example.com`;
      await grant(page, spaceId, { type: 'user', id: await createUser(browser, thirdEmail) }, EDITOR);
      const colleague = await asPerson(browser, colleagueEmail);
      await openEditor(colleague, target);
      await startSuggesting(colleague);
      await editorOf(colleague).focus();
      await colleague.evaluate(() => {
        const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
        editor.commands.setTextSelection(3);
      });
      await colleague.keyboard.press('Enter');
      await expect(editorOf(colleague).locator('[data-proposal="split"]')).toHaveCount(1);
      await openEditor(page, target);
      await expect(editorOf(page).locator('[data-proposal="split"]')).toHaveCount(1);
      // The service has stored the proposal before the colleague goes.
      await everyoneLeaves([colleague]);
      await colleague.context().close();
      await page.evaluate(() => {
        const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
        editor.commands.deleteRange({ from: 0, to: editor.state.doc.firstChild!.nodeSize });
      });
      await expect(editorOf(page).locator('[data-proposal="split"]')).toHaveCount(0);
      await everyoneLeaves([page]);

      const third = await asPerson(browser, thirdEmail);
      await openEditor(third, target);
      await third.evaluate(() => {
        const { editor } = document.querySelector('.prose.editing') as unknown as { editor: Editor };
        editor.commands.insertContentAt(0, {
          type: 'paragraph',
          content: [{ type: 'text', text: 'Above.' }],
        });
      });
      await third.waitForTimeout(4000); // past the store of the service, which would end the connection
      await expect(third.getByText('Saved for everyone')).toBeVisible();
      await expect(editorOf(third).locator('[data-proposal="split"]')).toHaveCount(0);
      await everyoneLeaves([third]);
      await openEditor(page, target);
      await expect(editorOf(page)).toContainText('Above.');
      await third.context().close();
    });

    test('a version from the API is not published over without the choice, and the proposals stay after either choice', async ({
      browser,
      page,
    }) => {
      const colleague = await asPerson(browser, colleagueEmail);
      await openEditor(page, target);
      await openEditor(colleague, target);
      await startSuggesting(colleague);
      await typeAtEnd(colleague, ' Proposed.');
      await expect(editorOf(page).locator('ins.diff-ins')).toHaveText(' Proposed.', SYNC);
      await publishOutside(page, target, 1, 'From the API.');

      await publishFromEditor(page);
      await expect(conflictOf(page)).toBeVisible(SYNC);
      expect(await publishedText(page, target)).toContain('From the API.');
      await conflictOf(page).getByRole('button', { name: 'Keep editing' }).click();
      await expect(editorOf(page).locator('ins.diff-ins')).toHaveText(' Proposed.');

      await publishFromEditor(page);
      await conflictOf(page).getByRole('button', { name: 'Publish anyway' }).click();
      await expect.poll(() => publishedText(page, target), SYNC).not.toContain('From the API.');
      expect(await publishedText(page, target)).not.toContain('Proposed.');
      await expect(editorOf(colleague).locator('ins.diff-ins')).toHaveText(' Proposed.');
      await colleague.context().close();
    });
  });

  test('editing a page leaves no copy of it in the browser, and a copy an older version kept goes', async ({
    page,
  }) => {
    const databases = (p: Page) =>
      p.evaluate(async () => (await indexedDB.databases()).flatMap((d) => (d.name ? [d.name] : [])));
    // What y-indexeddb left before wave DA3: the shared document under the person and the page.
    const oldCopy = `kenwerk.person.${colleagueId}.shared.${target}`;
    await page.evaluate(
      (name) =>
        new Promise<void>((done, failed) => {
          const request = indexedDB.open(name);
          request.onsuccess = () => {
            request.result.close();
            done();
          };
          request.onerror = () => failed(new Error('could not make the old copy'));
        }),
      oldCopy,
    );
    expect(await databases(page)).toContain(oldCopy);

    await page.reload();
    await expect.poll(() => databases(page)).toEqual([]);

    await openEditor(page, target);
    await typeAtEnd(page, ' Saved.');
    await expect(page.getByText('Saved for everyone')).toBeVisible(SYNC);
    await page.waitForTimeout(1000);
    expect(await databases(page)).toEqual([]);
  });
});
