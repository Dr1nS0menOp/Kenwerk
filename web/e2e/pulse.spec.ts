// SPDX-License-Identifier: Apache-2.0
// Spec 124 (BW2): one pulse for the bell, the look of the instance and the header and footer, so a
// screen that stays open asks one small question twice a minute and not three.
import type { Page } from '@playwright/test';
import { ADMIN, expect, login, test } from './helpers';

/** The most a beat plus its spread may take, as the study of the client side asks. */
const MOST_MS_TO_NEWS = 30_000;

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

interface Look {
  unread: number;
  revision: string;
  maintenance: boolean;
}

/** Serves the pulse and the appearance from `look`, as the server would after a change. */
async function serveLook(page: Page, look: Look) {
  await page.route('**/api/v1/me/pulse', (route) =>
    route.fulfill({ json: { unread: look.unread, appearance: look.revision, header_footer: '' } }),
  );
  await page.route('**/api/v1/appearance', async (route) => {
    const real = await route.fetch();
    const body = (await real.json()) as Record<string, unknown>;
    await route.fulfill({
      response: real,
      json: {
        ...body,
        revision: look.revision,
        maintenance: { on: look.maintenance, message: 'Back soon.' },
      },
    });
  });
}

test('one background pulse asks for the number, the look and the notes, and no timer of its own does', async ({
  page,
}) => {
  const asked: { path: string; background: boolean }[] = [];
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname;
    if (path.startsWith('/api/v1/')) {
      asked.push({ path, background: request.headers()['x-background'] !== undefined });
    }
  });
  await page.goto('/');
  await expect.poll(() => asked.filter((a) => a.path === '/api/v1/me/pulse').length).toBe(1);
  const pulse = asked.find((a) => a.path === '/api/v1/me/pulse');
  expect(pulse?.background, 'the pulse keeps no session alive').toBe(true);
  expect(
    asked.filter((a) => a.path === '/api/v1/me/notifications/count'),
    'the bell no longer has a timer of its own',
  ).toHaveLength(0);
});

test('maintenance mode reaches a tab that stays open within 30 seconds', async ({ page }) => {
  const look: Look = { unread: 0, revision: 'before', maintenance: false };
  await serveLook(page, look);
  await page.clock.install();
  await page.goto('/');
  await expect(page.locator('main')).toBeVisible();
  await expect(page.getByTestId('maintenance-note')).toHaveCount(0);

  look.revision = 'after';
  look.maintenance = true;
  await page.clock.fastForward(MOST_MS_TO_NEWS);
  await expect(page.getByTestId('maintenance-note')).toBeVisible();
});

test('a rising count is still spoken, and a falling one is not', async ({ page }) => {
  const look: Look = { unread: 0, revision: 'steady', maintenance: false };
  await serveLook(page, look);
  await page.clock.install();
  await page.goto('/');
  const spoken = page.getByRole('status').filter({ hasText: /Notifications, \d+ unread/ });
  await expect(page.getByRole('button', { name: 'Notifications, 0 unread' })).toBeVisible();

  look.unread = 3;
  await page.clock.fastForward(MOST_MS_TO_NEWS);
  await expect(page.getByRole('button', { name: 'Notifications, 3 unread' })).toBeVisible();
  await expect(spoken).toHaveText('Notifications, 3 unread');

  look.unread = 1;
  await page.clock.fastForward(MOST_MS_TO_NEWS);
  await expect(page.getByRole('button', { name: 'Notifications, 1 unread' })).toBeVisible();
  await expect(spoken).toHaveText('Notifications, 3 unread');
});
