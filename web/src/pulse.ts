// SPDX-License-Identifier: Apache-2.0
// The pulse (spec 124, BW2): one small background question for everything that used to be asked
// on a timer of its own, the bell's number, the look of the instance (maintenance mode, the
// banner, a new version) and the header and footer of a page. The answer carries the number and
// the names of the two documents; a screen asks for a document again only when its name moved.
// Tabs of one person share the answer over a BroadcastChannel, so a second tab asks less.
import { useEffect, useRef } from 'react';
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { api } from './api';
import { appearanceQuery, headerFooterKey, type Appearance } from './appearance';
import { usePerson } from './personal';
import { spreadPoll } from './polling';

/**
 * How often a tab asks. Maintenance mode and a banner reach an open tab within 30 seconds, so the
 * beat plus its spread of up to a tenth stays under that.
 */
export const PULSE_MS = 27_000;

/** What `GET /me/pulse` answers: the unread count and the names of what may have changed. */
export interface Pulse {
  unread: number;
  /** Names the appearance answer; moves when anything in it does. */
  appearance: string;
  /** Names the header and footer, or is empty when this person does not read them. */
  header_footer: string;
}

/** The key of one person's pulse, so an answer held for one person is never read as another's. */
export const pulseKey = (person: string) => ['pulse', person] as const;

const isCount = (value: unknown): value is number => Number.isSafeInteger(value) && Number(value) >= 0;

/** Reads a pulse out of anything, keeping the three fields it knows and nothing else. */
function readPulse(value: unknown): Pulse | null {
  if (typeof value !== 'object' || value === null) return null;
  const { unread, appearance, header_footer: headerFooter } = value as Record<string, unknown>;
  if (!isCount(unread) || typeof appearance !== 'string' || typeof headerFooter !== 'string') return null;
  return { unread, appearance, header_footer: headerFooter };
}

/** One pulse and the time it was fetched, as tabs of one person hand it to each other. */
export interface PulseMessage {
  at: number;
  pulse: Pulse;
}

/** Reads what arrived over the channel. A message of the wrong shape is nothing. */
export function readPulseMessage(data: unknown): PulseMessage | null {
  if (typeof data !== 'object' || data === null) return null;
  const { at, pulse } = data as Record<string, unknown>;
  const read = readPulse(pulse);
  return typeof at === 'number' && Number.isFinite(at) && read ? { at, pulse: read } : null;
}

/** What this tab holds of the two documents the pulse names. */
export interface HeldDocuments {
  /** Optional because an answer from a server older than this client has no revision. */
  appearance?: { revision?: string };
  headerFooter?: { version: string };
}

export type BehindPart = 'appearance' | 'headerFooter';

/**
 * Which held documents the pulse says are out of date. A document the tab does not hold is not
 * asked for: whoever opens it asks then. An empty name for the header and footer means this person
 * does not read them, so there is nothing to compare.
 */
export function behindPulse(pulse: Pulse, held: HeldDocuments): BehindPart[] {
  const behind: BehindPart[] = [];
  if (held.appearance && held.appearance.revision !== pulse.appearance) behind.push('appearance');
  if (held.headerFooter && pulse.header_footer !== '' && held.headerFooter.version !== pulse.header_footer) {
    behind.push('headerFooter');
  }
  return behind;
}

/** Asks for again whatever the pulse says moved. */
export function applyPulse(client: QueryClient, pulse: Pulse): void {
  const behind = behindPulse(pulse, {
    appearance: client.getQueryData<Appearance>(appearanceQuery.queryKey),
    headerFooter: client.getQueryData<{ version: string }>(headerFooterKey),
  });
  if (behind.includes('appearance')) void client.invalidateQueries({ queryKey: appearanceQuery.queryKey });
  if (behind.includes('headerFooter')) void client.invalidateQueries({ queryKey: headerFooterKey });
}

/** The way a tab hands its pulse to the tabs of the same person, and stops doing so. */
export interface PulseShare {
  share: (pulse: Pulse) => void;
  close: () => void;
}

/** One channel for each person, so a pulse never reaches a tab that signed in as someone else. */
export const pulseChannelName = (person: string) => `kenwerk.pulse.${person}`;

/**
 * Stores a pulse a peer tab fetched, dated when it was fetched, unless this tab holds a newer one.
 * A date in the future counts as now. The documents it names are asked for again only in a tab
 * that is shown: a hidden tab asks when it comes forward, as its own refetch on focus compares.
 */
export function keepPeerPulse(
  client: QueryClient,
  person: string,
  message: PulseMessage,
  now = Date.now(),
): boolean {
  const updatedAt = Math.min(message.at, now);
  const held = client.getQueryState<Pulse>(pulseKey(person));
  if (held?.data !== undefined && held.dataUpdatedAt >= updatedAt) return false;
  client.setQueryData(pulseKey(person), message.pulse, { updatedAt });
  if (typeof document === 'undefined' || document.visibilityState === 'visible')
    applyPulse(client, message.pulse);
  return true;
}

const noSharing: PulseShare = { share: () => undefined, close: () => undefined };

/**
 * Opens the channel of this person: what peers fetch is kept in the cache, and what this tab
 * fetches goes to them. Without BroadcastChannel a tab asks on its own, as before.
 */
export function openPulseShare(client: QueryClient, person: string): PulseShare {
  if (typeof BroadcastChannel === 'undefined') return noSharing;
  const channel = new BroadcastChannel(pulseChannelName(person));
  // A request that was under way when the tab left may still answer; posting on a closed channel throws.
  let isOpen = true;
  channel.onmessage = (event: MessageEvent<unknown>) => {
    const message = readPulseMessage(event.data);
    if (message) keepPeerPulse(client, person, message);
  };
  return {
    share: (pulse) => {
      if (isOpen) channel.postMessage({ at: Date.now(), pulse } satisfies PulseMessage);
    },
    close: () => {
      isOpen = false;
      channel.close();
    },
  };
}

/**
 * Asks the server for the pulse, compares it with what the tab holds on every answer, also when
 * it is the same as the last (a refetch that failed, or a node whose copy was still old, must be
 * asked for again), and hands it to the peers.
 */
export async function askPulse(client: QueryClient, sharing: PulseShare | null, signal: AbortSignal) {
  const pulse = readPulse(await api.poll<unknown>('/me/pulse', signal));
  if (!pulse) throw new Error('The pulse of the server could not be read.');
  applyPulse(client, pulse);
  sharing?.share(pulse);
  return pulse;
}

/**
 * Asks the server for the pulse on a timer, once for the whole shell, and keeps the documents it
 * names up to date. The bell reads the number with `useUnreadCount`.
 */
export function usePulseKeeper(person: string): void {
  const client = useQueryClient();
  const sharing = useRef<PulseShare | null>(null);
  // Before the query, so the channel is open when its first answer is ready to share.
  useEffect(() => {
    const opened = openPulseShare(client, person);
    sharing.current = opened;
    return () => {
      opened.close();
      sharing.current = null;
    };
  }, [client, person]);
  useQuery({
    queryKey: pulseKey(person),
    queryFn: ({ signal }) => askPulse(client, sharing.current, signal),
    refetchInterval: spreadPoll(PULSE_MS),
    refetchIntervalInBackground: false,
  });
}

/** The number on the bell. It only reads: the keeper in the shell is what asks. */
export function useUnreadCount(): number {
  return useQuery<Pulse>({ queryKey: pulseKey(usePerson()), enabled: false }).data?.unread ?? 0;
}
