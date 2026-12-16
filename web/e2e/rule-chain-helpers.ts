// SPDX-License-Identifier: Apache-2.0
// What the end-to-end tests of the rule screen share: making a rule through the API, and finding
// its cards and what the live region said.
import type { Page } from '@playwright/test';
import { expect } from './helpers';

export interface Definition {
  trigger: { kind: string; every?: string; at?: string; fields?: { name: string; path: string }[] };
  conditions?: unknown;
  actions: Record<string, unknown>[];
}

export async function makeRule(
  page: Page,
  spaceId: string,
  name: string,
  definition: Definition,
  enabled = false,
) {
  const res = await page.request.post(`/api/v1/spaces/${spaceId}/rules`, {
    data: { name, enabled, definition },
  });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

/** The card of a step, by the words its name starts with. */
export const card = (page: Page, name: string | RegExp) =>
  page.getByRole('list', { name: 'Steps of the rule' }).getByRole('button', { name, exact: false });

/** What the live region last said. */
export const said = (page: Page) => page.locator('.rule-screen > [role="status"]');

/** The words of the steps, in order, as the cards show them. */
export const cardOrder = (page: Page) =>
  page.locator('.step-card').evaluateAll((all) => all.map((c) => c.textContent ?? ''));

export const threeActions: Definition = {
  trigger: { kind: 'page.published' },
  actions: [
    { type: 'add_label', label: 'one' },
    { type: 'add_label', label: 'two' },
    { type: 'add_label', label: 'three' },
  ],
};
