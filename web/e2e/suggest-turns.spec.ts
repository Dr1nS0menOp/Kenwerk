// SPDX-License-Identifier: Apache-2.0
// Suggest mode where the editing service is not installed (spec 105, wave SG5): people share their
// proposals from the publish step and take turns. With the service, collab.spec.ts has the tests.
import type { Browser, Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  createUser,
  EDITOR,
  expect,
  grant,
  login,
  newSpace,
  paragraph,
  PASSWORD,
  publishedPage,
  test,
  unique,
} from './helpers';

const editor = (page: Page) => page.locator('.prose.editing');

async function asPerson(browser: Browser, email: string): Promise<Page> {
  const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
  const page = await context.newPage();
  await login(page, email, PASSWORD);
  return page;
}

async function suggesting(page: Page, id: string) {
  await page.goto(`/pages/${id}/edit`);
  await expect(editor(page)).toBeVisible();
  const row = page.getByRole('toolbar', { name: 'Formatting' });
  const more = row.getByRole('button', { name: 'More tools' });
  if (await more.isVisible()) await more.click();
  await row.getByRole('button', { name: 'Suggest changes' }).click();
  await expect(page.locator('.edit-bar').getByText('Suggesting', { exact: true })).toBeVisible();
}

async function typeAtEnd(page: Page, text: string) {
  await editor(page).click();
  await page.keyboard.press('Control+End');
  await page.keyboard.type(text);
}

/** Opens the publish step, which is named for what its primary button does. */
async function openStep(page: Page, name: 'Publish' | 'Share proposals') {
  await page.locator('.edit-bar').getByRole('button', { name: 'Publish' }).click();
  const step = page.getByRole('dialog', { name, exact: true });
  await expect(step).toBeVisible();
  return step;
}

async function share(page: Page) {
  const step = await openStep(page, 'Share proposals');
  await step.getByRole('button', { name: 'Share proposals' }).click();
  await expect(page.getByText('The published page did not change.')).toBeVisible();
}

async function versionOf(page: Page, id: string): Promise<{ current_version: number; document: unknown }> {
  const res = await page.request.get(`/api/v1/pages/${id}`);
  expect(res.ok()).toBeTruthy();
  return (await res.json()) as { current_version: number; document: unknown };
}

test.describe('taking turns on proposals', () => {
  let target = '';
  let colleagueEmail = '';

  test.beforeEach(async ({ browser, page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Turns');
    colleagueEmail = `${unique('turn')}@example.com`;
    const colleague = await createUser(browser, colleagueEmail);
    await grant(page, space.id, { type: 'user', id: colleague }, EDITOR);
    target = await publishedPage(page, space.id, 'Turns', 'Start.');
    const info = await page.request.get(`/api/v1/pages/${target}/collab?level=2`);
    const { enabled } = (await info.json()) as { enabled: boolean };
    test.skip(enabled, 'people edit together here, so nobody takes turns');
  });

  test('one person shares two proposals, the next accepts one, rejects one and publishes', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await suggesting(colleague, target);
    await typeAtEnd(colleague, ' One.');
    await colleague.keyboard.press('Control+Home');
    await colleague.keyboard.type('Two ');
    const step = await openStep(colleague, 'Share proposals');
    await expect(step).toContainText('2 proposals go to the people who can edit this page.');
    await expect(step.getByLabel('Summary')).toHaveCount(0);
    await checkAccessibility(colleague);
    await step.getByRole('button', { name: 'Share proposals' }).click();
    await expect(colleague.getByText('The published page did not change.')).toBeVisible();
    expect((await versionOf(page, target)).current_version).toBe(1);

    await page.goto(`/pages/${target}/edit`);
    const proposed = editor(page).locator('ins.diff-ins');
    await expect(proposed).toHaveText(['Two ', ' One.']);
    const card = page.getByRole('toolbar', { name: 'Proposal' });
    await proposed.filter({ hasText: 'One' }).click();
    await expect(card).toContainText(`Added text by ${colleagueEmail.split('@')[0]}`);
    await card.getByRole('button', { name: 'Accept' }).click();
    await proposed.filter({ hasText: 'Two' }).click();
    await card.getByRole('button', { name: 'Reject' }).click();
    await expect(proposed).toHaveCount(0);
    // Undo takes back the last decision alone, and Redo decides it again.
    await page.keyboard.press('Control+z');
    await expect(proposed).toHaveText(['Two ']);
    await page.keyboard.press('Control+y');
    await expect(proposed).toHaveCount(0);

    const publishing = await openStep(page, 'Publish');
    await publishing.getByRole('button', { name: 'Publish', exact: true }).click();
    await expect(editor(page)).toHaveCount(0);
    await expect(page.locator('.prose')).toContainText('Start. One.');
    expect((await versionOf(page, target)).current_version).toBe(2);
    const listed = await page.request.get(`/api/v1/pages/${target}/proposals?state=decided`);
    const { proposals } = (await listed.json()) as { proposals: { state: string }[] };
    expect(proposals.map((p) => p.state).sort()).toEqual(['accepted', 'rejected']);
    await colleague.context().close();
  });

  test('a decision survives a reload, and rejecting everything changes no page', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await suggesting(colleague, target);
    await typeAtEnd(colleague, ' One.');
    await share(colleague);
    await page.goto(`/pages/${target}/edit`);
    await editor(page).locator('ins.diff-ins').click();
    await page.getByRole('toolbar', { name: 'Proposal' }).getByRole('button', { name: 'Reject' }).click();
    await expect(page.getByText('Draft saved')).toBeVisible();
    await page.reload();
    await expect(editor(page)).toHaveText('Start.');
    const step = await openStep(page, 'Share proposals');
    await expect(step).toContainText('Your decisions go to the people who can edit this page.');
    await step.getByRole('button', { name: 'Share proposals' }).click();
    await expect(page.getByText('The published page did not change.')).toBeVisible();
    expect((await versionOf(page, target)).current_version).toBe(1);
    const listed = await page.request.get(`/api/v1/pages/${target}/proposals?state=decided`);
    expect(await listed.text()).toContain('"state":"rejected"');
    await colleague.context().close();
  });

  test('two people share at once: the second is told whose proposals would go, and nothing goes unasked', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await suggesting(colleague, target);
    await suggesting(page, target);
    await typeAtEnd(colleague, ' Theirs.');
    await typeAtEnd(page, ' Mine.');
    await share(colleague);

    const step = await openStep(page, 'Share proposals');
    await step.getByRole('button', { name: 'Share proposals' }).click();
    const told = page.getByRole('dialog', { name: 'The proposals on this page changed' });
    await expect(told).toContainText(`1 proposal by ${colleagueEmail.split('@')[0]}`);
    await checkAccessibility(page);
    await told.getByRole('button', { name: 'See the shared text' }).click();
    const seen = page.getByRole('dialog', { name: 'Preview' });
    await expect(seen).toContainText('Theirs.');
    await seen.getByRole('button', { name: 'Close' }).click();
    await told.getByRole('button', { name: 'Keep editing' }).click();
    await expect(editor(page)).toContainText('Mine.');

    await (await openStep(page, 'Share proposals')).getByRole('button', { name: 'Share proposals' }).click();
    await told.getByRole('button', { name: 'Publish anyway' }).click();
    await expect(page.getByText('The published page did not change.')).toBeVisible();
    await page.goto(`/pages/${target}/edit`);
    await expect(editor(page).locator('ins.diff-ins')).toHaveText([' Mine.']);

    await colleague.goto('/');
    await colleague.getByRole('button', { name: /^Notifications/ }).click();
    await expect(colleague.getByText('published Turns without your proposals')).toBeVisible();
    await colleague.context().close();
  });

  test('a person hears that the shared proposals are of an older version, and that a second text holds more', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await suggesting(colleague, target);
    await typeAtEnd(colleague, ' One.');
    await share(colleague);
    await page.goto(`/pages/${target}/edit`);
    await expect(editor(page).locator('ins.diff-ins')).toHaveText(' One.');
    const behind = page.getByText('The shared proposals are in the text of an older version of this page.', {
      exact: false,
    });
    await expect(behind).toHaveCount(0);
    const made = await page.request.post(`/api/v1/pages/${target}/publish`, {
      data: { title: 'Turns', document: paragraph('Newer.'), base_version: 1 },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    // The second text is one the editing service left, which this installation never had.
    await page.route('**/proposals/shared*', async (route) => {
      const answer = await route.fetch();
      const json = (await answer.json()) as Record<string, unknown>;
      await route.fulfill({ response: answer, json: { ...json, also_typed_together: true } });
    });
    await page.reload();
    await expect(behind).toBeVisible();
    await expect(
      page.getByText('People also left proposals in the text they typed together.', { exact: false }),
    ).toBeVisible();
    await checkAccessibility(page);
    await colleague.context().close();
  });

  test('leaving out proposals of others is asked first, also from the shared text of now', async ({
    browser,
    page,
  }) => {
    const colleague = await asPerson(browser, colleagueEmail);
    await suggesting(colleague, target);
    await typeAtEnd(colleague, ' One.');
    await share(colleague);
    await page.goto(`/pages/${target}/edit`);
    await editor(page).click();
    await page.keyboard.press('Control+a');
    await page.keyboard.type('Mine.');
    await (await openStep(page, 'Publish')).getByRole('button', { name: 'Publish', exact: true }).click();
    const told = page.getByRole('dialog', { name: 'Your text leaves out proposals' });
    await expect(told).toContainText(`1 proposal by ${colleagueEmail.split('@')[0]}`);
    expect((await versionOf(page, target)).current_version).toBe(1);
    await told.getByRole('button', { name: 'Publish anyway' }).click();
    await expect(editor(page)).toHaveCount(0);
    expect((await versionOf(page, target)).current_version).toBe(2);
    await colleague.context().close();
  });

  test('direct edits are published and the proposals beside them shared, in one step', async ({ page }) => {
    await suggesting(page, target);
    await typeAtEnd(page, ' Proposed.');
    const row = page.getByRole('toolbar', { name: 'Formatting' });
    const more = row.getByRole('button', { name: 'More tools' });
    if ((await more.isVisible()) && (await more.getAttribute('aria-expanded')) !== 'true') await more.click();
    await row.getByRole('button', { name: 'Suggest changes' }).click();
    await editor(page).click();
    await page.keyboard.press('Control+Home');
    await page.keyboard.type('Direct. ');
    const step = await openStep(page, 'Publish');
    await expect(step.getByText('Share them')).toBeVisible();
    await step.getByRole('button', { name: 'Publish', exact: true }).click();
    await expect(editor(page)).toHaveCount(0);
    await expect(page.locator('.prose')).toContainText('Direct. Start.');
    const published = await versionOf(page, target);
    expect(published.current_version).toBe(2);
    expect(JSON.stringify(published.document)).not.toContain('Proposed');
    await page.goto(`/pages/${target}/edit`);
    await expect(editor(page).locator('ins.diff-ins')).toHaveText([' Proposed.']);
  });
});
