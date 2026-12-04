// SPDX-License-Identifier: Apache-2.0
// A pending action from end to end (spec 096, AC-6): an assistant's token asks for a public link,
// a route that answers with a secret; the person approves it in the browser, the link shows
// there, and the result the token reads says only that it was done.
import { adminRequest, createUser, expect, login, newSpace, publishedPage, test, unique } from './helpers';

const BASE_URL = process.env.BASE_URL ?? 'http://localhost:8080';

interface Asked {
  error: { code: string; pending_action: { id: string; url: string } };
}

interface Kept {
  status: string;
  result_status?: number;
  result?: unknown;
}

test('an assistant asks, the person approves in the browser, and the secret stays in the browser', async ({
  page,
  browser,
}) => {
  // Public links on, as the other tests of public pages have them.
  const { api, close } = await adminRequest(browser);
  const on = await api.put('/api/v1/admin/export-policy', {
    data: {
      rules: [],
      limits: {
        max_export_mib: 100,
        max_import_mib: 100,
        public_sites_enabled: true,
        public_links_enabled: true,
      },
    },
  });
  expect(on.status()).toBe(204);
  await close();

  const email = `${unique('approver')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'create_space']);
  await login(page, email);
  const space = await newSpace(page, unique('Handbook'));
  const pageId = await publishedPage(page, space.id, 'Opening hours', 'Open from nine to five.');
  const made = await page.request.post('/api/v1/me/tokens', {
    data: { name: 'Desk assistant', scopes: ['content:read', 'content:share'], assistant: true },
  });
  expect(made.status(), await made.text()).toBe(201);
  const { secret } = (await made.json()) as { secret: string };
  const headers = { Authorization: `Bearer ${secret}` };

  // A context without the person's session: the request comes from the assistant's token.
  const assistant = await browser.newContext({ baseURL: BASE_URL });
  const asked = await assistant.request.put(`/api/v1/pages/${pageId}/public-link`, { headers, data: {} });
  expect(asked.status(), await asked.text()).toBe(403);
  const { error } = (await asked.json()) as Asked;
  expect(error.code).toBe('approval_required');

  await page.goto(new URL(error.pending_action.url).pathname);
  await expect(page.getByRole('heading', { name: 'Desk assistant asks for your approval' })).toBeVisible();
  await page.getByRole('button', { name: 'Approve' }).click();
  const shown = page.getByTestId('pending-secret');
  await expect(shown).toHaveCount(1);
  const link = (JSON.parse((await shown.textContent()) ?? '{}') as { path?: string }).path ?? '';
  expect(link, 'the approving browser shows the new link').toMatch(/^\/links\/[A-Za-z0-9_-]{20,}\/$/);

  // The link was made: the page has it now, as the person reads it. Its address was shown that
  // once: it is kept as a hash, so no later answer holds it.
  const current = await page.request.get(`/api/v1/pages/${pageId}/public-link`);
  expect(current.status(), await current.text()).toBe(200);
  expect(await current.text()).not.toContain(link.split('/')[2]);

  const result = await assistant.request.get(`/api/v1/pending-actions/${error.pending_action.id}/result`, {
    headers,
  });
  expect(result.status()).toBe(200);
  const keptText = await result.text();
  const kept = JSON.parse(keptText) as Kept;
  expect(kept.status).toBe('done');
  expect(kept.result_status).toBe(200);
  expect(kept.result).toEqual({ secret_shown_in_browser: true });
  expect(keptText).not.toContain(link.split('/')[2]);
  await assistant.close();
});
