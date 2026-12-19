// SPDX-License-Identifier: Apache-2.0
// The compressed and split assets (spec 124, BW1): the app loads with every encoding a browser
// may ask for, the server sends the copy it should, and the administration comes as a chunk of
// its own that a failed fetch does not turn into a blank app.
import type { Browser, Page, Response, Route } from '@playwright/test';
import { createUser, expect, login, PASSWORD, test, unique } from './helpers';

const BASE = { baseURL: 'http://localhost:8080' };
/** The file of the administration's chunk, which Vite names by what is in it. */
const ADMIN_CHUNK = /\/assets\/admin-[^/]*\.js$/;

/** What each Accept-Encoding of a browser must get for a script: the encoding header of the answer. */
const ENCODINGS = [
  { asked: 'br', answered: 'br' },
  { asked: 'gzip', answered: 'gzip' },
  { asked: 'gzip, br', answered: 'br' },
  { asked: 'br;q=0, gzip', answered: 'gzip' },
  { asked: 'identity', answered: '' },
];

for (const { asked, answered } of ENCODINGS) {
  test(`the app loads when the browser accepts "${asked}", and gets ${answered || 'the plain file'}`, async ({
    browser,
  }) => {
    const context = await browser.newContext({ ...BASE, extraHTTPHeaders: { 'Accept-Encoding': asked } });
    const page = await context.newPage();
    const scripts: Response[] = [];
    page.on('response', (response) => {
      if (/\/assets\/.*\.(js|css)$/.test(new URL(response.url()).pathname)) scripts.push(response);
    });
    await page.goto('/login');
    await expect(page.getByRole('button', { name: 'Log in', exact: true })).toBeVisible();
    expect(scripts.length, 'the page loads its scripts and styles').toBeGreaterThanOrEqual(3);
    for (const response of scripts) {
      const headers = response.headers();
      expect(headers['content-encoding'] ?? '', response.url()).toBe(answered);
      expect(headers['vary'], response.url()).toContain('Accept-Encoding');
      expect(headers['cache-control'], response.url()).toBe('public, max-age=31536000, immutable');
    }
    await context.close();
  });
}

async function administrator(page: Page, browser: Browser) {
  const email = `${unique('assets')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'administrator']);
  await login(page, email, PASSWORD);
}

test('the administration is a chunk of its own, fetched when it is opened', async ({ page, browser }) => {
  await administrator(page, browser);
  const chunks: string[] = [];
  page.on('request', (request) => {
    const name = new URL(request.url()).pathname;
    if (ADMIN_CHUNK.test(name)) chunks.push(name);
  });
  await page.goto('/spaces');
  await expect(page.locator('main')).toBeVisible();
  expect(chunks, 'a screen outside the administration must not fetch it').toEqual([]);
  await page.goto('/admin/summary');
  await expect(page.getByRole('heading', { name: 'Summary', level: 1 })).toBeVisible();
  expect(chunks).toHaveLength(1);
});

test('an administration chunk that cannot be fetched leaves the frame, a note and a Reload that works', async ({
  page,
  browser,
}) => {
  await administrator(page, browser);
  await page.goto('/spaces');
  await expect(page.locator('main')).toBeVisible();
  const block = (route: Route) => route.abort();
  await page.route(ADMIN_CHUNK, block);
  // A move inside the app, as a person makes it from a tab left open across a release.
  await page.evaluate(() => {
    window.history.pushState(null, '', '/admin/summary');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.getByRole('alert')).toContainText('A part of Kenwerk could not be loaded');
  await expect(page.locator('header.top')).toBeVisible();
  await page.unroute(ADMIN_CHUNK, block);
  await page.getByRole('button', { name: 'Reload' }).click();
  await expect(page.getByRole('heading', { name: 'Summary', level: 1 })).toBeVisible();
});
