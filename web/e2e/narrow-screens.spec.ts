// SPDX-License-Identifier: Apache-2.0
// Screens that were wider than a phone: none of them may scroll sideways, and no tab may stand
// outside the window. A table that has no room scrolls by itself.
import type { Page } from '@playwright/test';
import { ADMIN, expect, login, newSpace, publishedPage, test, unique } from './helpers';

const WIDTHS = [360, 640, 641];
const HEIGHT = 900;

/** How far the page scrolls sideways, and the innermost elements that stick out. */
function overflow() {
  const width = document.documentElement.clientWidth;
  const beyond = document.documentElement.scrollWidth - width;
  if (beyond <= 0) return null;
  const clipped = (element: Element) => {
    for (let at = element.parentElement; at && at !== document.body; at = at.parentElement) {
      if (getComputedStyle(at).overflowX !== 'visible') return true;
    }
    return false;
  };
  const out = [...document.body.querySelectorAll('*')].filter(
    (element) => element.getBoundingClientRect().right > width + 1 && !clipped(element),
  );
  const innermost = out.filter((element) => !out.some((o) => o !== element && element.contains(o)));
  const name = (element: Element) => `${element.tagName.toLowerCase()}.${[...element.classList].join('.')}`;
  return {
    beyond,
    culprits: innermost.slice(0, 4).map((element) => {
      const path = [element.parentElement?.parentElement, element.parentElement, element];
      return path.map((e) => (e ? name(e) : '')).join(' > ');
    }),
  };
}

/** The tabs that end past the window, which nobody sees without swiping. */
function cutTabs() {
  const width = document.documentElement.clientWidth;
  return [...document.querySelectorAll('[role="tab"]')]
    .filter((tab) => tab.getBoundingClientRect().right > width + 1)
    .map((tab) => tab.textContent);
}

async function makeRule(page: Page, base: string, enabled: boolean) {
  const definition = { trigger: { kind: 'page.published' }, actions: [{ type: 'add_label', label: 'tidy' }] };
  const res = await page.request.post(`/api/v1${base}/rules`, {
    data: { name: `${unique('rule')} that adds a label to every page published`, enabled, definition },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
}

test('no screen that was too wide scrolls sideways on a narrow window', async ({ page }) => {
  test.setTimeout(300_000);
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Narrow screens');
  // A rule of the instance that is on would act on the pages of other tests.
  await makeRule(page, `/spaces/${space.id}`, true);
  await makeRule(page, '/admin', false);
  await publishedPage(page, space.id, 'A page that sets the rules off', 'x', space.home_page_id);
  const me = (await (await page.request.get('/api/v1/me')).json()) as { user: { id: string } };
  const base = `/spaces/${space.key}`;
  const addresses = [
    '/admin/import-space',
    '/admin/scim',
    '/admin/automation',
    `${base}/people`,
    `${base}/settings/automation`,
    `${base}/content?owner_id=${me.user.id}&from=2026-01-01`,
    '/search?q=narrow',
  ];
  const found: string[] = [];
  const measure = async (address: string) => {
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: HEIGHT });
      const wide = await page.evaluate(overflow);
      if (wide) found.push(`${address} at ${width}: ${wide.beyond}px ${wide.culprits.join(' | ')}`);
      const cut = await page.evaluate(cutTabs);
      if (cut.length > 0) found.push(`${address} at ${width}: tabs outside the window: ${cut.join(', ')}`);
    }
  };
  for (const address of addresses) {
    await page.setViewportSize({ width: WIDTHS[0] ?? 360, height: HEIGHT });
    await page.goto(address);
    await page.waitForLoadState('networkidle');
    await expect(page.locator('main h1').first()).toBeVisible();
    await measure(address);
    if (address.endsWith('automation')) {
      await page.getByRole('tab', { name: 'Run log' }).click();
      // The row of the run the publish started, so the table is measured with something in it.
      if (address.startsWith(base)) await expect(page.getByRole('row').nth(1)).toBeVisible();
      await page.waitForLoadState('networkidle');
      await measure(`${address}, run log`);
    }
  }
  expect(found).toEqual([]);
});
