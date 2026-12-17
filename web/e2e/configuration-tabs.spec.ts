// SPDX-License-Identifier: Apache-2.0
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, test } from './helpers';

// The Configuration page shows a tab for each process (spec 118, wave CS2b; CSL-602, CSL-603,
// CSL-605, CSL-606, CSL-818). A test server runs one node and no worker, so the others are made
// here, on top of what the real server answers.

interface Reported {
  name: string;
  value: string;
  source: string;
  differs: boolean;
}

function reportedProcess(
  over: { id: string; kind: 'node' | 'worker'; role: string } & {
    this?: boolean;
    reported?: boolean;
    settings?: Reported[];
  },
) {
  return {
    version: 'v1.0.0',
    this: false,
    seen_at: '2026-12-06T10:00:00Z',
    reported: true,
    settings: [] as Reported[],
    ...over,
  };
}

const publicUrl = (value: string, differs: boolean): Reported => ({
  name: 'PUBLIC_URL',
  value,
  source: 'environment',
  differs,
});

/** The real answer of the server, with the processes the test names in place of its own. */
async function withProcesses(page: Page, processes: unknown) {
  await page.route('**/api/v1/admin/configuration', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    await route.fulfill({ response, json: { ...json, processes } });
  });
}

const twoProcesses = (platform: string) => ({
  list: [
    reportedProcess({
      id: 'node-a',
      kind: 'node',
      role: 'all',
      this: true,
      settings: [publicUrl('http://localhost:8080', true)],
    }),
    reportedProcess({
      id: 'node-b',
      kind: 'node',
      role: 'web',
      settings: [publicUrl('https://wiki.example.org', true)],
    }),
    reportedProcess({ id: 'worker-a', kind: 'worker', role: 'worker', settings: [publicUrl('', false)] }),
  ],
  must_agree: ['PUBLIC_URL'],
  platform,
});

test('with no other process the page has no tabs and shows the settings as before', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withProcesses(page, null);
  await page.goto('/admin/configuration');
  await expect(page.getByRole('heading', { name: 'Traces' })).toBeVisible();
  await expect(page.getByRole('tablist')).toHaveCount(0);
  await expect(page.getByRole('columnheader', { name: 'Why it is not changed here' })).toBeVisible();
});

test('one process alone gets no tab bar', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withProcesses(page, {
    list: [reportedProcess({ id: 'node-a', kind: 'node', role: 'all', this: true })],
    must_agree: ['PUBLIC_URL'],
    platform: 'compose',
  });
  await page.goto('/admin/configuration');
  await expect(page.getByRole('heading', { name: 'Traces' })).toBeVisible();
  await expect(page.getByRole('tablist')).toHaveCount(0);
});

test('each process has a tab, the answering node first, and the differing setting is marked', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withProcesses(page, twoProcesses('compose'));
  await page.goto('/admin/configuration');
  const tabs = page.getByRole('tablist', { name: 'Processes' });
  await expect(tabs.getByRole('tab')).toHaveText(['This node', 'Node', 'Worker']);
  await expect(tabs.getByRole('tab').first()).toHaveAttribute('aria-selected', 'true');
  const here = page.getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'PUBLIC_URL' }) });
  await expect(here.getByText('Differs between nodes')).toBeVisible();
  await expect(page.getByText('These settings must be the same on every node: PUBLIC_URL.')).toBeVisible();

  await tabs.getByRole('tab', { name: 'Node', exact: true }).click();
  const other = page.getByRole('tabpanel');
  await expect(other.getByText('https://wiki.example.org')).toBeVisible();
  await expect(other.getByText('Differs between nodes')).toBeVisible();
  await expect(other.getByText('Release v1.0.0, last seen')).toBeVisible();

  await tabs.getByRole('tab', { name: 'Worker', exact: true }).click();
  await expect(page.getByRole('tabpanel').getByText('Differs between nodes')).toHaveCount(0);
  await checkAccessibility(page);
});

test('a process of an earlier release says it tells no settings', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withProcesses(page, {
    list: [
      reportedProcess({ id: 'node-a', kind: 'node', role: 'all', this: true }),
      reportedProcess({ id: 'node-old', kind: 'node', role: 'all', reported: false }),
    ],
    must_agree: [],
    platform: 'compose',
  });
  await page.goto('/admin/configuration');
  await page.getByRole('tab', { name: 'Node', exact: true }).click();
  await expect(
    page.getByText('This process runs an earlier release and does not tell its settings.'),
  ).toBeVisible();
  await expect(page.getByRole('tabpanel').getByRole('table')).toHaveCount(0);
});

test('two nodes are numbered', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withProcesses(page, {
    list: [
      reportedProcess({ id: 'node-a', kind: 'node', role: 'all', this: true }),
      reportedProcess({ id: 'node-b', kind: 'node', role: 'all' }),
      reportedProcess({ id: 'node-c', kind: 'node', role: 'all' }),
    ],
    must_agree: [],
    platform: 'compose',
  });
  await page.goto('/admin/configuration');
  await expect(page.getByRole('tab')).toHaveText(['This node', 'Node 1', 'Node 2']);
});

const FILE_BY_PLATFORM: Record<string, string> = {
  compose: 'compose.yaml or .env',
  kubernetes: "the chart's values",
  systemd: '/etc/kenwerk/kenwerk.env',
};

for (const [platform, file] of Object.entries(FILE_BY_PLATFORM)) {
  test(`the environment source names the file of the platform: ${platform}`, async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await withProcesses(page, twoProcesses(platform));
    await page.goto('/admin/configuration');
    const sentence = page.getByText('shows as from the environment: the server cannot see what set it.');
    await expect(sentence).toHaveCount(1);
    await expect(sentence).toContainText(file);
  });
}

test('an unknown platform keeps the sentence that names every file', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withProcesses(page, twoProcesses('unknown'));
  await page.goto('/admin/configuration');
  const sentence = page.getByText('shows as from the environment: the server cannot see what set it.');
  await expect(sentence).toHaveCount(1);
  await expect(sentence).toContainText('/etc/kenwerk/kenwerk.env');
  await expect(sentence).toContainText('compose.yaml');
});
