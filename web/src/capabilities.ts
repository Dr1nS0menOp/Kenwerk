// SPDX-License-Identifier: Apache-2.0
// What optional helpers are on, in one answer (ARC-071). A screen asks this before it
// offers something a helper does, so it never offers what would fail. A helper that is
// set up but did not answer its last check counts as off (ARC-072).
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { api } from './api';

export interface Capabilities {
  pdf_export: boolean;
  office_preview: boolean;
  drawing: boolean;
  collaboration: boolean;
  /** The experimental parts (spec 069), off until an administrator turns them on. */
  automation: boolean;
  databases: boolean;
  bundles: boolean;
  console_restore: boolean;
  /** Draft and published spaces (spec 073). */
  publishing: boolean;
  guided_templates: boolean;
  /** The installation's header and footer (spec 089). */
  header_footer: boolean;
  /** The security overview of the administration (spec 088). */
  security_overview: boolean;
  /** Rules as a chain of cards (spec 091): true only while automation is on too. */
  rule_cards: boolean;
  /** New files wait in quarantine for the virus scanner (spec 111). */
  virus_scanner: boolean;
  /** Suggest mode (spec 105), with the editing service and without it. */
  suggest_mode: boolean;
  /** The connection to an existing Nextcloud and the accounts linked to it (spec 127). */
  nextcloud: boolean;
  /** The AI an administrator connects, and pages written with it (spec 127). */
  ai: boolean;
  /** Whiteboards (spec 128): the part alone; `drawing` says whether one can be opened. */
  whiteboards: boolean;
}

/** Until the answer is there, nothing is offered: better a moment late than a broken button. */
export const NOTHING_ON: Capabilities = {
  pdf_export: false,
  office_preview: false,
  drawing: false,
  collaboration: false,
  automation: false,
  databases: false,
  bundles: false,
  console_restore: false,
  publishing: false,
  guided_templates: false,
  header_footer: false,
  security_overview: false,
  rule_cards: false,
  virus_scanner: false,
  suggest_mode: false,
  nextcloud: false,
  ai: false,
  whiteboards: false,
};

const CAPABILITIES_STALE_MS = 60_000;

const capabilitiesQuery = {
  queryKey: ['capabilities'],
  queryFn: () => api.get<Capabilities>('/system/capabilities'),
  staleTime: CAPABILITIES_STALE_MS,
};

export function useCapabilities(): Capabilities {
  return useQuery(capabilitiesQuery).data ?? NOTHING_ON;
}

/**
 * The answer once it is there, for a screen that is drawn one of two ways and must not show the
 * wrong one first, such as a rule as a form or as cards (spec 091).
 */
export function useKnownCapabilities(): Capabilities | undefined {
  return useQuery(capabilitiesQuery).data;
}

/** The answer for a screen that loads once and must know it, so a failure shows as one. */
export const readCapabilities = (client: QueryClient) => client.fetchQuery(capabilitiesQuery);

/** The parts of a list a helper makes possible, and which helper each needs. */
const NEEDS: Record<string, keyof Capabilities> = {
  block_drawing: 'drawing',
  pdf: 'pdf_export',
};

/** Leaves out what needs a helper that is off. */
export function offered<T extends { id: string }>(items: T[], capabilities: Capabilities): T[] {
  return items.filter((item) => {
    const need = NEEDS[item.id];
    return !need || capabilities[need];
  });
}

/** The same for plain names, such as export formats. */
export function offeredNames(names: string[], capabilities: Capabilities): string[] {
  return offered(
    names.map((id) => ({ id })),
    capabilities,
  ).map((item) => item.id);
}
