// SPDX-License-Identifier: Apache-2.0
// A part of the catalogue of GET /scopes for tests of the token screens: enough of each kind of
// scope to try every rule. The server's catalogue is the real one (internal/identity).
import type { ScopeInfo } from './tokens-model';

const ACTION_CLASSES: Record<string, string[]> = {
  read: ['reads'],
  write: ['changes'],
  delete: ['changes', 'risky'],
  share: ['changes', 'risky', 'outward'],
  export: ['exports'],
  manage: ['changes', 'risky'],
};

function scopeOf(name: string, classic: string, choosable = true): ScopeInfo {
  const [resource = '', action = ''] = name.split(':');
  const administration = resource === 'admin' || resource.startsWith('admin.');
  const style = name === classic ? 'classic' : 'granular';
  // The classic scopes of Administration end in their area, not in an action.
  const does = ACTION_CLASSES[action] ?? ['reads'];
  return {
    name,
    style,
    ...(style === 'granular' ? { resource } : {}),
    action: action in ACTION_CLASSES ? action : 'read',
    classic_scope: classic,
    classes: administration ? [...does, 'administration'] : does,
    choosable,
  };
}

const CLASSIC = [
  'content:read',
  'content:write',
  'content:delete',
  'content:share',
  'content:export',
  'spaces:manage',
  'people:read',
  'account:read',
  'account:write',
  'admin:read',
  'admin:system',
  'admin:write',
];

const GRANULAR: [name: string, classic: string][] = [
  ['page:read', 'content:read'],
  ['page:write', 'content:write'],
  ['page:delete', 'content:delete'],
  ['page:share', 'content:share'],
  ['page:export', 'content:export'],
  ['comment:read', 'content:read'],
  ['comment:write', 'content:write'],
  ['comment:delete', 'content:delete'],
  ['trash:read', 'content:read'],
  ['trash:manage', 'spaces:manage'],
  ['profile:write', 'account:write'],
  ['admin.users:read', 'admin:read'],
  ['admin.users:write', 'admin:write'],
];

/** The families of the resources above, as the server's catalogue gives them. */
export const RESOURCES = [
  { name: 'page', family: 'content', actions: [] },
  { name: 'comment', family: 'content', actions: [] },
  { name: 'trash', family: 'content', actions: [] },
  { name: 'profile', family: 'account', actions: [] },
  { name: 'admin.users', family: 'administration', actions: [] },
];

export const CATALOGUE: ScopeInfo[] = [
  ...CLASSIC.map((name) => scopeOf(name, name)),
  scopeOf('admin:audit', 'admin:audit', false),
  ...GRANULAR.map(([name, classic]) => scopeOf(name, classic)),
  scopeOf('admin.audit:read', 'admin:audit', false),
];
