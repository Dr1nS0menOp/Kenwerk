// SPDX-License-Identifier: Apache-2.0
// Where an Automation screen stands: in the settings of a space, or in the administration, and the
// addresses of the routes that serve it.
import type { Space } from '../../api';

export type Where = { kind: 'space'; space: Space } | { kind: 'admin' };

/** The address of the screen, which is also the address of its Rules tab. */
export function whereBase(where: Where): string {
  return where.kind === 'space' ? `/spaces/${where.space.key}/settings/automation` : '/admin/automation';
}

/** The space whose rules the screen shows, or null for the administration. */
export function whereSpaceId(where: Where): string | null {
  return where.kind === 'space' ? where.space.id : null;
}

/** The route of the run log across rules (PLT-118). */
export function runsPath(where: Where): string {
  return where.kind === 'space' ? `/spaces/${where.space.id}/runs` : '/admin/runs';
}

/** The route of the usage figures (PLT-125). */
export function usagePath(where: Where): string {
  return where.kind === 'space' ? `/spaces/${where.space.id}/automation/usage` : '/admin/automation/usage';
}
