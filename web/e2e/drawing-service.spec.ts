// SPDX-License-Identifier: Apache-2.0
// The real draw.io, self-hosted with the policy of deploy/drawing/drawio.env (spec 115, D8;
// SEC-525). These need the service:
//   E2E_DRAWING=1 scripts/e2e drawing-service.spec.ts
import { readFileSync } from 'node:fs';
import type { Page, Request } from '@playwright/test';
import { ADMIN, editorSettled, expect, login, newSpace, publishedPage, test } from './helpers';

/** A drawing whose one shape is an image on an outside address, as anyone who may edit can store. */
const HOSTILE = readFileSync(new URL('./fixtures/drawing-outside-image.png', import.meta.url));
const OUTSIDE = 'https://tracker.example.org/';

/** Every request of the page and its frames, with how it ended. */
function watchRequests(page: Page) {
  const seen: { url: string; blocked: boolean }[] = [];
  const byRequest = new Map<Request, { url: string; blocked: boolean }>();
  page.on('request', (r) => {
    const entry = { url: r.url(), blocked: false };
    byRequest.set(r, entry);
    seen.push(entry);
  });
  page.on('requestfailed', (r) => {
    const entry = byRequest.get(r);
    if (entry && r.failure()?.errorText === 'csp') entry.blocked = true;
  });
  return seen;
}

const drawingFrame = (page: Page) => page.frameLocator('iframe.drawing-frame');

/** Counts the drawings the editor at drawingOrigin has loaded, from the messages it sends the page. */
async function countLoads(page: Page, drawingOrigin: string) {
  await page.addInitScript((editorOrigin) => {
    if (window.top !== window) return;
    const loads = { count: 0 };
    Object.assign(window, { drawingLoads: loads });
    window.addEventListener('message', (e) => {
      if (e.origin !== editorOrigin) return;
      if (typeof e.data === 'string' && e.data.includes('"event":"load"')) loads.count++;
    });
  }, new URL(drawingOrigin).origin);
  return () =>
    page.evaluate(() => (window as unknown as { drawingLoads: { count: number } }).drawingLoads.count);
}

/**
 * Saves as someone in the dialog does. The embedded editor shows no Save button of its own, so
 * the key is the way.
 */
async function saveDrawing(page: Page) {
  await drawingFrame(page).locator('.geDiagramContainer').click();
  await page.keyboard.press('Control+s');
}

// The editor's policy reports the outside image it blocks: that report is what the test proves.
// Every request that left is checked below instead.
test.use({ expectViolations: true });

test('a drawing made and opened again in the real draw.io reaches nobody else', async ({ page }) => {
  // The real editor starts twice, the first time from a cold container: more than a minute.
  test.setTimeout(180_000);
  await login(page, ADMIN.email, ADMIN.password);
  const origin = (await (await page.request.get('/api/v1/me')).json()).drawing_origin as string;
  if (process.env.E2E_DRAWING)
    expect(origin, 'E2E_DRAWING is set, but the API knows no drawing service').toBeTruthy();
  test.skip(!origin, 'the drawing service is not running');
  const own = new URL(page.url()).origin;
  const requests = watchRequests(page);
  const loads = await countLoads(page, origin);

  const space = await newSpace(page, 'Drawing space');
  const id = await publishedPage(page, space.id, 'Drawn', 'start');
  await page.goto(`/pages/${id}/edit`);
  await page.locator('.prose.editing').click();
  await editorSettled(page);
  await page.keyboard.press('Control+End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('/drawing');
  await expect(page.getByRole('listbox', { name: 'Insert' })).toBeVisible();
  await page.keyboard.press('Enter');

  // Embed mode on our own host: the editor starts, takes the empty drawing, and saves a PNG.
  await expect.poll(loads, { timeout: 60_000 }).toBe(1);
  await saveDrawing(page);
  await expect(page.locator('.prose.editing img')).toBeVisible({ timeout: 30_000 });
  const listed = await page.request.get(`/api/v1/pages/${id}/attachments`);
  const { attachments } = (await listed.json()) as { attachments: { filename: string }[] };
  const drawing = attachments.find((f) => f.filename.startsWith('drawing-'));
  expect(drawing, 'the drawing was stored as a file of the page').toBeTruthy();

  // Someone who may edit stores a drawing that names an outside image, as a new version.
  const stored = await page.request.post(
    `/api/v1/pages/${id}/attachments?filename=${encodeURIComponent(drawing!.filename)}`,
    { data: HOSTILE },
  );
  expect(stored.ok()).toBe(true);
  if (await page.getByRole('dialog', { name: 'Drawing' }).isVisible()) await page.keyboard.press('Escape');
  await page.locator('.prose.editing img').first().click();
  // The strip at the top offers it too once the picture is selected, so name the bar.
  await page
    .getByRole('toolbar', { name: 'Image tools' })
    .getByRole('button', { name: 'Edit drawing' })
    .click();
  await expect.poll(loads, { timeout: 60_000 }).toBe(2);
  // The editor tried the outside image, so the hostile drawing did load...
  await expect.poll(() => requests.some((r) => r.url.startsWith(OUTSIDE)), { timeout: 30_000 }).toBe(true);

  // ...and the policy of draw.io's origin stopped it, as it stops anything else outside.
  const outside = requests.filter(
    (r) =>
      !r.url.startsWith(`${own}/`) &&
      !r.url.startsWith(`${origin}/`) &&
      !r.url.startsWith('data:') &&
      !r.url.startsWith('blob:'),
  );
  expect(outside.filter((r) => !r.blocked).map((r) => r.url)).toEqual([]);
});

test('a drawing address that never answers is told apart from a slow one', async ({ page }) => {
  const silent = 'https://draw.example.com';
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Silent drawing space');
  const id = await publishedPage(page, space.id, 'Silent', 'start');
  // This page is told of a service that takes the connection and never answers, and its policy
  // lets it be framed. The server is left alone: other tests run against it.
  await page.route('**/api/v1/me', async (route) => {
    const answer = await route.fetch();
    await route.fulfill({ response: answer, json: { ...(await answer.json()), drawing_origin: silent } });
  });
  // The editor offers a drawing only where the installation has a drawing service.
  await page.route('**/api/v1/system/capabilities', async (route) => {
    const answer = await route.fetch();
    await route.fulfill({ response: answer, json: { ...(await answer.json()), drawing: true } });
  });
  await page.route(`**/pages/${id}/edit`, async (route) => {
    const answer = await route.fetch();
    const headers = answer.headers();
    const policy = headers['content-security-policy'] ?? '';
    headers['content-security-policy'] = policy.replace('frame-src ', `frame-src ${silent} `);
    await route.fulfill({ response: answer, headers });
  });
  await page.route(`${silent}/**`, () => {});
  await page.clock.install();

  await page.goto(`/pages/${id}/edit`);
  await page.locator('.prose.editing').click();
  await editorSettled(page);
  await page.keyboard.press('Control+End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('/drawing');
  await expect(page.getByRole('listbox', { name: 'Insert' })).toBeVisible();
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog', { name: 'Drawing' });
  await expect(dialog).toHaveClass('full');
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await page.clock.fastForward(15_000);
  await expect(dialog.getByRole('alert')).toContainText('has not answered');
});
