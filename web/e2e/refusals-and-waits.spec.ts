// SPDX-License-Identifier: Apache-2.0
// What the screens do while a request is on its way, and when it is refused: by the server, in
// maintenance or past its limit, or by something between the browser and the server.
import type { Page } from '@playwright/test';
import { expect, login, newSpace, publishedPage, test, paragraph } from './helpers';

test.beforeEach(({ page }) => login(page, 'admin@example.com'));

/** Holds the requests that `matches` picks until `release` is called. */
async function hold(page: Page, address: string, method: string) {
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(address, async (route) => {
    if (route.request().method() === method) await released;
    await route.fallback();
  });
  return () => release();
}

const inMaintenance = {
  status: 503,
  json: { error: { code: 'maintenance', message: 'Kenwerk is in maintenance.' } },
};

async function commentedPage(page: Page) {
  const space = await newSpace(page, 'Replies');
  const id = await publishedPage(page, space.id, 'Talked about', 'text');
  const made = await page.request.post(`/api/v1/pages/${id}/comments`, {
    data: { body: paragraph('First words') },
  });
  expect(made.ok(), await made.text()).toBeTruthy();
  await page.goto(`/pages/${id}`);
  return id;
}

test('a reply being sent cannot be cancelled, and is posted once', async ({ page }) => {
  const id = await commentedPage(page);
  const release = await hold(page, `**/api/v1/pages/${id}/comments`, 'POST');
  const thread = page.locator('.thread').filter({ hasText: 'First words' });
  await thread.getByRole('button', { name: 'Reply' }).click();
  await thread.getByRole('textbox', { name: 'Write a reply' }).pressSequentially('An answer');
  await thread.locator('.comment-actions .primary').click();
  await expect(thread.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  release();
  await expect(thread.getByRole('textbox', { name: 'Write a reply' })).toHaveCount(0);
  await expect(thread.getByText('An answer')).toHaveCount(1);
});

test('marking comments as seen in maintenance fails without a script error', async ({ page }) => {
  await commentedPage(page);
  let asked = 0;
  await page.route('**/comments/seen', (route) => {
    asked += 1;
    return route.fulfill(inMaintenance);
  });
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Comments', exact: true }).click();
  await expect.poll(() => asked).toBeGreaterThan(0);
  // The watch of every test fails it on a rejection nobody caught; this gives one time to arrive.
  const panel = page.getByRole('complementary', { name: 'Comments' });
  await panel.getByRole('tab', { name: 'Page comments' }).click();
  await expect(panel).toContainText('First words');
});

test('an undo of a deleted comment in maintenance says why it did not happen', async ({ page }) => {
  await commentedPage(page);
  await page.route('**/undo-delete', (route) => route.fulfill(inMaintenance));
  const thread = page.locator('.thread').filter({ hasText: 'First words' });
  await thread.getByRole('button', { name: 'Delete' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByText('Kenwerk is in maintenance.')).toBeVisible();
});

test('a refusal that is not from Kenwerk says that something in between stopped it', async ({ page }) => {
  await page.route('**/api/v1/people**', (route) =>
    route.fulfill({ status: 403, contentType: 'text/html', body: '<h1>Blocked</h1>' }),
  );
  await page.goto('/people');
  await expect(page.getByRole('alert')).toContainText(
    'Something between your browser and Kenwerk stopped this request.',
  );
});

/** Answers `GET /me` with a refusal for going too fast, for the first `times` calls. */
async function tooFast(page: Page, times: number, seconds: number) {
  let refused = 0;
  await page.route('**/api/v1/me', (route) => {
    if (refused >= times) return route.fallback();
    refused += 1;
    return route.fulfill({
      status: 429,
      headers: { 'Retry-After': String(seconds) },
      json: { error: { code: 'rate_limited', message: 'Too many requests. Wait a minute.' } },
    });
  });
}

test('a start refused for going too fast offers to try again', async ({ page }) => {
  await tooFast(page, 1, 600);
  await page.goto('/');
  await expect(page.getByRole('alert')).toContainText('Too many requests.');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('button', { name: 'Account' })).toBeVisible();
});

test('a start refused for going too fast is tried again after the wait the server names', async ({
  page,
}) => {
  await tooFast(page, 1, 2);
  await page.goto('/');
  await expect(page.getByRole('alert')).toContainText('Too many requests.');
  await expect(page.getByRole('button', { name: 'Account' })).toBeVisible({ timeout: 15_000 });
});

test('the status menu stays on the screen when its entries arrive after it opened', async ({ page }) => {
  await page.setViewportSize({ width: 577, height: 800 });
  const space = await newSpace(page, 'Status menu');
  const id = await publishedPage(page, space.id, 'Status', 'text');
  // The entries arrive late and are wide, so a menu placed while it was empty would stick out.
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(`**/api/v1/spaces/${space.id}/statuses`, async (route) => {
    await released;
    const response = await route.fetch();
    const { statuses, free } = (await response.json()) as { statuses: { text: string }[]; free: boolean };
    const wide = statuses.map((s) => ({ ...s, text: `${s.text} by the whole of the team` }));
    await route.fulfill({ response, json: { statuses: wide, free } });
  });
  await page.goto(`/pages/${id}/edit`);
  await page.getByRole('button', { name: 'Set status' }).click();
  release();
  const entry = page.getByRole('menuitem', { name: /^Needs review/ });
  await expect(entry).toBeVisible();
  // Polled, because the menu is placed again one frame after it grew.
  await expect
    .poll(async () => {
      const box = await entry.boundingBox();
      return (box?.x ?? 0) + (box?.width ?? 0);
    })
    .toBeLessThanOrEqual(577);
});

test('the form of the AI model shows what to enter, also on a narrow screen', async ({ page }) => {
  await page.route('**/api/v1/admin/ai-connection', (route) =>
    route.fulfill({ json: { connection: null, key_locked: null } }),
  );
  await page.setViewportSize({ width: 320, height: 800 });
  await page.goto('/admin/ai-model');
  await page.getByRole('button', { name: 'Connect an AI' }).click();
  for (const address of [
    'https://api.anthropic.com/v1',
    'https://api.openai.com/v1',
    'http://<the machine>:11434/v1',
  ]) {
    await expect(page.getByRole('listitem').filter({ hasText: address })).toBeVisible();
  }
  await expect(page.getByText('A key for programs (API key)')).toBeVisible();
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
});

test('the code of the second step of the login has a field of its own, with the focus', async ({ page }) => {
  await page.context().clearCookies();
  await page.route('**/api/v1/auth/login', (route) =>
    route.fulfill({ json: { mfa_required: true, mfa_token: 'invented', mfa_methods: ['code'] } }),
  );
  await page.goto('/login');
  await page.getByLabel('Email').fill('reader@example.com');
  await page.getByLabel('Password').fill('invented password');
  const email = await page.getByLabel('Email').elementHandle();
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
  const code = page.getByLabel(/authenticator app/);
  await expect(code).toBeFocused();
  // A browser extension that took hold of the e-mail field must not find it again as this one.
  expect(await email?.evaluate((element) => element.isConnected)).toBe(false);
  await expect(code).toHaveAttribute('name', 'totp');
  await expect(code).toHaveAttribute('autocomplete', 'one-time-code');
});
