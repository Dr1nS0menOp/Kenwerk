// SPDX-License-Identifier: Apache-2.0
// The page Cryptography in the browser (spec 112, D20): read-only, in the Security group, for
// administrators.
import { ADMIN, checkAccessibility, createUser, expect, login, PASSWORD, test, unique } from './helpers';

test('an administrator reads what protects the instance, last in Security', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/cryptography');
  await expect(page.getByRole('heading', { name: 'Cryptography', level: 1 })).toBeVisible();
  const security = page
    .locator('.settings-group')
    .filter({ has: page.getByRole('button', { name: 'Security', exact: true }) });
  await expect(security.locator('a.side-link').last()).toContainText('Cryptography');
  for (const heading of [
    'Signatures',
    'Stored files',
    'Secrets and passwords',
    'Connections to this instance',
  ]) {
    await expect(page.getByRole('heading', { name: heading, level: 2 })).toBeVisible();
  }
  await expect(
    page.getByText(/signed with SLH-DSA-SHAKE-256s \(FIPS 205, security category 5\)/),
  ).toBeVisible();
  await expect(page.getByText(/Passwords are stored with Argon2id/)).toBeVisible();
  await checkAccessibility(page);
});

test('a member who types the address is told it does not exist', async ({ browser }) => {
  const email = `${unique('member')}@example.com`;
  await createUser(browser, email);
  const page = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
  await login(page, email, PASSWORD);
  await page.goto('/admin/cryptography');
  await expect(page.getByRole('alert')).toContainText('does not exist');
  expect((await page.request.get('/api/v1/admin/cryptography')).status()).toBe(403);
  await page.context().close();
});
