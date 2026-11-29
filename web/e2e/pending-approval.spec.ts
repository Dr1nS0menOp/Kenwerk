// SPDX-License-Identifier: Apache-2.0
// A pending action from end to end (spec 096, AC-6): an assistant's token asks for a route that
// answers with a secret, the person approves it in the browser, the secret shows there, and the
// result the token reads says only that it was done.
import { createUser, expect, login, newSpace, test, unique } from './helpers';

const BASE_URL = process.env.BASE_URL ?? 'http://localhost:8080';

interface Asked {
  error: { code: string; pending_action: { id: string; url: string } };
}

test('an assistant asks, the person approves in the browser, and the secret stays in the browser', async ({
  page,
  browser,
}) => {
  const email = `${unique('approver')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'create_space']);
  await login(page, email);
  const space = await newSpace(page, unique('Handbook'));
  const made = await page.request.post('/api/v1/me/tokens', {
    data: { name: 'Desk assistant', scopes: ['content:read', 'content:share'], assistant: true },
  });
  expect(made.status(), await made.text()).toBe(201);
  const { secret } = (await made.json()) as { secret: string };
  const headers = { Authorization: `Bearer ${secret}` };

  // A context without the person's session: the request comes from the assistant's token.
  const assistant = await browser.newContext({ baseURL: BASE_URL });
  const asked = await assistant.request.put(`/api/v1/pages/${space.home_page_id}/public-link`, {
    headers,
    data: {},
  });
  expect(asked.status(), await asked.text()).toBe(403);
  const { error } = (await asked.json()) as Asked;
  expect(error.code).toBe('approval_required');

  await page.goto(new URL(error.pending_action.url).pathname);
  await expect(page.getByRole('heading', { name: 'Desk assistant asks for your approval' })).toBeVisible();
  await page.getByRole('button', { name: 'Approve' }).click();
  const shown = page.getByTestId('pending-secret').first();
  await expect(shown).toBeVisible();
  const shownSecret = /[A-Za-z0-9_-]{20,}/.exec((await shown.textContent()) ?? '')?.[0] ?? '';
  expect(shownSecret, 'the approving browser shows the secret').not.toBe('');

  const result = await assistant.request.get(`/api/v1/pending-actions/${error.pending_action.id}/result`, {
    headers,
  });
  expect(result.status()).toBe(200);
  const kept = await result.text();
  expect(kept).toContain('"status":"done"');
  expect(kept).toContain('secret_shown_in_browser');
  expect(kept).not.toContain(shownSecret);
  await assistant.close();
});
