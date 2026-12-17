// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { WorkerRow } from './admin-worker';
import {
  canCancel,
  progressOf,
  waitingFor,
  waitsForCode,
  type TaskState,
  type WorkerTask,
} from './worker-tasks-model';

function task(over: Partial<WorkerTask> = {}): WorkerTask {
  return {
    id: 't1',
    kind: 'probe',
    tier: 1,
    state: 'requested',
    words: 'probe the installation',
    requested_by: 'u1',
    requested_by_name: 'Dana',
    requested_at: '2026-12-15T10:00:00Z',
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

function worker(over: Partial<WorkerRow> = {}): WorkerRow {
  return {
    id: 'w1',
    platform: 'compose',
    version: 'v1',
    max_migration: 1,
    started_at: '2026-12-15T09:00:00Z',
    seen_at: '2026-12-15T10:00:00Z',
    live: true,
    log_level: 'info',
    key_present: true,
    capabilities: ['migrate', 'task:probe'],
    targets: [],
    problem: '',
    events_checked_at: null,
    events_breach: '',
    ...over,
  };
}

describe('canCancel', () => {
  it.each<[TaskState, boolean]>([
    ['requested', true],
    ['awaiting_code', true],
    ['confirmed', true],
    ['running', false],
    ['done', false],
    ['failed', false],
    ['refused', false],
    ['cancelled', false],
  ])('a task that is %s: %s', (state, expected) => {
    expect(canCancel(task({ state }))).toBe(expected);
  });
});

describe('progressOf', () => {
  it('reads a count and keeps it within the total', () => {
    expect(progressOf(task({ progress: { done: 1200, of: 5000 } }))).toEqual({ done: 1200, of: 5000 });
    expect(progressOf(task({ progress: { done: 9, of: 5 } }))).toEqual({ done: 5, of: 5 });
  });

  it('says nothing for what is no count', () => {
    expect(progressOf(task({ progress: null }))).toBeNull();
    expect(progressOf(task({ progress: { done: 3 } }))).toBeNull();
    expect(progressOf(task({ progress: { done: 3, of: 0 } }))).toBeNull();
  });
});

describe('waitingFor', () => {
  const now = Date.parse('2026-12-15T10:00:00Z');

  it('waits for the date before anything else', () => {
    const later = task({ not_before: '2026-12-16T00:00:00Z' });
    expect(waitingFor(later, [worker()], now)).toBe('date');
  });

  it('waits for a worker when none that runs can do the kind', () => {
    expect(waitingFor(task(), [], now)).toBe('worker');
    expect(waitingFor(task(), [worker({ live: false })], now)).toBe('worker');
    expect(waitingFor(task(), [worker({ capabilities: ['migrate'] })], now)).toBe('worker');
  });

  it('waits for nothing when a live worker can do it', () => {
    expect(waitingFor(task(), [worker()], now)).toBeNull();
    expect(waitingFor(task({ state: 'confirmed' }), [worker()], now)).toBeNull();
  });

  it('does not blame the worker for a task that waits for a person or has begun', () => {
    expect(waitingFor(task({ state: 'awaiting_code' }), [], now)).toBeNull();
    expect(waitingFor(task({ state: 'running' }), [], now)).toBeNull();
    expect(waitingFor(task({ state: 'done' }), [], now)).toBeNull();
  });
});

describe('waitsForCode', () => {
  it('asks for the code only once the worker wrote it', () => {
    expect(waitsForCode(task({ state: 'awaiting_code', code_shown: false }))).toBe(false);
    expect(waitsForCode(task({ state: 'awaiting_code', code_shown: true }))).toBe(true);
    expect(waitsForCode(task({ state: 'confirmed', code_shown: true }))).toBe(false);
  });
});
