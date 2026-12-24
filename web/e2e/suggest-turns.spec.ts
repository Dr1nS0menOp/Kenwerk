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

/** The panel beside the draft, opened from its tool, which says how many proposals the text holds. */
async function openPanel(page: Page, open: number) {
  const row = page.getByRole('toolbar', { name: 'Formatting' });
  const tool = page.getByRole('button', { name: `Proposals, ${open} open` });
  const more = row.getByRole('button', { name: 'More tools' });
  await expect(row).toBeVisible();
  if ((await more.isVisible()) && (await more.getAttribute('aria-expanded')) !== 'true') await more.click();
  await tool.click();
  const panel = page.getByRole('complementary', { name: 'Proposals' });
  await expect(panel).toBeVisible();
  return panel;
}

// Wave SG4: the panel, its keys, the comments on a proposal and the setting of the space.
test.describe('the Proposals panel', () => {
  let target = '';
  let space: { id: string; key: string };
  let colleagueEmail = '';
  let colleague: Page;

  test.beforeEach(async ({ browser, page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    space = await newSpace(page, 'Panel');
    colleagueEmail = `${unique('panel')}@example.com`;
    const id = await createUser(browser, colleagueEmail);
    await grant(page, space.id, { type: 'user', id }, [...EDITOR, 'comment.add']);
    target = await publishedPage(page, space.id, 'Panel', 'Start.');
    const info = await page.request.get(`/api/v1/pages/${target}/collab?level=2`);
    const { enabled } = (await info.json()) as { enabled: boolean };
    test.skip(enabled, 'people edit together here; collab.spec.ts has the panel with them');
    colleague = await asPerson(browser, colleagueEmail);
    await suggesting(colleague, target);
    await typeAtEnd(colleague, ' Theirs.');
    await share(colleague);
  });

  test.afterEach(async () => {
    await colleague?.context().close();
  });

  test('Reject all takes only the proposals of the person who was chosen, and one Undo brings them back', async ({
    page,
  }) => {
    await suggesting(page, target);
    await editor(page).click();
    await page.keyboard.press('Control+Home');
    await page.keyboard.type('Mine. ');
    const proposed = editor(page).locator('ins.diff-ins');
    await expect(proposed).toHaveText(['Mine. ', ' Theirs.']);
    const panel = await openPanel(page, 2);
    await expect(panel.locator('.proposal-row')).toHaveCount(2);
    await expect(panel.getByText('A proposal you did not share yet is only in your draft.')).toBeVisible();
    await checkAccessibility(page);

    const name = colleagueEmail.split('@')[0]!;
    await panel.getByRole('button', { name: 'By: Everyone' }).click();
    await page.getByRole('menuitem', { name }).click();
    await expect(panel.locator('.proposal-row')).toHaveCount(1);
    await panel.getByRole('button', { name: 'Reject all' }).click();
    const sure = page.getByRole('dialog', { name: 'Reject all' });
    await expect(sure).toContainText(`1 proposal by ${name} is taken out of the text.`);
    await sure.getByRole('button', { name: 'Reject all' }).click();
    await expect(proposed).toHaveText(['Mine. ']);
    await expect(panel.getByText('This person has no open proposals here any more.')).toBeVisible();
    await editor(page).click();
    await page.keyboard.press('Control+z');
    await expect(proposed).toHaveText(['Mine. ', ' Theirs.']);

    await panel.getByRole('button', { name: 'Preview' }).click();
    await page.getByRole('menuitem', { name: 'Without proposals' }).click();
    const preview = page.getByRole('dialog', { name: 'Preview' });
    await expect(preview.locator('.prose')).toHaveText('Start.');
    await preview.getByRole('button', { name: 'Close' }).click();
  });

  test('the keys turn Suggest changes on and go from one proposal to the next', async ({ page }) => {
    await page.goto(`/pages/${target}/edit`);
    await expect(editor(page).locator('ins.diff-ins')).toHaveText(' Theirs.');
    await editor(page).click();
    await page.keyboard.press('Control+Home');
    await page.keyboard.press('Control+F8');
    await expect(page.locator('.edit-bar').getByText('Suggesting', { exact: true })).toBeVisible();
    const card = page.getByRole('toolbar', { name: 'Proposal' });
    await expect(card).toHaveCount(0);
    await page.keyboard.press('F8');
    await expect(card).toContainText(`Added text by ${colleagueEmail.split('@')[0]}`);
    await page.keyboard.press('Control+Home');
    await expect(card).toHaveCount(0);
    await page.keyboard.press('Shift+F8');
    await expect(card).toBeVisible();
    await page.keyboard.press('Control+F8');
    await expect(page.locator('.edit-bar').getByText('Suggesting', { exact: true })).toHaveCount(0);
  });

  test('people talk about a proposal, its author hears of it, and the decision ends the talk', async ({
    browser,
    page,
  }) => {
    await page.goto(`/pages/${target}/edit`);
    const panel = await openPanel(page, 1);
    await panel.getByRole('button', { name: 'Comment', exact: true }).click();
    await panel.getByRole('textbox', { name: 'Write a comment' }).fill('Why this?');
    await panel.getByRole('button', { name: 'Post', exact: true }).click();
    await expect(panel.locator('.comment').getByText('Why this?')).toBeVisible();
    await checkAccessibility(page);

    await colleague.goto('/');
    await colleague.getByRole('button', { name: /^Notifications/ }).click();
    await expect(colleague.getByText(/commented on Panel/)).toBeVisible();
    const readerEmail = `${unique('reader')}@example.com`;
    const readerId = await createUser(browser, readerEmail);
    await grant(page, space.id, { type: 'user', id: readerId }, ['space.view', 'comment.add']);
    const reader = await asPerson(browser, readerEmail);
    await reader.goto(`/pages/${target}`);
    await expect(reader.locator('.prose').first()).toContainText('Start.');
    await expect(reader.getByText('Why this?')).toHaveCount(0);
    await reader.context().close();

    await panel.getByRole('button', { name: 'Back to all proposals' }).click();
    await expect(panel.getByRole('button', { name: '1 comment' })).toBeVisible();
    await panel.getByRole('button', { name: 'Accept', exact: true }).click();
    await expect(panel.getByText('No open proposals.', { exact: false })).toBeVisible();
    await (await openStep(page, 'Publish')).getByRole('button', { name: 'Publish', exact: true }).click();
    await expect(editor(page)).toHaveCount(0);
    await colleague.goto(`/pages/${target}/edit?panel=proposals`);
    const theirs = colleague.getByRole('complementary', { name: 'Proposals' });
    await theirs.getByRole('tab', { name: 'Decided' }).click();
    await expect(theirs.locator('.proposal-row')).toContainText('Accepted by Admin');
  });

  test('on a narrow window going to a proposal closes the panel that lies over it', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto(`/pages/${target}/edit?panel=proposals`);
    const panel = page.getByRole('complementary', { name: 'Proposals' });
    await panel.locator('.proposal-goto').click();
    await expect(panel).toHaveCount(0);
    await expect(page.getByRole('toolbar', { name: 'Proposal' })).toBeVisible();
    await expect(editor(page)).toBeFocused();
  });

  test('where a space says so, the editor opens with Suggest changes on', async ({ page }) => {
    await page.goto(`/spaces/${space.key}/settings?section=statuses`);
    await page.getByRole('switch', { name: 'Edits start as proposals' }).click();
    await expect
      .poll(async () => {
        const res = await page.request.get(`/api/v1/pages/${target}`);
        return JSON.stringify(((await res.json()) as { features: unknown }).features);
      })
      .toContain('"edits_start_as_proposals":true');
    await page.goto(`/pages/${target}/edit`);
    await expect(page.locator('.edit-bar').getByText('Suggesting', { exact: true })).toBeVisible();
    await page.goto(`/pages/${await publishedPage(page, space.id, 'Second', 'Text.')}/edit`);
    await typeAtEnd(page, ' More.');
    await expect(editor(page).locator('ins.diff-ins')).toHaveText(' More.');
  });
});
