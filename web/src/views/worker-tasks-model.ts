// SPDX-License-Identifier: Apache-2.0
// The tasks the console asks of the worker, as the Worker section reads them (spec 118, wave CS2b).
import type { WorkerRow } from './admin-worker';

export type TaskState =
  'requested' | 'awaiting_code' | 'confirmed' | 'running' | 'done' | 'failed' | 'refused' | 'cancelled';

export interface WorkerTask {
  id: string;
  kind: string;
  tier: 1 | 2 | 3;
  state: TaskState;
  /** What the request does, in a sentence, as the kind says it. */
  words: string;
  requested_by: string;
  /** Empty when the command inside the worker asked. */
  requested_by_name: string;
  requested_at: string;
  not_before: string | null;
  code_shown: boolean;
  code_valid_until: string | null;
  tries_left: number;
  step: string;
  progress: { done?: number; of?: number } | null;
  result: Record<string, unknown> | null;
  finished_at: string | null;
}

export interface WorkerTaskList {
  tasks: WorkerTask[];
  code_lifetime_minutes: number;
  tries: number;
}

/** The states in which a task may still be taken back: it has not begun to run. */
const CANCELLABLE: readonly TaskState[] = ['requested', 'awaiting_code', 'confirmed'];

/** Whether the task may be taken back. */
export function canCancel(task: WorkerTask): boolean {
  return CANCELLABLE.includes(task.state);
}

/** How far a running task is, or null while it says nothing or says something that is no count. */
export function progressOf(task: WorkerTask): { done: number; of: number } | null {
  const p = task.progress;
  if (!p || typeof p.done !== 'number' || typeof p.of !== 'number' || p.of <= 0) return null;
  return { done: Math.min(Math.max(p.done, 0), p.of), of: p.of };
}

/** What a task that has not begun is waiting for, if anything is known to hold it. */
export type Waiting = 'worker' | 'date' | null;

/**
 * Why a task that is requested or confirmed has not begun: its date has not come, or no worker that
 * runs now can do its kind. A task that waits for its code is waiting for a person, not a worker.
 */
export function waitingFor(task: WorkerTask, workers: readonly WorkerRow[], now: number): Waiting {
  if (task.state !== 'requested' && task.state !== 'confirmed') return null;
  if (task.not_before && Date.parse(task.not_before) > now) return 'date';
  const can = workers.some((w) => w.live && w.capabilities.includes(`task:${task.kind}`));
  return can ? null : 'worker';
}

/** Whether the code entry shows: the worker wrote the code, and the task still waits for it. */
export function waitsForCode(task: WorkerTask): boolean {
  return task.state === 'awaiting_code' && task.code_shown;
}
