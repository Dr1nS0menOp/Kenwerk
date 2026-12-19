// SPDX-License-Identifier: Apache-2.0
import type { Page, Route } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, test } from './helpers';

// The tasks the console asks of the worker (spec 118, wave CS2b; CSL-595, CSL-816). A release has no
// kind of task, so a real server lists none: the answers of the two routes are made here.

interface TaskRow {
  id: string;
  kind: string;
  tier: 1 | 2 | 3;
  state: string;
  words: string;
  requested_by: string;
  requested_by_name: string;
  requested_at: string;
  not_before: string | null;
  code_shown: boolean;
  code_valid_until: string | null;
  tries_left: number;
  step: string;
  progress: { done?: number; of?: number } | null;
  result: null;
  finished_at: string | null;
}

function task(over: Partial<TaskRow> & Pick<TaskRow, 'id' | 'state' | 'words'>): TaskRow {
  return {
    kind: 'example',
    tier: 1,
    requested_by: 'person-1',
    requested_by_name: 'Admin',
    requested_at: '2026-12-06T09:00:00Z',
    not_before: null,
    code_shown: false,
    code_valid_until: null,
    tries_left: 3,
    step: '',
    progress: null,
    result: null,
    finished_at: null,
    ...over,
  };
}

const LIVE_WORKER = {
  id: 'w1',
  platform: 'compose',
  version: 'v1.0.0',
  max_migration: 98,
  started_at: '2026-12-06T09:00:00Z',
  seen_at: new Date().toISOString(),
  live: true,
  log_level: 'info',
  key_present: true,
  key_fingerprint: 'aaaa1111bbbb2222',
  capabilities: ['backup', 'task:example'],
  targets: [],
  problem: '',
  events_checked_at: null,
  events_breach: '',
};

/** The two routes the section reads, answering from the list this test holds. */
async function serveTasks(page: Page, tasks: TaskRow[], workers = [LIVE_WORKER]) {
  await page.route('**/api/v1/admin/workers', (route) =>
    route.fulfill({ json: { workers, earlier: null, live: workers.length, platform: 'compose' } }),
  );
  await page.route('**/api/v1/admin/worker-tasks', (route) =>
    route.fulfill({ json: { tasks, code_lifetime_minutes: 10, tries: 3 } }),
  );
}

/** A route that answers a change with the status and body the test names, and remembers what came. */
function answerPost(page: Page, pattern: string, status: number, body?: unknown) {
  const posted: unknown[] = [];
  const done = page.route(pattern, async (route: Route) => {
    posted.push(route.request().postDataJSON());
    await route.fulfill(body === undefined ? { status } : { status, json: body });
  });
  return { posted, done };
}

test('a release with no task shows no list and no form to ask for one', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(page, []);
  await page.goto('/admin/worker');
  await expect(page.getByRole('heading', { name: 'Worker', exact: true }).first()).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Tasks of the worker' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: /^(Ask|Request)/ })).toHaveCount(0);
});

test('the tasks say what each does, where it stands and why it waits', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(
    page,
    [
      task({
        id: 't-run',
        state: 'running',
        words: 'Check every file against its checksum',
        step: 'checking files',
        progress: { done: 30, of: 120 },
      }),
      task({
        id: 't-wait',
        state: 'requested',
        kind: 'other',
        words: 'Rebuild the search index',
        requested_by_name: '',
        requested_at: '2026-12-06T08:00:00Z',
      }),
      task({
        id: 't-fail',
        state: 'failed',
        words: 'Move the files to the new folder',
        step: 'copying the files',
        requested_at: '2026-12-06T07:00:00Z',
      }),
      task({
        id: 't-code',
        state: 'awaiting_code',
        tier: 3,
        words: 'Remove the old files',
        code_shown: true,
        requested_at: '2026-12-06T06:00:00Z',
      }),
    ],
    [LIVE_WORKER],
  );
  await page.goto('/admin/worker');
  await expect(page.getByRole('heading', { name: 'Tasks of the worker' })).toBeVisible();
  const table = page.getByRole('table', { name: 'Tasks of the worker' });
  await expect(table.getByRole('status')).toHaveText('Now: checking files, 30 of 120');
  await expect(table.getByText('It stopped: copying the files.')).toBeVisible();
  // A task whose kind no live worker can do waits, and says so; one the worker can do does not.
  await expect(table.getByText('No worker that runs now can do this.')).toHaveCount(1);
  await expect(table.getByText('The command line')).toBeVisible();
  await expect(table.getByText('This asks for a confirmation code')).toBeVisible();
  // Only the tasks that have not begun can be cancelled.
  await expect(table.getByRole('button', { name: 'Cancel task' })).toHaveCount(2);
  await checkAccessibility(page);
});

test('a task that waits for its date says when', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(page, [
    task({
      id: 't-later',
      state: 'confirmed',
      words: 'Prune the old files',
      not_before: '2999-01-01T03:00:00Z',
    }),
  ]);
  await page.goto('/admin/worker');
  await expect(page.getByText(/^It waits for /)).toBeVisible();
  await expect(page.getByText('No worker that runs now can do this.')).toHaveCount(0);
});

test('cancelling a task asks first, and then asks the server', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(page, [task({ id: 't-1', state: 'requested', words: 'Prune the old files' })]);
  const cancel = answerPost(page, '**/api/v1/admin/worker-tasks/t-1/cancel', 204);
  await cancel.done;
  await page.goto('/admin/worker');
  await page.getByRole('button', { name: 'Cancel task' }).click();
  const dialog = page.getByRole('dialog', { name: 'Cancel this task?' });
  await expect(dialog.getByText('The worker will not do this: Prune the old files.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
  expect(cancel.posted).toHaveLength(0);
  await page.getByRole('button', { name: 'Cancel task' }).click();
  await page
    .getByRole('dialog', { name: 'Cancel this task?' })
    .getByRole('button', { name: 'Cancel the task' })
    .click();
  await expect.poll(() => cancel.posted.length).toBe(1);
});

test('a task that began says so when it is cancelled too late', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(page, [task({ id: 't-1', state: 'confirmed', words: 'Prune the old files' })]);
  const cancel = answerPost(page, '**/api/v1/admin/worker-tasks/t-1/cancel', 409, {
    error: {
      code: 'task_begun',
      message: 'No such task waits to run; one that began cannot be taken back.',
    },
  });
  await cancel.done;
  await page.goto('/admin/worker');
  await page.getByRole('button', { name: 'Cancel task' }).click();
  await page
    .getByRole('dialog', { name: 'Cancel this task?' })
    .getByRole('button', { name: 'Cancel the task' })
    .click();
  await expect(
    page.getByText('The task has already begun, and one that began cannot be taken back.'),
  ).toBeVisible();
});

test('the code of a task of the third tier is entered where the task is', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(page, [
    task({
      id: 't-code',
      state: 'awaiting_code',
      tier: 3,
      words: 'Remove the old files',
      code_shown: true,
      tries_left: 2,
    }),
  ]);
  const entered = answerPost(page, '**/api/v1/admin/worker-tasks/t-code/code', 204);
  await entered.done;
  await page.goto('/admin/worker');
  await expect(page.getByText('That code was wrong. 2 tries are left.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Confirm the task' })).toBeDisabled();
  await page.getByLabel("Confirmation code from the worker's log").fill('12345-67890');
  await page.getByRole('button', { name: 'Confirm the task' }).click();
  await expect.poll(() => entered.posted).toEqual([{ code: '12345-67890' }]);
});

test('a refused code shows the reason the server gives', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await serveTasks(page, [
    task({ id: 't-code', state: 'awaiting_code', tier: 3, words: 'Remove the old files', code_shown: true }),
  ]);
  const entered = answerPost(page, '**/api/v1/admin/worker-tasks/t-code/code', 409, {
    error: { code: 'no_code_awaited', message: 'No task waits for a confirmation code.' },
  });
  await entered.done;
  await page.goto('/admin/worker');
  await page.getByLabel("Confirmation code from the worker's log").fill('12345-67890');
  await page.getByRole('button', { name: 'Confirm the task' }).click();
  await expect(
    page.getByRole('alert').filter({ hasText: 'No task waits for a confirmation code.' }),
  ).toBeVisible();
});
