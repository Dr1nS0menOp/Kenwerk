// SPDX-License-Identifier: Apache-2.0
// The sections of the administration and where each sits (spec 081, ADM-068 to ADM-078): three
// tool sections that are always open, then five settings groups that fold. Every section sits in
// exactly one group; the sidebar, the jump field and AdminView all read this one list.
import type { ReactElement } from 'react';
import type { Capabilities } from '../capabilities';
import {
  IconApps,
  IconArrowUp,
  IconAutomation,
  IconChart,
  IconComputer,
  IconEye,
  IconFileText,
  IconFolder,
  IconKey,
  IconList,
  IconMail,
  IconMegaphone,
  IconPeople,
  IconPerson,
  IconPulse,
  IconSliders,
} from '../components/icons';

export type AdminTier = 'tool' | 'settings';

/**
 * The tool sections, then the settings groups. Settings group ids start with `admin-`, because
 * the settings of a space keep their folded groups in the same preference (D3).
 */
export type AdminGroupId =
  | 'overview'
  | 'tools'
  | 'people'
  | 'admin-instance'
  | 'admin-security'
  | 'admin-permissions'
  | 'admin-look'
  | 'admin-data';

/** One column of reading width centred in the large area, or the full width beside the sidebar. */
export type AdminWidth = 'column' | 'full';

/** The experimental parts that hide a section while they are off (spec 069, D8). */
type ExperimentalPart = keyof Pick<
  Capabilities,
  'automation' | 'bundles' | 'header_footer' | 'security_overview' | 'virus_scanner' | 'nextcloud' | 'ai'
>;

export type AdminIcon = (props: { size?: number }) => ReactElement;

export interface AdminSection {
  /** The address after `/admin/`, kept from before this wave (D2). */
  id: string;
  group: AdminGroupId;
  width: AdminWidth;
  /** Tool sections only: the icon before the name. */
  icon?: AdminIcon;
  experimental?: ExperimentalPart;
  /** A document of our documentation, relative to its root (D10); every section has one (spec 107, D16). */
  doc: string;
}

export const ADMIN_GROUPS: { id: AdminGroupId; tier: AdminTier }[] = [
  { id: 'overview', tier: 'tool' },
  { id: 'tools', tier: 'tool' },
  { id: 'people', tier: 'tool' },
  { id: 'admin-instance', tier: 'settings' },
  { id: 'admin-security', tier: 'settings' },
  { id: 'admin-permissions', tier: 'settings' },
  { id: 'admin-look', tier: 'settings' },
  { id: 'admin-data', tier: 'settings' },
];

const MONITORING = 'operations/monitoring.md';
const IDENTITY = 'operations/identity-providers.md';
const REGULATED = 'operations/regulated-use.md';
/** The guide of the administration, for a section without a document of its own (spec 107, D16). */
const ADMIN_GUIDE = 'guide/administration.md';

export const ADMIN_SECTIONS: AdminSection[] = [
  { id: 'summary', group: 'overview', width: 'column', icon: IconApps, doc: ADMIN_GUIDE },
  { id: 'insights', group: 'overview', width: 'full', icon: IconChart, doc: ADMIN_GUIDE },
  { id: 'analytics', group: 'overview', width: 'column', icon: IconEye, doc: ADMIN_GUIDE },
  { id: 'audit', group: 'overview', width: 'full', icon: IconFileText, doc: REGULATED },
  { id: 'tokens', group: 'overview', width: 'full', icon: IconKey, doc: 'api/README.md' },
  { id: 'system', group: 'overview', width: 'column', icon: IconPulse, doc: MONITORING },
  {
    id: 'worker',
    group: 'overview',
    width: 'column',
    icon: IconComputer,
    doc: 'operations/backup-restore.md',
  },
  { id: 'events', group: 'overview', width: 'full', icon: IconList, doc: MONITORING },
  { id: 'upgrades', group: 'overview', width: 'column', icon: IconArrowUp, doc: 'operations/upgrade.md' },
  {
    id: 'configuration',
    group: 'overview',
    width: 'column',
    icon: IconSliders,
    doc: 'operations/install.md',
  },
  {
    id: 'automation',
    group: 'tools',
    width: 'full',
    icon: IconAutomation,
    experimental: 'automation',
    doc: ADMIN_GUIDE,
  },
  { id: 'spaces', group: 'tools', width: 'full', icon: IconFolder, doc: ADMIN_GUIDE },
  { id: 'announcements', group: 'tools', width: 'column', icon: IconMegaphone, doc: ADMIN_GUIDE },
  { id: 'users', group: 'people', width: 'full', icon: IconPerson, doc: ADMIN_GUIDE },
  { id: 'groups', group: 'people', width: 'column', icon: IconPeople, doc: ADMIN_GUIDE },
  { id: 'invitations', group: 'people', width: 'column', icon: IconMail, doc: ADMIN_GUIDE },
  { id: 'service-accounts', group: 'people', width: 'column', icon: IconKey, doc: ADMIN_GUIDE },
  { id: 'settings', group: 'admin-instance', width: 'column', doc: ADMIN_GUIDE },
  { id: 'rules', group: 'admin-instance', width: 'column', doc: REGULATED },
  { id: 'organising', group: 'admin-instance', width: 'column', doc: ADMIN_GUIDE },
  { id: 'mail', group: 'admin-instance', width: 'column', doc: ADMIN_GUIDE },
  // The connection to an existing Nextcloud (spec 127, D24).
  {
    id: 'connections',
    group: 'admin-instance',
    width: 'column',
    experimental: 'nextcloud',
    doc: 'operations/nextcloud.md',
  },
  { id: 'templates', group: 'admin-instance', width: 'column', doc: 'operations/templates.md' },
  { id: 'control', group: 'admin-instance', width: 'column', doc: REGULATED },
  {
    id: 'security-overview',
    group: 'admin-security',
    width: 'column',
    experimental: 'security_overview',
    doc: 'operations/security-overview.md',
  },
  { id: 'login', group: 'admin-security', width: 'column', doc: IDENTITY },
  { id: 'sessions', group: 'admin-security', width: 'column', doc: 'operations/incidents.md' },
  { id: 'scim', group: 'admin-security', width: 'column', doc: IDENTITY },
  { id: 'export', group: 'admin-security', width: 'column', doc: 'operations/public-sites.md' },
  { id: 'outgoing', group: 'admin-security', width: 'column', doc: ADMIN_GUIDE },
  { id: 'assistants', group: 'admin-security', width: 'column', doc: 'operations/mcp.md' },
  // The AI Kenwerk itself asks, beside the assistants that ask Kenwerk (spec 127, PLT-185).
  {
    id: 'ai-model',
    group: 'admin-security',
    width: 'column',
    experimental: 'ai',
    doc: 'operations/ai-model.md',
  },
  {
    id: 'virus-scanner',
    group: 'admin-security',
    width: 'column',
    experimental: 'virus_scanner',
    doc: 'operations/virus-scanner.md',
  },
  { id: 'cryptography', group: 'admin-security', width: 'column', doc: 'operations/cryptography.md' },
  { id: 'instance-permissions', group: 'admin-permissions', width: 'column', doc: ADMIN_GUIDE },
  { id: 'permissions', group: 'admin-permissions', width: 'column', doc: ADMIN_GUIDE },
  { id: 'space-defaults', group: 'admin-permissions', width: 'column', doc: ADMIN_GUIDE },
  { id: 'look', group: 'admin-look', width: 'column', doc: ADMIN_GUIDE },
  {
    id: 'header-footer',
    group: 'admin-look',
    width: 'column',
    experimental: 'header_footer',
    doc: 'operations/header-and-footer.md',
  },
  { id: 'care', group: 'admin-data', width: 'column', doc: ADMIN_GUIDE },
  { id: 'backups', group: 'admin-data', width: 'column', doc: 'operations/backup-restore.md' },
  // Not experimental as a whole: the import from Confluence is part of 1.0, and only its bundle part
  // waits for the experimental switch (spec 119).
  { id: 'import-space', group: 'admin-data', width: 'column', doc: ADMIN_GUIDE },
  { id: 'spaces-trash', group: 'admin-data', width: 'column', doc: ADMIN_GUIDE },
  { id: 'webhooks', group: 'admin-data', width: 'column', doc: ADMIN_GUIDE },
];

/** The section at an address, or nothing for an id that is no section. */
export function adminSection(id: string): AdminSection | undefined {
  return ADMIN_SECTIONS.find((section) => section.id === id);
}

/** The sections the sidebar lists: one whose experimental part is off is left out (D8). */
export function sectionsShown(capabilities: Capabilities): AdminSection[] {
  return ADMIN_SECTIONS.filter((section) => !section.experimental || capabilities[section.experimental]);
}

/** The translation key of a section's name, the same words in the sidebar and as its title. */
export const sectionNameKey = (id: string) => `adminSections.${id}.name`;

/** The translation key of the one or two sentences that start a section (NAV-113). */
export const sectionIntroKey = (id: string) => `adminSections.${id}.intro`;
