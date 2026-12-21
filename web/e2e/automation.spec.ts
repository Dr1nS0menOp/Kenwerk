// SPDX-License-Identifier: Apache-2.0
// The Automation screen of spec 121 in a real browser: four tabs with an address each, the rules
// with their switch, the instance rules a space only reads, the run log that opens its rows, the
// library of templates and the usage figures.
import type { Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  expect,
  login,
  newSpace,
  publishedPage,
  rulesAsTheForm,
  test,
  unique,
} from './helpers';

const labelWhenPublished = {
  trigger: { kind: 'page.published' },
  actions: [{ type: 'add_label', label: 'seen' }],
};

async function makeRule(page: Page, listPath: string, name: string, definition: object, enabled = false) {
  const res = await page.request.post(`/api/v1${listPath}`, { data: { name, enabled, definition } });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

async function ruleIsOn(page: Page, id: string) {
  const res = await page.request.get(`/api/v1/rules/${id}`);
  return ((await res.json()) as { enabled: boolean }).enabled;
}

/** Publishes a page so that the rules on page.published run, and waits until the log holds the run. */
async function oneRunOf(page: Page, spaceId: string) {
  await publishedPage(page, spaceId, 'Something new', 'x');
  await expect
    .poll(
      async () => {
        const res = await page.request.get(`/api/v1/spaces/${spaceId}/runs`);
        return ((await res.json()) as { runs: unknown[] }).runs.length;
      },
      { timeout: 30_000 },
    )
    .toBeGreaterThan(0);
}

/** Waits until a run has finished: a run just begun has recorded no step yet. */
async function aFinishedRun(page: Page, spaceId: string) {
  await expect
    .poll(
      async () => {
        const res = await page.request.get(`/api/v1/spaces/${spaceId}/runs?status=done`);
        return ((await res.json()) as { runs: unknown[] }).runs.length;
      },
      { timeout: 30_000 },
    )
    .toBeGreaterThan(0);
}

const tabs = (page: Page) => page.getByRole('tablist', { name: 'Automation' });

test.describe('the tabs of the Automation screen', () => {
  test('each tab has an address, and leaving a tab drops the filters it held', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Tabs');
    const base = `/spaces/${space.key}/settings/automation`;
    await page.goto(base);
    await expect(page.getByRole('heading', { name: 'Automation', level: 1 })).toBeVisible();
    await expect(tabs(page).getByRole('tab', { name: 'Rules' })).toHaveAttribute('aria-selected', 'true');
    await checkAccessibility(page);

    for (const [name, path] of [
      ['Run log', '/runs'],
      ['Templates', '/templates'],
      ['Usage', '/usage'],
      ['Rules', ''],
    ] as const) {
      await tabs(page).getByRole('tab', { name }).click();
      await expect(page).toHaveURL(new RegExp(`${base}${path}$`));
      await expect(tabs(page).getByRole('tab', { name })).toHaveAttribute('aria-selected', 'true');
    }

    await page.goto(`${base}/runs?status=failed`);
    await tabs(page).getByRole('tab', { name: 'Templates' }).click();
    await expect(page).toHaveURL(new RegExp(`${base}/templates$`));
  });

  test('an arrow key moves between the tabs, and an address that is no tab is not found', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Arrows');
    const base = `/spaces/${space.key}/settings/automation`;
    await page.goto(base);
    await tabs(page).getByRole('tab', { name: 'Rules' }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(page).toHaveURL(new RegExp(`${base}/runs$`));
    await expect(tabs(page).getByRole('tab', { name: 'Run log' })).toBeFocused();
    await page.goto(`${base}/nonsense`);
    await expect(page.getByText('This page does not exist, or you cannot see it.')).toBeVisible();
  });

  test('the administration shows the same screen, with its rules of the whole instance', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/automation');
    await expect(page.getByRole('heading', { name: 'Automation', level: 1 })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Where: All rules' })).toBeVisible();
    await tabs(page).getByRole('tab', { name: 'Usage' }).click();
    await expect(page).toHaveURL(/\/admin\/automation\/usage$/);
    await expect(page.getByText('Steps that ran')).toBeVisible();
  });
});

test.describe('the rules of a space', () => {
  test('the switch turns a rule off and on at once', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Switch');
    const id = await makeRule(page, `/spaces/${space.id}/rules`, 'Tag pages', labelWhenPublished, true);
    await page.goto(`/spaces/${space.key}/settings/automation`);
    const turn = page.getByRole('switch', { name: 'Turn Tag pages on or off' });
    await expect(turn).toBeChecked();
    await turn.click();
    await expect
      .poll(
        async () =>
          ((await (await page.request.get(`/api/v1/rules/${id}`)).json()) as { enabled: boolean }).enabled,
      )
      .toBe(false);
    await expect(turn).not.toBeChecked();
    await turn.click();
    await expect
      .poll(
        async () =>
          ((await (await page.request.get(`/api/v1/rules/${id}`)).json()) as { enabled: boolean }).enabled,
      )
      .toBe(true);
  });

  test('the switch of a rule with a dangerous step asks for a try and a confirmation, as in the editor', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Danger in the list');
    const title = unique('Archive me');
    await publishedPage(page, space.id, title, 'x');
    const id = await makeRule(page, `/spaces/${space.id}/rules`, 'Archive by hand', {
      trigger: { kind: 'manual' },
      actions: [{ type: 'archive' }],
    });
    await page.goto(`/spaces/${space.key}/settings/automation`);
    const turn = page.getByRole('switch', { name: 'Turn Archive by hand on or off' });
    await turn.click();
    const dialog = page.getByRole('dialog', { name: 'Switch on Archive by hand?' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: /^I have seen what it would do/ })).toBeDisabled();
    expect(await ruleIsOn(page, id)).toBe(false);

    await dialog.getByRole('searchbox', { name: 'A page to try the rule on' }).fill(title);
    await dialog.getByRole('button', { name: title }).click();
    await dialog.getByRole('button', { name: 'Try the rule' }).click();
    await dialog.getByRole('button', { name: /^I have seen what it would do/ }).click();
    await expect(dialog).toHaveCount(0);
    await expect.poll(() => ruleIsOn(page, id)).toBe(true);
    await expect(turn).toBeChecked();
  });

  test('the switch of a rule that goes through the space asks for a try on the whole scope', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Sweep in the list');
    await publishedPage(page, space.id, unique('Marked'), 'x');
    const id = await makeRule(page, `/spaces/${space.id}/rules`, 'Archive the marked', {
      trigger: { kind: 'schedule', every: 'daily', at: '02:00' },
      actions: [
        {
          type: 'for_each',
          set: { kind: 'scope', of: 'space' },
          when: { kind: 'has_label', value: 'archive' },
          steps: [{ type: 'archive' }],
        },
      ],
    });
    await page.goto(`/spaces/${space.key}/settings/automation`);
    const turn = page.getByRole('switch', { name: 'Turn Archive the marked on or off' });
    await turn.click();
    const dialog = page.getByRole('dialog', { name: 'Switch on Archive the marked?' });
    await expect(dialog.getByRole('button', { name: /^I have seen what it would do/ })).toBeDisabled();
    // A sweep is tried on its scope, never on one page.
    await expect(dialog.getByRole('searchbox', { name: 'A page to try the rule on' })).toHaveCount(0);
    await dialog.getByRole('button', { name: 'Try the rule on the whole scope' }).click();
    await expect(dialog.getByText(/^The try looked at \d+ pages?\.$/)).toBeVisible();
    await dialog.getByRole('button', { name: /^I have seen what it would do/ }).click();
    await expect(dialog).toHaveCount(0);
    await expect.poll(() => ruleIsOn(page, id)).toBe(true);
    await expect(turn).toBeChecked();
  });

  test('a dangerous rule that came in by import is off, and its switch asks as well', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Danger by import');
    await page.goto(`/spaces/${space.key}/settings/automation`);
    const dangerous = {
      name: 'Imported archive',
      enabled: true,
      definition: { trigger: { kind: 'manual' }, actions: [{ type: 'archive' }] },
    };
    await page.getByLabel('Import rules').setInputFiles({
      name: 'rules.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify([dangerous])),
    });
    const turn = page.getByRole('switch', { name: 'Turn Imported archive on or off' });
    await expect(turn).not.toBeChecked();
    await turn.click();
    await expect(page.getByRole('dialog', { name: 'Switch on Imported archive?' })).toBeVisible();
  });

  test('a rule that still needs fixing cannot be turned on, and says why', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Needs fixing');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Half done', {
      trigger: { kind: 'page.published' },
      actions: [{ type: 'add_label', label: '' }],
    });
    await page.goto(`/spaces/${space.key}/settings/automation`);
    await expect(page.getByRole('switch', { name: 'Turn Half done on or off' })).toBeDisabled();
    await expect(page.getByText(/Fix (one thing|\d+ things) in the rule first\./)).toBeVisible();
  });

  test('a rule of the instance is shown in a space to be read, with no link, switch or menu', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Read only');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Space tidy', labelWhenPublished, true);
    await makeRule(page, '/admin/rules', 'Instance tidy', labelWhenPublished, true);
    await page.goto(`/spaces/${space.key}/settings/automation`);

    const instance = page.getByRole('row', { name: /Instance tidy/ });
    await expect(instance).toBeVisible();
    await expect(instance.getByRole('link')).toHaveCount(0);
    await expect(instance.getByRole('switch')).toBeDisabled();
    await expect(instance.getByRole('button', { name: /More for/ })).toHaveCount(0);
    await expect(instance.getByText('A rule of the instance. Here it is only read.')).toBeVisible();
    const own = page.getByRole('row', { name: /Space tidy/ });
    await expect(own.getByRole('link', { name: 'Space tidy' })).toBeVisible();
    await expect(own.getByRole('button', { name: 'More for Space tidy' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Where: Acts in this space' })).toBeVisible();
    await page.getByRole('link', { name: 'Automation of the instance' }).click();
    await expect(page).toHaveURL(/\/admin\/automation$/);
    await expect(page.getByRole('row', { name: /Instance tidy/ })).toBeVisible();

    await page.goto(`/spaces/${space.key}/settings/automation?place=space`);
    await expect(page.getByRole('row', { name: /Space tidy/ })).toBeVisible();
    await expect(page.getByRole('row', { name: /Instance tidy/ })).toHaveCount(0);
    await page.goto(`/spaces/${space.key}/settings/automation?place=instance`);
    await expect(page.getByRole('row', { name: /Instance tidy/ })).toBeVisible();
    await expect(page.getByRole('row', { name: /Space tidy/ })).toHaveCount(0);
  });

  test('a sorted column is in the address and marked for screen readers', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Sorted');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Alpha', labelWhenPublished);
    await makeRule(page, `/spaces/${space.id}/rules`, 'Beta', labelWhenPublished);
    await page.goto(`/spaces/${space.key}/settings/automation`);
    const name = page.getByRole('columnheader', { name: 'Name' });
    await expect(name).toHaveAttribute('aria-sort', 'ascending');
    await page.getByRole('columnheader', { name: 'Changed' }).getByRole('button').click();
    await expect(page).toHaveURL(/sort=changed/);
    await expect(page.getByRole('columnheader', { name: 'Changed' })).not.toHaveAttribute(
      'aria-sort',
      'none',
    );
    await page.getByRole('searchbox', { name: 'Search rules by name' }).fill('zzz');
    await expect(page.getByText('No rule fits these filters.')).toBeVisible();
  });

  test('rules are imported from a file of one or several, and all of them exported', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Files');
    await page.goto(`/spaces/${space.key}/settings/automation`);
    const rules = [
      { name: 'First imported', definition: labelWhenPublished },
      { name: 'Second imported', definition: labelWhenPublished },
    ];
    await page.getByLabel('Import rules').setInputFiles({
      name: 'rules.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify(rules)),
    });
    await expect(page.getByRole('link', { name: 'First imported' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Second imported' })).toBeVisible();

    await page.getByLabel('Import rules').setInputFiles({
      name: 'broken.json',
      mimeType: 'application/json',
      buffer: Buffer.from('not json'),
    });
    await expect(page.getByText('This file is not JSON, so no rule was imported.')).toBeVisible();

    // A file with a rule that cannot be added adds none of its rules, and names the one that failed.
    await page.getByLabel('Import rules').setInputFiles({
      name: 'half.json',
      mimeType: 'application/json',
      buffer: Buffer.from(
        JSON.stringify([
          { name: 'Third imported', definition: labelWhenPublished },
          { name: 'Broken one', definition: { trigger: { kind: '' }, actions: [] } },
        ]),
      ),
    });
    await expect(page.getByText(/Rule 2 \(Broken one\)/)).toBeVisible();
    await expect(page.getByRole('link', { name: 'Third imported' })).toHaveCount(0);

    await page.getByRole('button', { name: 'More', exact: true }).click();
    const saved = page.waitForEvent('download');
    await page.getByRole('menuitem', { name: 'Export all rules' }).click();
    const file = await saved;
    expect(file.suggestedFilename()).toBe('rules.json');
  });

  test('Create rule starts an empty rule in the editor, and From a template opens the library', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Create');
    const base = `/spaces/${space.key}/settings/automation`;
    await page.goto(base);
    await page.getByRole('button', { name: 'Other ways to create a rule' }).click();
    await page.getByRole('menuitem', { name: 'From a template' }).click();
    await expect(page).toHaveURL(new RegExp(`${base}/templates$`));
    await page.goto(base);
    await page.getByRole('button', { name: 'Create rule', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`${base}/new$`));
  });
});

test.describe('the run log', () => {
  test('lists the runs, opens a row to its steps and says what each status means', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Runs');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Tag pages', labelWhenPublished, true);
    await oneRunOf(page, space.id);
    await aFinishedRun(page, space.id);
    await page.goto(`/spaces/${space.key}/settings/automation/runs`);

    await expect(page.getByRole('status').filter({ hasText: /\d+ runs?/ })).toBeVisible();
    const row = page
      .getByRole('row')
      .filter({ has: page.getByRole('link', { name: 'Tag pages' }) })
      .filter({ hasText: 'Done' })
      .first();
    await expect(row).toBeVisible();
    await row.getByRole('button', { name: /Show the steps of run/ }).click();
    await expect(page.getByRole('table', { name: /Steps of run/ })).toBeVisible();
    await checkAccessibility(page);

    await page.getByText('What the statuses mean').click();
    await expect(page.getByText('Every step was carried out.')).toBeVisible();
  });

  test('a filter lives in the address, and a run that fits none says so', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Filtered runs');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Tag pages', labelWhenPublished, true);
    await oneRunOf(page, space.id);
    await page.goto(`/spaces/${space.key}/settings/automation/runs?status=paused`);
    await expect(page.getByText('No run fits these filters in this period.')).toBeVisible();
    await page.goto(`/spaces/${space.key}/settings/automation/runs?period=7`);
    await expect(page.getByRole('button', { name: 'Period: Last 7 days' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Tag pages' }).first()).toBeVisible();
  });

  test('the instance log shows the runs of every rule', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Instance runs');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Tag pages', labelWhenPublished, true);
    await oneRunOf(page, space.id);
    await page.goto('/admin/automation/runs');
    await expect(page.getByRole('link', { name: 'Tag pages' }).first()).toBeVisible();
  });
});

test.describe('the templates', () => {
  test('a card opens the template in the editor, and a search narrows the library', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Templates');
    const base = `/spaces/${space.key}/settings/automation`;
    await page.goto(`${base}/templates`);
    await expect(page.getByRole('heading', { name: 'Start from a template', level: 2 })).toBeVisible();
    await checkAccessibility(page);
    await page.getByRole('searchbox', { name: 'Search templates' }).fill('zzzz');
    await expect(page.getByText('No template fits.')).toBeVisible();
    await page.getByRole('button', { name: 'Clear the search and the filters' }).click();
    await expect(page.getByRole('searchbox', { name: 'Search templates' })).toHaveValue('');
    await expect(page.getByRole('link', { name: /^Label new pages\./ })).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search templates' }).fill('Label new');
    await page.getByRole('link', { name: /^Label new pages\./ }).click();
    await expect(page).toHaveURL(new RegExp(`${base}/new\\?template=labelNew$`));
  });

  test('the library stands in sections, finds words of the steps, and filters by tool (PLT-191 to PLT-193)', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Template sections');
    const base = `/spaces/${space.key}/settings/automation`;
    await page.goto(`${base}/templates`);
    for (const section of [
      'Keep order',
      'Work together',
      'Keep people informed',
      'Other tools',
      'Care and safety',
    ]) {
      await expect(page.getByRole('heading', { name: section, level: 3 })).toBeVisible();
    }
    // The section of AI templates has none yet, so it is not drawn.
    await expect(page.getByRole('heading', { name: 'With AI', level: 3 })).toHaveCount(0);
    await page.getByRole('searchbox', { name: 'Search templates' }).fill('chat');
    await expect(page.getByRole('link', { name: /^Post to a chat room/ })).toBeVisible();
    await expect(page.getByRole('link', { name: /^Label new pages\./ })).toHaveCount(0);
    await page.goto(`${base}/templates?tool=webhooks`);
    await expect(page.getByRole('link', { name: /^Send every published page/ })).toBeVisible();
    await expect(page.getByRole('link', { name: /^Label new pages\./ })).toHaveCount(0);
    await checkAccessibility(page);
  });

  test('a template with dangerous steps says so, and leads to its test after the first save (PLT-194)', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Template danger');
    const base = `/spaces/${space.key}/settings/automation`;
    await page.goto(`${base}/templates`);
    const archive = page.getByRole('link', { name: /^Archive pages that have not been active/ });
    await expect(archive).toHaveAccessibleName(/Dangerous/);
    await expect(page.getByRole('link', { name: /^Label new pages\./ })).not.toHaveAccessibleName(
      /Dangerous/,
    );
    await archive.click();
    await expect(page.getByText(/^This rule has steps that change or send things\./)).toBeVisible();
    await page.getByRole('button', { name: 'More ways to save' }).click();
    await page.getByRole('menuitem', { name: 'Save switched off' }).click();
    await expect(page).toHaveURL(/\/rules\/[0-9a-f-]+\/runs\?test=1$/);
    await expect(page.getByRole('button', { name: 'Test this rule' })).toBeFocused();
  });

  test('with the form instead of the cards, a card makes the rule and opens it', async ({ page }) => {
    await rulesAsTheForm(page);
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Template form');
    await page.goto(`/spaces/${space.key}/settings/automation/templates`);
    await page.getByRole('button', { name: /^Label new pages\./ }).click();
    await expect(page).toHaveURL(/\/rules\/[0-9a-f-]+$/);
    await expect(page.getByRole('heading', { name: 'When', exact: true })).toBeVisible();
  });
});

test.describe('the usage', () => {
  test('counts the steps that ran, ranks the rules and explains the figure', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Usage');
    await makeRule(page, `/spaces/${space.id}/rules`, 'Tag pages', labelWhenPublished, true);
    await oneRunOf(page, space.id);
    await page.goto(`/spaces/${space.key}/settings/automation/usage`);
    await expect(page.getByText('Steps that ran')).toBeVisible();
    const row = page
      .getByRole('row')
      .filter({ has: page.getByRole('link', { name: 'Tag pages' }) })
      .first();
    await expect(row).toBeVisible();
    await expect(row.getByText(/^\d+ of \d+$/)).toBeVisible();

    const about = page.getByRole('button', { name: 'About the steps that ran' });
    await about.focus();
    const tip = page.getByRole('tooltip');
    await expect(tip).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(tip).toBeHidden();

    await page.getByRole('columnheader', { name: 'Runs' }).getByRole('button').click();
    await expect(page.getByRole('columnheader', { name: 'Runs' })).toHaveAttribute(
      'aria-sort',
      /ascending|descending/,
    );
    await checkAccessibility(page);
  });

  test('says so in a sentence when no rule ran in the period', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Quiet');
    await page.goto(`/spaces/${space.key}/settings/automation/usage`);
    await expect(page.getByText('No rule ran in this period.')).toBeVisible();
  });
});
