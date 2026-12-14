// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  ACTIONS,
  ENGINE_TRIGGERS,
  EVENT_TRIGGERS,
  TRIGGERS,
  WEBHOOK_ACTIONS,
  WEBHOOK_TRIGGERS,
} from '../rule-definition';
import { callsAnotherSystem } from './signing-secret';

describe('the group Webhooks', () => {
  it('only holds triggers and actions that exist', () => {
    for (const id of WEBHOOK_TRIGGERS) expect(TRIGGERS, id).toContain(id);
    for (const id of WEBHOOK_ACTIONS) expect(ACTIONS, id).toContain(id);
  });

  it('holds no trigger that another group holds too, so each is listed once', () => {
    for (const id of WEBHOOK_TRIGGERS) {
      expect(ENGINE_TRIGGERS, id).not.toContain(id);
      expect(EVENT_TRIGGERS, id).not.toContain(id);
    }
  });
});

describe('the rule that has a signing secret', () => {
  it('is one with a step that calls a webhook or a chat', () => {
    expect(callsAnotherSystem([{ type: 'archive' }, { type: 'webhook' }])).toBe(true);
    expect(callsAnotherSystem([{ type: 'chat' }])).toBe(true);
  });

  it('is found inside a For each step too', () => {
    expect(
      callsAnotherSystem([{ type: 'for_each', steps: [{ type: 'archive' }, { type: 'webhook' }] }]),
    ).toBe(true);
  });

  it('is not one without such a step', () => {
    expect(
      callsAnotherSystem([{ type: 'archive' }, { type: 'for_each', steps: [{ type: 'add_label' }] }]),
    ).toBe(false);
    expect(callsAnotherSystem([])).toBe(false);
  });
});
