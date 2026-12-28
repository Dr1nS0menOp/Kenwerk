// SPDX-License-Identifier: Apache-2.0
// What the screens of a whiteboard read from the server (spec 128, 7.5 and 12).
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { api } from '../../api';
import { spreadPoll } from '../../polling';
import type { BoardHolder } from './session';

const POLL_MS = 30_000;

export interface WhiteboardInfo {
  version: number;
  /** When the drawing that readers see was saved: compared with the one shown, never read. */
  saved_at: string;
  /** Who edits the board now, or null when nobody does. */
  lock: BoardHolder | null;
}

/** The drawing on the screen, with the time the server gave for it. */
export interface ShownBoard {
  savedAt: string;
  drawing: string;
}

export interface BoardWordsPage {
  name: string;
  lines: { text: string; link?: string }[];
}

export const boardInfoQuery = (id: string) => ({
  queryKey: ['whiteboard', id],
  queryFn: ({ signal }: { signal?: AbortSignal }) => api.poll<WhiteboardInfo>(`/whiteboards/${id}`, signal),
});

/**
 * Reads the board to show. The time comes first: a save between the two then only makes the notice
 * of a newer save appear for nothing. The other way round a newer save could stay unseen.
 */
export async function readShown(client: QueryClient, id: string): Promise<ShownBoard> {
  const info = await client.fetchQuery({ ...boardInfoQuery(id), staleTime: 0 });
  return { savedAt: info.saved_at, drawing: await api.text(`/whiteboards/${id}/diagram`) };
}

/** Asks who edits and whether there is a newer save, twice a minute while the tab is seen. */
export const useBoardInfo = (id: string) =>
  useQuery({
    ...boardInfoQuery(id),
    refetchInterval: spreadPoll(POLL_MS),
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
  });

export const boardWordsQuery = (id: string, version?: number) => ({
  queryKey: ['whiteboard-words', id, version ?? null],
  queryFn: () =>
    api.get<{ version: number; pages: BoardWordsPage[] }>(
      `/whiteboards/${id}/text${version === undefined ? '' : `?version=${version}`}`,
    ),
});
