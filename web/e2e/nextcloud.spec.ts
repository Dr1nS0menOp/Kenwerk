// SPDX-License-Identifier: Apache-2.0
// The Nextcloud connection in the browser (spec 127, wave NC1). The test installation has no
// Nextcloud and leaves the part off, so the screens get their answers here; the server side, with a
// stand-in Nextcloud, is tested in internal/nextcloud and internal/app/nextcloud_test.go.
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, createUser, expect, login, test, unique } from './helpers';

const CONNECTION = 'a1b2c3d4-0000-4000-8000-000000000127';

/** The group Instance of the sidebar of the administration. */
const instanceGroup = (page: Page) =>
  page
    .locator('.settings-group')
    .filter({ has: page.getByRole('button', { name: 'Instance', exact: true }) });

/** Tells the screen the part is on, without turning it on for the other suites. */
async function partOn(page: Page) {
  await page.route('**/api/v1/system/capabilities', async (route) => {
    const response = await route.fetch();
    const on = (await response.json()) as Record<string, boolean>;
    return route.fulfill({ response, json: { ...on, nextcloud: true } });
  });
}

const WORKING = {
  id: CONNECTION,
  kind: 'nextcloud',
  name: 'Company files',
  address: 'https://cloud.example.com',
  client_id: 'kenwerk',
  client_secret_set: true,
  client_secret_locked: null,
  internal_network: false,
  link_who: 'everyone_but_guests',
  link_groups: null,
  spaces_where: 'every',
  spaces: null,
  allow_copy: true,
  share_links: false,
  share_max_days: 30,
  share_password_required: false,
  status: 'working',
  version: '31.0.2',
  checked_at: '2026-12-20T09:00:00Z',
  linked_accounts: 3,
};

const REDIRECT = 'http://localhost:8080/api/v1/tools/nextcloud/callback';

test('with the part off, Instance has no Connections and the routes are not there', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/connections');
  await expect(page.getByText(/experimental part, and it is off/)).toBeVisible();
  await expect(instanceGroup(page).getByRole('link', { name: 'Connections' })).toHaveCount(0);
  expect((await page.request.get('/api/v1/admin/tool-connections')).status()).toBe(404);
  expect((await page.request.get('/api/v1/me/tools')).status()).toBe(404);
  await page.goto('/me/security');
  await expect(page.getByRole('link', { name: 'See connected tools' })).toHaveCount(0);
});

test('a system administrator sees the connection, its status and the address to register', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  await partOn(page);
  await page.route('**/api/v1/admin/tool-connections', (route) =>
    route.fulfill({ json: { connections: [WORKING], redirect_address: REDIRECT } }),
  );
  await page.route(`**/api/v1/admin/tool-connections/${CONNECTION}/check`, (route) =>
    route.fulfill({ json: { connection: WORKING, redirect: '/admin/connections?check=working' } }),
  );
  await page.goto('/admin/connections');
  await expect(page.getByRole('heading', { name: 'Connections', level: 1 })).toBeVisible();
  await expect(instanceGroup(page).getByRole('link', { name: 'Connections' })).toBeVisible();
  await expect(page.getByLabel('Redirection address')).toHaveValue(REDIRECT);
  await expect(page.getByText('Working', { exact: true })).toBeVisible();
  await expect(page.getByText('· 3 linked accounts')).toBeVisible();
  // The secret is never in the form: only whether one is set.
  await expect(page.getByText('A client secret is set. It is never shown.')).toBeVisible();
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByText('The sign-in worked: the connection is ready.')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Read more in the documentation' })).toHaveAttribute(
    'href',
    /operations\/nextcloud\.md$/,
  );
  await checkAccessibility(page);
});

test('an administrator who is not a system administrator is told so, and the connection is not read', async ({
  page,
  browser,
}) => {
  const email = `${unique('clerk')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'administrator']);
  await login(page, email);
  await partOn(page);
  let read = false;
  await page.route('**/api/v1/admin/tool-connections', (route) => {
    read = true;
    return route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'Forbidden.' } } });
  });
  await page.goto('/admin/connections');
  await expect(
    page.getByText('Only a system administrator sees and changes the connection to Nextcloud.'),
  ).toBeVisible();
  expect(read).toBe(false);
});

test('a person links their account through Nextcloud, and unlinks it', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await partOn(page);
  let linked = false;
  let unlinked = false;
  await page.route('**/api/v1/me/tools', (route) =>
    route.fulfill({
      json: {
        tools: [
          {
            connection_id: CONNECTION,
            name: 'Company files',
            address: 'https://cloud.example.com',
            may_link: true,
            account:
              linked && !unlinked
                ? {
                    remote_user: 'robin',
                    linked_at: '2026-12-20T09:00:00Z',
                    last_used_at: null,
                    needs_relink: false,
                  }
                : null,
          },
        ],
      },
    }),
  );
  // Nextcloud's sign-in happens elsewhere; its return ends on Connected tools, where the person
  // finishes the link from their own session.
  await page.route('**/api/v1/me/tools/nextcloud/link', (route) =>
    route.fulfill({ json: { redirect: '/me/tools?link=confirm' } }),
  );
  await page.route('**/api/v1/me/tools/nextcloud/confirm', (route) => {
    linked = true;
    return route.fulfill({ status: 204 });
  });
  await page.route('**/api/v1/me/tools/nextcloud', (route) => {
    unlinked = route.request().method() === 'DELETE';
    return route.fulfill({ status: 204 });
  });
  await page.goto('/me/security');
  await page.getByRole('link', { name: 'See connected tools' }).click();
  await expect(page.getByRole('heading', { name: 'Connected tools', level: 1 })).toBeVisible();
  await expect(page.getByRole('row', { name: /Company files/ })).toContainText('Not linked');
  await page.getByRole('button', { name: 'Link your account' }).click();
  await expect(page.getByText('Nextcloud sent you back.', { exact: false })).toBeVisible();
  await expect(page.getByRole('row', { name: /Company files/ })).toContainText('Not linked');
  await page.getByRole('button', { name: 'Finish linking' }).click();
  await expect(page.getByText('Your account is linked.')).toBeVisible();
  await expect(page.getByRole('row', { name: /Company files/ })).toContainText('Linked as robin');
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Unlink' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Unlink' }).click();
  await expect.poll(() => unlinked).toBe(true);
  await expect(page.getByRole('row', { name: /Company files/ })).toContainText('Not linked');
});

test('a person no longer let in sees their account only to unlink it', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await partOn(page);
  let unlinked = false;
  await page.route('**/api/v1/me/tools', (route) =>
    route.fulfill({
      json: {
        tools: unlinked
          ? []
          : [
              {
                connection_id: CONNECTION,
                name: 'Company files',
                address: 'https://cloud.example.com',
                may_link: false,
                account: {
                  remote_user: 'robin',
                  linked_at: '2026-12-20T09:00:00Z',
                  last_used_at: null,
                  needs_relink: true,
                },
              },
            ],
      },
    }),
  );
  await page.route('**/api/v1/me/tools/nextcloud', (route) => {
    unlinked = route.request().method() === 'DELETE';
    return route.fulfill({ status: 204 });
  });
  await page.goto('/me/tools');
  const row = page.getByRole('row', { name: /Company files/ });
  await expect(row).toContainText('no longer let you use this tool');
  await expect(row.getByRole('button', { name: 'Link again' })).toHaveCount(0);
  await expect(page.getByText('Your link to Company files stopped working', { exact: false })).toHaveCount(0);
  await checkAccessibility(page);
  await row.getByRole('button', { name: 'Unlink' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Unlink' }).click();
  await expect.poll(() => unlinked).toBe(true);
  await expect(page.getByText('This instance connects to no tool.')).toBeVisible();
});

test('a link that stopped working asks the person to link again', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await partOn(page);
  await page.route('**/api/v1/me/tools', (route) =>
    route.fulfill({
      json: {
        tools: [
          {
            connection_id: CONNECTION,
            name: 'Company files',
            address: 'https://cloud.example.com',
            may_link: true,
            account: {
              remote_user: 'robin',
              linked_at: '2026-12-20T09:00:00Z',
              last_used_at: '2026-12-20T10:00:00Z',
              needs_relink: true,
            },
          },
        ],
      },
    }),
  );
  await page.goto('/me/tools?link=failed');
  await expect(page.getByText('Your account could not be linked.', { exact: false })).toBeVisible();
  await expect(page.getByText('Your link to Company files stopped working', { exact: false })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Link again' })).toBeVisible();
  await checkAccessibility(page);
});
