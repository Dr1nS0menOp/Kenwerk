// SPDX-License-Identifier: Apache-2.0
// Spec 074, wave GT2 in the browser: the form of a template, its check step, and the
// sections of the template editor, by keyboard where a person would use one.
import type { Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  createUser,
  EDITOR,
  editorSettled,
  escapeAgainAndAgain,
  expect,
  grant,
  idleOut,
  login,
  newSpace,
  paragraph,
  PASSWORD,
  shortSession,
  signInAgainAndMove,
  test,
  unique,
} from './helpers';

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

type Spec = Record<string, unknown> & { name: string };

/** A template of a space whose text asks each question alone in its paragraph. */
async function makeTemplate(
  page: Page,
  spaceId: string,
  name: string,
  specs: Spec[],
  steps: { title: string; fields: string[] }[] = [],
) {
  const document = {
    type: 'doc',
    content: specs.map((s) => ({
      type: 'paragraph',
      content: [{ type: 'templateField', attrs: { name: s.name, kind: 'line' } }],
    })),
  };
  const made = await page.request.post(`/api/v1/spaces/${spaceId}/templates`, { data: { name, document } });
  expect(made.status(), await made.text()).toBe(201);
  const id = ((await made.json()) as { id: string }).id;
  const fields = await page.request.put(`/api/v1/templates/${id}/fields`, { data: { fields: specs, steps } });
  expect(fields.status(), await fields.text()).toBe(200);
  return id;
}

/** Opens the form of a template from Create, through the gallery. */
async function openForm(page: Page, spaceKey: string, name: string) {
  await page.goto(`/spaces/${spaceKey}/overview`);
  await page.getByRole('button', { name: 'More to create' }).click();
  await page.getByRole('menuitem', { name: 'Start from template' }).click();
  const gallery = page.getByRole('dialog', { name: 'Start from a template' });
  const find = gallery.getByRole('combobox', { name: 'Find a template' });
  await find.fill(name);
  await expect(gallery.getByRole('option', { name: new RegExp(name) })).toBeVisible();
  // Enter uses the template the preview loaded, so the preview comes first.
  await expect(gallery.locator('.prose')).toBeVisible();
  await find.press('Enter');
  const form = page.getByRole('dialog', { name });
  await expect(form).toBeVisible();
  return form;
}

test('the form by keyboard: errors beside the field and in a summary, never while typing (TPL-321, TPL-322)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Form errors');
  const name = unique('Request');
  await makeTemplate(page, space.id, name, [
    { name: 'Name', kind: 'line', required: true, min_length: 3 },
    { name: 'Hours', kind: 'number', min: 1, max: 40 },
  ]);
  const form = await openForm(page, space.key, name);
  const who = form.getByLabel('Name (required)');
  const hours = form.getByLabel('Hours');
  await checkAccessibility(page);

  // Typing in an empty field shows no error; leaving it does, in words beside it.
  await who.focus();
  await page.keyboard.type('A');
  await expect(form.locator('.field-error')).toHaveCount(0);
  await page.keyboard.press('Tab');
  await expect(form.getByText('Enter at least 3 characters.')).toBeVisible();
  await expect(who).toHaveAttribute('aria-invalid', 'true');
  // The error goes as soon as the answer is right.
  await who.focus();
  await page.keyboard.type('da');
  await expect(form.getByText('Enter at least 3 characters.')).toHaveCount(0);

  // Next with an error moves the focus to a summary that links to the field.
  await hours.fill('50');
  await hours.press('Enter');
  const summary = form.getByRole('alert').filter({ hasText: 'Some answers need a change' });
  await expect(summary).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(summary.getByRole('link', { name: 'Hours: Enter a number of at most 40.' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(hours).toBeFocused();
  await checkAccessibility(page);
  await hours.fill('7,5');
  await expect(
    form
      .locator('.field-error')
      .filter({ hasText: 'Enter a number with at most 0 digits after the decimal sign.' }),
  ).toBeVisible();
  await hours.fill('8');
  await hours.press('Enter');

  // The check step lists the answers with a way back to each, and the page it will make.
  await expect(form.getByRole('heading', { name: 'Check before making' })).toBeVisible();
  await expect(form.getByRole('definition').filter({ hasText: 'Ada' })).toBeVisible();
  await expect(form.getByText('The pages start as drafts of yours')).toBeVisible();
  await checkAccessibility(page);
  await form.getByRole('button', { name: 'Change Hours' }).click();
  await expect(hours).toBeFocused();
  await expect(hours).toHaveValue('8');
  await hours.press('Enter');
  await form.getByRole('button', { name: 'Create 1 draft' }).click();
  await expect(page.getByLabel('Title', { exact: true })).toBeVisible();
  await expect(page.locator('.prose.editing')).toContainText('Ada');
});

test.describe('leaving a template that is not saved', () => {
  const question = (page: Page) => page.getByRole('dialog', { name: 'Leave without saving?' });
  const text = (page: Page) => page.locator('.prose.editing');

  const openText = (page: Page) =>
    page.getByRole('link', { name: 'Write the text of the first page' }).click();

  /** Opens the editor of a new template through its settings, so Back and Close have somewhere to go. */
  async function openTemplate(page: Page) {
    const space = await newSpace(page, 'Unsaved template');
    const made = await page.request.post(`/api/v1/spaces/${space.id}/templates`, {
      data: { name: unique('Unsaved'), document: paragraph('Start.') },
    });
    expect(made.status(), await made.text()).toBe(201);
    const { id } = (await made.json()) as { id: string };
    await page.goto(`/templates/${id}/settings`);
    await openText(page);
    await expect(text(page)).toContainText('Start.');
    return id;
  }

  async function typeAtTheEnd(page: Page, words: string) {
    await text(page).click();
    await editorSettled(page);
    await page.keyboard.press('Control+End');
    await page.keyboard.type(words);
  }

  for (const [way, leave] of Object.entries({
    Close: (page: Page) => page.locator('.edit-close').click(),
    Back: (page: Page) => page.evaluate(() => window.history.back()),
    'a link': (page: Page) => page.getByRole('link', { name: 'Settings of this template' }).click(),
  })) {
    test(`${way} asks first, and Cancel keeps the text`, async ({ page }) => {
      const id = await openTemplate(page);
      await typeAtTheEnd(page, ' Typed.');
      await leave(page);
      await expect(question(page)).toBeVisible();
      await question(page).getByRole('button', { name: 'Cancel' }).click();
      await expect(page).toHaveURL(new RegExp(`/templates/${id}/edit$`));
      await expect(text(page)).toContainText('Start. Typed.');
      await leave(page);
      await question(page).getByRole('button', { name: 'Leave without saving' }).click();
      await expect(page).not.toHaveURL(new RegExp(`/templates/${id}/edit$`));
    });
  }

  test('Back after a yes takes the place of the template in the history', async ({ page }) => {
    await openTemplate(page);
    await typeAtTheEnd(page, ' Typed.');
    const steps = await page.evaluate(() => window.history.length);
    await page.evaluate(() => window.history.back());
    await question(page).getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page).toHaveURL(/\/settings$/);
    expect(await page.evaluate(() => window.history.length)).toBe(steps);
  });

  test('the end of a session goes to the login screen without the question', async ({ page }) => {
    await shortSession(page);
    await openTemplate(page);
    await typeAtTheEnd(page, ' Typed.');
    await idleOut(page);
    await signInAgainAndMove(page);
  });

  test('closing the tab is asked by the browser', async ({ page }) => {
    await openTemplate(page);
    await typeAtTheEnd(page, ' Typed.');
    const asked = page.waitForEvent('dialog');
    const closing = page.close({ runBeforeUnload: true });
    const dialog = await asked;
    expect(dialog.type()).toBe('beforeunload');
    await dialog.dismiss();
    await closing;
    await expect(text(page)).toContainText('Start. Typed.');
  });

  test('a template that is not changed, or is saved, asks nothing', async ({ page }) => {
    await openTemplate(page);
    await page.locator('.edit-close').click();
    await expect(page).toHaveURL(/\/settings$/);
    await openText(page);
    await expect(text(page)).toContainText('Start.');
    await typeAtTheEnd(page, ' Typed.');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('Draft saved')).toBeVisible();
    await page.getByRole('link', { name: 'Settings of this template' }).click();
    await expect(page).toHaveURL(/\/settings$/);
  });

  test('Draft saved goes away at the first change after it', async ({ page }) => {
    await openTemplate(page);
    await typeAtTheEnd(page, ' Typed.');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('Draft saved')).toBeVisible();
    await typeAtTheEnd(page, ' More.');
    await expect(page.getByText('Draft saved')).toHaveCount(0);
  });
});

test('Back and a refusal of the server keep every answer, and closing asks first (TPL-324, TPL-332)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Form answers');
  const name = unique('Kick-off');
  await makeTemplate(
    page,
    space.id,
    name,
    [
      { name: 'Topic', kind: 'line', required: true },
      { name: 'Tools', kind: 'choices', options: ['Laptop', 'Phone', 'Badge'] },
      { name: 'Remote', kind: 'yesno' },
    ],
    [
      { title: 'About', fields: ['Topic'] },
      { title: 'Equipment', fields: ['Tools', 'Remote'] },
    ],
  );
  const form = await openForm(page, space.key, name);
  await expect(form.getByRole('status').filter({ hasText: 'Step 1 of 3' })).toBeVisible();
  await form.getByLabel('Topic (required)').fill('Roadmap');
  await form.getByRole('button', { name: 'Next' }).click();
  await expect(form.getByRole('status').filter({ hasText: 'Step 2 of 3' })).toBeVisible();
  await form.getByRole('checkbox', { name: 'Phone' }).check();
  await form.getByRole('checkbox', { name: 'Remote' }).check();
  await form.getByRole('button', { name: 'Back' }).click();
  await expect(form.getByLabel('Topic (required)')).toHaveValue('Roadmap');
  await form.getByRole('button', { name: 'Next' }).click();
  await expect(form.getByRole('checkbox', { name: 'Phone' })).toBeChecked();

  // The server refuses an answer the browser took: the words stand beside the field, and
  // every other answer stays.
  await page.route('**/sets/check', (route) =>
    route.fulfill({
      status: 400,
      contentType: 'application/json',
      body: JSON.stringify({
        error: {
          code: 'invalid_answers',
          message: 'Some answers need a change.',
          fields: [
            {
              field: 'Topic',
              problem: 'too_long',
              params: { max: '3' },
              message: 'Enter at most 3 characters.',
            },
          ],
        },
      }),
    }),
  );
  await form.getByRole('button', { name: 'Next' }).click();
  await expect(form.getByLabel('Topic (required)')).toHaveValue('Roadmap');
  await expect(form.getByText('Enter at most 3 characters.').first()).toBeVisible();
  await page.unroute('**/sets/check');
  await form.getByLabel('Topic (required)').fill('Q3');
  await form.getByRole('button', { name: 'Next' }).click();
  await expect(form.getByRole('checkbox', { name: 'Phone' })).toBeChecked();

  // Escape asks before the answers are lost; Cancel keeps them.
  await page.keyboard.press('Escape');
  const asking = page.getByRole('dialog', { name: 'Close the form' });
  await expect(asking).toBeVisible();
  await asking.getByRole('button', { name: 'Cancel' }).click();
  await expect(form.getByRole('checkbox', { name: 'Phone' })).toBeChecked();
  // Also when Escape is pressed more often than the browser lets a page hold it.
  await escapeAgainAndAgain(page, 9);
  if (await asking.isVisible()) await asking.getByRole('button', { name: 'Cancel' }).click();
  await expect(form.getByRole('checkbox', { name: 'Phone' })).toBeChecked();
  await form.getByRole('button', { name: 'Close', exact: true }).click();
  await asking.getByRole('button', { name: 'Close and lose the answers' }).click();
  await expect(form).toHaveCount(0);
});

test('the sections of the template editor by keyboard: a set three levels deep, a question and a step (TPL-1010 to TPL-1012)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Template editor');
  const name = unique('Onboarding');
  const id = await makeTemplate(page, space.id, name, [{ name: 'Topic', kind: 'line' }]);

  // Pages: added and indented with the keyboard only, no dragging.
  await page.goto(`/templates/${id}/settings?section=pages`);
  const pages = page.getByRole('region', { name: 'Pages this template makes' });
  for (const entry of ['Equipment', 'Laptop', 'Charger']) {
    await pages.getByLabel('Name of the page').fill(entry);
    await pages.getByLabel('Name of the page').press('Enter');
    await expect(pages.getByRole('cell', { name: entry, exact: true })).toBeVisible();
  }
  await pages
    .getByRole('row', { name: /^Laptop/ })
    .getByRole('button', { name: 'Indent one level' })
    .focus();
  await page.keyboard.press('Enter');
  await expect(pages.getByRole('status')).toHaveText('This template makes up to 4 pages, 3 levels deep.');
  await pages
    .getByRole('row', { name: /^Charger/ })
    .getByRole('button', { name: 'Indent one level' })
    .press('Enter');
  await expect(pages.getByRole('cell', { name: 'Charger', exact: true })).toHaveAttribute('data-depth', '2');
  await pages
    .getByRole('row', { name: /^Charger/ })
    .getByRole('button', { name: 'Indent one level' })
    .press('Enter');
  await expect(pages.getByRole('status')).toHaveText('This template makes up to 4 pages, 4 levels deep.');
  await pages
    .getByRole('row', { name: /^Charger/ })
    .getByRole('button', { name: 'Outdent one level' })
    .press('Enter');
  await expect(pages.getByRole('status')).toHaveText('This template makes up to 4 pages, 3 levels deep.');
  await checkAccessibility(page);

  // Form: a question's settings in a dialog, and a step.
  await page.getByRole('link', { name: 'Form' }).click();
  await expect(page.getByRole('heading', { name: 'Form', level: 1 })).toBeVisible();
  await page.getByRole('button', { name: 'Settings of Topic' }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Settings of Topic' });
  await dialog.getByLabel('Kind of answer').selectOption('number');
  await dialog.getByLabel('Lowest', { exact: true }).fill('5');
  await dialog.getByLabel('Highest', { exact: true }).fill('1');
  await dialog.getByRole('button', { name: 'Keep these settings' }).press('Enter');
  await expect(dialog.getByText('The lowest number cannot be above the highest.')).toBeVisible();
  await checkAccessibility(page);
  await dialog.getByLabel('Highest', { exact: true }).fill('10');
  await dialog.getByRole('button', { name: 'Keep these settings' }).press('Enter');
  await expect(dialog).toHaveCount(0);
  await page.getByRole('button', { name: 'Add a step' }).press('Enter');
  await page.getByLabel('Step of Topic').selectOption({ label: 'Step 1' });
  await page.getByRole('button', { name: 'Save', exact: true }).press('Enter');
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole('row', { name: /Topic/ }).getByRole('cell', { name: 'A number' }),
  ).toBeVisible();

  // Versions: each save is a version, with what it changed.
  await page.getByRole('link', { name: 'Versions' }).click();
  await page.getByRole('button', { name: /Changes in version 1/ }).press('Enter');
  await expect(page.getByRole('region', { name: 'What version 1 changed' })).toBeVisible();
  await checkAccessibility(page);
});

test('/ offers the values of a guided template and links to the pages of its set (TPL-1013)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Template values');
  await page.goto(`/spaces/${space.key}/templates`);
  const name = unique('Project');
  // A space without templates offers the first through its empty block, which asks for the name (spec 100).
  await page.getByRole('button', { name: 'New template' }).click();
  const naming = page.getByRole('dialog', { name: 'New template' });
  await naming.getByLabel('New template name').fill(name);
  await naming.getByRole('button', { name: 'Create' }).click();
  const pages = page.getByRole('region', { name: 'Pages this template makes' });
  await pages.getByLabel('Name of the page').fill('Risks');
  await pages.getByRole('button', { name: 'Add a page' }).click();
  await expect(pages.getByRole('cell', { name: 'Risks', exact: true })).toBeVisible();
  await page.locator('.prose.editing').first().click();
  await editorSettled(page);
  await page.keyboard.type('/value');
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Value of the template' });
  await dialog.getByLabel('Which value').selectOption({ label: 'Link to Risks' });
  await dialog.getByRole('button', { name: 'Add' }).click();
  await expect(page.locator('.prose.editing [data-value^="entry:"]')).toBeVisible();
});

test('an empty page offers templates beside the editor (ORG-045)', async ({ page }) => {
  const space = await newSpace(page, 'Template panel');
  const created = await page.request.post('/api/v1/pages', {
    data: { space_id: space.id, parent_id: null, title: 'Blank' },
  });
  const { id } = (await created.json()) as { id: string };
  await page.goto(`/pages/${id}/edit`);
  const panel = page.getByRole('complementary', { name: 'Start it from a template' });
  await expect(panel).toBeVisible();
  await panel.getByLabel('Find a template').fill('Meeting');
  await panel.getByRole('button', { name: 'Meeting notes' }).click();
  const gallery = page.getByRole('dialog', { name: 'Start from a template' });
  await expect(gallery.getByRole('option', { name: /Meeting notes/ })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await checkAccessibility(page);
  await gallery.getByRole('button', { name: 'Close' }).click();
  // Typing in the page puts the panel away.
  await page.locator('.prose.editing').click();
  await editorSettled(page);
  await page.keyboard.type('Notes');
  await expect(panel).toHaveCount(0);
});

// Spec 074, wave GT3: conditions.

test('a question a condition shows appears after its cause, is announced, and the focus stays (TPL-1023)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Form conditions');
  const name = unique('Site visit');
  await makeTemplate(page, space.id, name, [
    { name: 'Works on site', kind: 'yesno' },
    {
      name: 'Badge number',
      kind: 'line',
      required: true,
      condition: { match: 'all', tests: [{ subject: 'field', field: 'Works on site', op: 'yes' }] },
    },
  ]);
  const form = await openForm(page, space.key, name);
  const cause = form.getByRole('checkbox', { name: 'Works on site' });
  const badge = form.getByLabel('Badge number (required)');
  await expect(badge).toHaveCount(0);
  await cause.focus();
  await page.keyboard.press('Space');
  await expect(badge).toBeVisible();
  await expect(form.locator('[aria-live="polite"]')).toHaveText('1 more question');
  await expect(cause).toBeFocused();
  await checkAccessibility(page);
  // The new question comes after the one that caused it, in the order of the Tab key.
  await page.keyboard.press('Tab');
  await expect(badge).toBeFocused();
  await page.keyboard.type('B-12');
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Space');
  await expect(badge).toHaveCount(0);
  await expect(form.locator('[aria-live="polite"]')).toHaveText('1 question fewer');
  // Hidden, the required question does not block, and its answer is not sent.
  const sent = page.waitForRequest((r) => r.url().includes('/sets/check'));
  await page.keyboard.press('Enter');
  expect((await sent).postData() ?? '').not.toContain('B-12');
  await expect(form.getByRole('heading', { name: 'Check before making' })).toBeVisible();
});

test('a condition is edited by keyboard, and its sentence says what it means (TPL-1014)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Condition editor');
  const name = unique('Incident');
  const id = await makeTemplate(page, space.id, name, [
    { name: 'Severity', kind: 'choice', options: ['Low', 'High'] },
    { name: 'Statement', kind: 'text' },
  ]);
  await page.goto(`/templates/${id}/settings?section=form`);
  const statementRow = page
    .getByRole('row')
    .filter({ has: page.getByRole('cell', { name: 'Statement', exact: true }) });
  await statementRow.getByRole('button', { name: 'Add a condition' }).click();
  const dialog = page.getByRole('dialog', { name: 'Condition: Statement' });
  // The first test starts on the only earlier question; the value is chosen by keyboard.
  await expect(dialog.getByLabel('Test 1: what is tested')).toHaveValue('Severity');
  await dialog.getByLabel('Test 1: how').selectOption('is');
  await dialog.getByLabel('Test 1: how').focus();
  await page.keyboard.press('Tab');
  await expect(dialog.getByLabel('Test 1: value')).toBeFocused();
  await dialog.getByLabel('Test 1: value').selectOption('High');
  await expect(dialog.getByText('Only when Severity is High')).toBeVisible();
  // A second test of a question that is not earlier is not offered; any of turns the sentence.
  await dialog.getByRole('button', { name: 'Add a test' }).press('Enter');
  await dialog.getByLabel('Test 2: how').selectOption('empty');
  await dialog.getByLabel('Applies when').selectOption('any');
  await expect(dialog.getByText('Only when Severity is High or Severity is empty')).toBeVisible();
  await expect(
    dialog.getByLabel('Test 2: what is tested').locator('option', { hasText: 'Statement' }),
  ).toHaveCount(0);
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Remove test 2' }).press('Enter');
  await dialog.getByRole('button', { name: 'Keep this condition' }).press('Enter');
  await expect(page.getByRole('cell', { name: /Only when Severity is High/ })).toBeVisible();
  await page.getByRole('button', { name: 'Save' }).press('Enter');
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('cell', { name: /Only when Severity is High/ })).toBeVisible();
});

test('approval by keyboard: propose, send back with a reason, approve, withdraw (spec 074, TPL-1030)', async ({
  page,
  browser,
}) => {
  const space = await newSpace(page, 'Approval');
  const email = `${unique('proposer')}@example.com`;
  const proposerId = await createUser(browser, email);
  await grant(page, space.id, { type: 'user', id: proposerId }, [...EDITOR, 'template.propose']);
  const context = await browser.newContext({ baseURL: process.env.BASE_URL ?? 'http://localhost:8080' });
  const proposer = await context.newPage();
  await login(proposer, email, PASSWORD);
  const name = unique('Visitor badge');

  // My templates: the proposer writes a draft, and proposes it from its Versions section.
  await proposer.goto(`/spaces/${space.key}/templates`);
  await expect(proposer.getByRole('heading', { name: 'My templates' })).toBeVisible();
  await proposer.getByRole('textbox', { name: 'New template name' }).fill(name);
  await proposer.getByRole('button', { name: 'Start a draft template' }).press('Enter');
  await expect(proposer).toHaveURL(/\/templates\/.+\/edit/);
  const id = proposer.url().split('/templates/')[1]?.split('/')[0] ?? '';
  await proposer.goto(`/templates/${id}/settings?section=versions`);
  await expect(proposer.getByRole('cell', { name: 'Draft' })).toBeVisible();
  await proposer.getByRole('button', { name: 'Propose version 1' }).press('Enter');
  await expect(
    proposer.getByText('Version 1 waits for a decision by someone who manages templates here.'),
  ).toBeVisible();
  await expect(proposer.getByRole('button', { name: 'Approve version 1' })).toHaveCount(0);

  // The manager finds it waiting, sends it back by keyboard with a reason the author reads.
  await page.goto(`/spaces/${space.key}/templates`);
  const waiting = page.getByRole('region', { name: 'Waiting for approval' });
  await expect(waiting.getByRole('link', { name })).toBeVisible();
  await waiting.getByRole('link', { name }).press('Enter');
  const decision = page.getByRole('group', { name: 'Decision on version 1' });
  await expect(decision).toBeVisible();
  await checkAccessibility(page);
  await decision.getByRole('button', { name: 'Send back' }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Send version 1 back' });
  await dialog.getByLabel('What should change').focus();
  await page.keyboard.type('Add the front desk number');
  await dialog.getByRole('button', { name: 'Send back' }).press('Enter');
  await expect(page.getByText('Sent back by')).toBeVisible();
  await proposer.reload();
  await expect(proposer.getByText('Add the front desk number')).toBeVisible();

  // Proposed again, the manager approves it by keyboard, and it is offered to everyone.
  const changed = await proposer.request.patch(`/api/v1/templates/${id}`, {
    data: { name, document: paragraph('Front desk: 0') },
  });
  expect(changed.ok(), await changed.text()).toBeTruthy();
  await proposer.reload();
  await proposer.getByRole('button', { name: 'Propose version 2' }).press('Enter');
  await page.reload();
  await page.getByRole('button', { name: 'Approve version 2' }).press('Enter');
  await expect(page.getByText('Approved by')).toBeVisible();
  const gallery = await proposer.request.get(`/api/v1/spaces/${space.id}/templates`);
  expect(JSON.stringify(await gallery.json())).toContain(name);

  // Withdrawn by keyboard, with a reason, behind a dialog that names the action.
  await page.getByRole('button', { name: 'Withdraw…' }).press('Enter');
  const withdraw = page.getByRole('dialog', { name: 'Withdraw the template' });
  await withdraw.getByLabel('Why it is withdrawn').focus();
  await page.keyboard.type('Replaced by the new badge process');
  await expect(withdraw.getByRole('button', { name: 'Withdraw the template' })).toBeEnabled();
  await withdraw.getByRole('button', { name: 'Withdraw the template' }).press('Enter');
  await expect(page.getByText('Withdrawn by')).toBeVisible();
  const after = await proposer.request.get(`/api/v1/spaces/${space.id}/templates`);
  expect(JSON.stringify(await after.json())).not.toContain(name);
  await context.close();
});
