// SPDX-License-Identifier: Apache-2.0
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HocuspocusProvider } from '@hocuspocus/provider';
import { yUndoPluginKey } from '@tiptap/y-tiptap';
import type { Editor } from '@tiptap/core';
import type { EditorState } from '@tiptap/pm/state';
import * as Y from 'yjs';
import { api, type Json } from '../../api';
import { Avatar } from '../ui';
import { FORMAT_LEVEL, SUGGEST_SKIP } from './proposals';
import { isStillToTake, type SharedProposals } from './turns';

const ACCESS_ENDED = 'access-ended';
const TITLE_KEY = 'title';
const META_KEY = 'meta';
const BASE_KEY = 'base';
// Set while the text is that of an older version than the shared draft held before.
const REPLACED_KEY = 'replaced';
// The private draft the shared one was filled from, by the moment it was last saved.
const DRAFT_KEY = 'draft';
// The generation of the shared text the draft took in, which the service hands to the server.
const SHARED_KEY = 'shared';
// The server takes no larger snapshot (internal/collab/snapshot.go).
const MAX_SNAPSHOT_BYTES = 256 * 1024;
// No version is 0: a publish that builds on it is refused once any version exists.
const UNKNOWN_BASE = 0;
// How long a closing editor stays connected for the answer to its publish.
const PUBLISH_WAIT_MS = 30_000;

/** What the API says about editing this page together. */
export interface CollabInfo {
  enabled: boolean;
  user_id: string;
  name: string;
}

export interface Together {
  doc: Y.Doc;
  provider: HocuspocusProvider;
  userId: string;
  name: string;
  /** The latest publish of this draft, which the connection outlives (spec 106). */
  publishing?: Promise<unknown>;
}

export type LinkState = 'connecting' | 'online' | 'offline' | 'ended';

/** The socket of one page. The API checks the right to edit it before the socket opens. */
function socketAddress(pageId: string, person: string): string {
  const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws';
  const query = new URLSearchParams({ page: pageId, level: String(FORMAT_LEVEL), person });
  return `${scheme}://${window.location.host}/collab?${query.toString()}`;
}

/**
 * Asks whether this person may still edit the page together, after the service ended the
 * connection. It also ends the connection of a session that was replaced, as when the same person
 * signed in again in another tab, and then the answer is still yes.
 */
async function mayStillEdit(pageId: string, userId: string): Promise<boolean> {
  try {
    const info = await api.get<CollabInfo>(`/pages/${pageId}/collab?level=${FORMAT_LEVEL}`);
    return info.enabled && info.user_id === userId;
  } catch {
    // Every doubt is a no; the editor then says that its connection ended.
    return false;
  }
}

/**
 * A browser does not tell why a socket was refused. An ordinary request says it: when someone else
 * signed in, its refusal closes the editor, and with it the attempts to connect.
 */
function askWhyItClosed(): void {
  api.poll('/me/pulse').catch((error: unknown) => console.warn('The editor lost its connection.', error));
}

/**
 * Connects to the service for as long as the editor is open. Typing the service has not confirmed
 * lives in this tab alone: nothing of the page is kept in the browser after it closes.
 */
export function useTogether(pageId: string, info: CollabInfo | null) {
  const [together, setTogether] = useState<Together | null>(null);
  const [link, setLink] = useState<LinkState>('connecting');
  const [ready, setReady] = useState(false);
  const [session, setSession] = useState(0);
  const userId = info?.user_id;
  const name = info?.name ?? '';
  useEffect(() => {
    if (!userId) return undefined;
    let isOpen = true;
    const connectionEnded = async () => {
      const again = await mayStillEdit(pageId, userId);
      if (!isOpen) return;
      if (again) setSession((n) => n + 1);
      else setLink('ended');
    };
    const doc = new Y.Doc();
    const provider = new HocuspocusProvider({
      url: socketAddress(pageId, userId),
      name: pageId,
      document: doc,
      // The session cookie proves to the API who this is, and the API gives the service a
      // ticket in its place. The protocol still wants a token.
      token: 'session',
      onSynced: () => setReady(true),
      onStatus: ({ status }) => {
        if (isOpen && status === 'disconnected') askWhyItClosed();
        setLink((now) => {
          if (now === 'ended') return now;
          return status === 'connected' ? 'online' : 'offline';
        });
      },
      onAuthenticationFailed: () => setLink('ended'),
      onStateless: ({ payload }) => {
        if (payload === ACCESS_ENDED) void connectionEnded();
      },
    });
    provider.setAwarenessField('user', { id: userId, name });
    const joined: Together = { doc, provider, userId, name };
    setTogether(joined);
    return () => {
      isOpen = false;
      closeAfterPublish(joined, () => {
        provider.destroy();
        doc.destroy();
      });
      setTogether(null);
      setReady(false);
    };
  }, [pageId, userId, name, session]);
  return { together, link, ready };
}

/** Whether this browser fills a new shared document: the service names one person. */
export function shouldSeed(together: Together): boolean {
  const meta = together.doc.getMap(META_KEY);
  return meta.get('seeder') === together.userId && !meta.get('seeded');
}

/** The text a new shared document starts from, and the number of the version it builds on. */
export interface SeedText {
  document: Json;
  title: string;
  version: number;
  /** When the text is a private draft: the moment it was last saved. */
  draft?: string;
  /** When the text is the one people shared before they edited together: its generation. */
  shared?: number;
}

/** The generation of the shared text this draft took in, or undefined for none. */
export const takenShared = (doc: Y.Doc): unknown => doc.getMap(META_KEY).get(SHARED_KEY);

/**
 * Notes that the shared text is in the draft, after its words are: noted before, a store in between would
 * have the server give that text up.
 */
function noteTaken(doc: Y.Doc, generation: number | undefined) {
  if (generation !== undefined) doc.getMap(META_KEY).set(SHARED_KEY, generation);
}

/** Whether the shared draft was filled from the private draft saved at that moment. */
export function holdsDraft(doc: Y.Doc, savedAt: string): boolean {
  return doc.getMap(META_KEY).get(DRAFT_KEY) === savedAt;
}

/** Fills a new shared document with its first text, once, and notes its version (spec 106, D1). */
export function seed(together: Together, editor: Editor, from: SeedText) {
  if (!shouldSeed(together)) return;
  together.doc.transact(() => {
    const meta = together.doc.getMap(META_KEY);
    meta.set('seeded', true);
    meta.set(BASE_KEY, from.version);
    if (from.draft) meta.set(DRAFT_KEY, from.draft);
    together.doc.getText(TITLE_KEY).insert(0, from.title);
  });
  // The filling is nobody's edit: kept out of Undo, or an Undo within a moment would empty the
  // new shared draft for everyone, and never a proposal, also for someone suggesting.
  editor.chain().setMeta('addToHistory', false).setMeta(SUGGEST_SKIP, true).setContent(from.document).run();
  noteTaken(together.doc, from.shared);
}

/**
 * Puts another text in the place of the shared draft, with the version and the title it belongs to.
 * The version goes first: a text noted on an older version than it holds only asks once more at
 * publishing, and one noted on a newer version would undo that version unasked. The proposals in it
 * keep their authors, so this is never itself a proposal.
 */
export function replaceShared(together: Together, editor: Editor, from: SeedText) {
  together.doc.getMap(META_KEY).set(REPLACED_KEY, true);
  noteSharedBase(together.doc, from.version);
  if (from.title) writeSharedTitle(together, from.title);
  editor.chain().setMeta(SUGGEST_SKIP, true).setContent(from.document).run();
  noteTaken(together.doc, from.shared);
}

/**
 * Puts the shared text in the place of the shared draft. It reads it anew: since the editor opened,
 * someone else may have brought it in, decided some proposals and typed on, and then it does nothing.
 */
export async function bringSharedIn(
  together: Together,
  editor: Editor,
  read: () => Promise<SharedProposals>,
) {
  const shared = await read();
  const { document, title, base_version: version, generation } = shared;
  if (editor.isDestroyed || !document) return;
  if (!isStillToTake(editor.getJSON() as Json, shared, takenShared(together.doc))) return;
  replaceShared(together, editor, { document, title, version, shared: generation });
}

/**
 * The version the shared draft last agreed with: the one it was filled from, or the one its last
 * publish made (spec 106). A shared draft from before spec 106 noted none, and then it is 0, so
 * Publish asks before it replaces any published version (D4).
 */
export function sharedBase(doc: Y.Doc): number {
  const noted: unknown = doc.getMap(META_KEY).get(BASE_KEY);
  return typeof noted === 'number' && Number.isInteger(noted) && noted >= 0 ? noted : UNKNOWN_BASE;
}

/** Notes, for everyone in the shared draft, the version its publish just made (spec 106, D2). */
export function noteSharedBase(doc: Y.Doc, version: number) {
  doc.getMap(META_KEY).set(BASE_KEY, version);
}

/**
 * Which changes the shared draft holds, without any text, for the server to compare with what the
 * last version of the draft was made of (spec 106, D15). Undefined when the draft holds the changes
 * of a version but no longer its text, or when it is too large: Publish then goes by the number.
 */
function sharedSnapshot(doc: Y.Doc): string | undefined {
  if (doc.getMap(META_KEY).get(REPLACED_KEY)) return undefined;
  const bytes = Y.encodeSnapshot(Y.snapshot(doc));
  if (bytes.length > MAX_SNAPSHOT_BYTES) return undefined;
  return btoa(Array.from(bytes, (byte) => String.fromCharCode(byte)).join(''));
}

/** Whether a publish asks first when someone else published in between, or replaces that version. */
export type PublishOver = 'ask' | 'replace';

/** What a publish says about the version it builds on. */
export interface PublishBasis {
  base_version: number;
  overwrite: boolean;
  /** Only a publish of the shared draft names the people who typed there (spec 106, D12). */
  shared_draft: boolean;
  /** Which changes the shared draft holds (spec 106, D15). */
  snapshot?: string;
}

/**
 * The version a publish builds on, so the server can refuse to replace a newer one unasked
 * (PAG-023): the shared draft's own when editing together, else the private draft's. It replaces
 * a newer version only when the person chose to, also in a shared draft (spec 106, D3).
 */
export function publishBasis(together: Together | null, draftBase: number, over: PublishOver): PublishBasis {
  const snapshot = together ? sharedSnapshot(together.doc) : undefined;
  return {
    base_version: together ? sharedBase(together.doc) : draftBase,
    overwrite: over === 'replace',
    shared_draft: together !== null,
    ...(snapshot ? { snapshot } : {}),
  };
}

/**
 * Closes the connection to a shared draft, after a publish still waiting for its answer has noted
 * its version there. Leaving the editor in between would otherwise leave everyone's draft on the
 * old version, and the next publish would be told that someone else published.
 */
export function closeAfterPublish(together: Together, close: () => void) {
  if (!together.publishing) {
    close();
    return;
  }
  const waitedLongEnough = new Promise((resolve) => setTimeout(resolve, PUBLISH_WAIT_MS));
  // A refused publish is reported where it was asked for; here it only ends the wait.
  void Promise.race([together.publishing.catch(() => undefined), waitedLongEnough]).then(close);
}

/**
 * Publishes with the basis of this draft and, from a shared draft, notes the version the publish
 * made for everyone in it, after the answer (spec 106, D2). A refused publish notes nothing.
 */
export async function publishDraft<Made extends { current_version: number }>(
  together: Together | null,
  draftBase: number,
  over: PublishOver,
  send: (basis: PublishBasis) => Promise<Made>,
): Promise<Made> {
  const answer = send(publishBasis(together, draftBase, over)).then((made) => {
    if (together) noteSharedBase(together.doc, made.current_version);
    together?.doc.getMap(META_KEY).delete(REPLACED_KEY);
    return made;
  });
  if (together) together.publishing = answer;
  return answer;
}

/** The title lives in the shared document, so everyone sees it change. */
export function useSharedTitle(together: Together | null, onTitle: (title: string) => void) {
  useEffect(() => {
    if (!together) return undefined;
    const text = together.doc.getText(TITLE_KEY);
    const show = () => {
      if (text.length > 0) onTitle(text.toString());
    };
    show();
    text.observe(show);
    return () => text.unobserve(show);
  }, [together, onTitle]);
}

export function writeSharedTitle(together: Together, title: string) {
  const text = together.doc.getText(TITLE_KEY);
  together.doc.transact(() => {
    text.delete(0, text.length);
    text.insert(0, title);
  });
}

/** The Undo of this person in a shared document; a text of one person has another kind. */
export function sharedUndo(state: EditorState): Y.UndoManager | undefined {
  const undo = yUndoPluginKey.getState(state) as { undoManager?: Y.UndoManager } | undefined;
  return undo?.undoManager;
}

/** A block command is one step for undo, also on the shared document. */
export function endUndoStep(state: EditorState) {
  sharedUndo(state)?.stopCapturing();
}

interface PresentEditor {
  id: string;
  name: string;
}

function editorsOf(together: Together): PresentEditor[] {
  const seen = new Map<string, string>();
  together.provider.awareness?.getStates().forEach((state) => {
    const user = state.user as PresentEditor | undefined;
    if (user && user.id !== together.userId) seen.set(user.id, user.name);
  });
  return [...seen].map(([id, name]) => ({ id, name }));
}

/** The name of a person connected to this document now, if they are. */
export function connectedName(together: Together, id: string): string | undefined {
  return editorsOf(together).find((p) => p.id === id)?.name;
}

function jumpTo(id: string) {
  const carets = document.querySelectorAll<HTMLElement>('.collab-caret');
  const found = [...carets].find((caret) => caret.dataset.person === id);
  found?.scrollIntoView({ block: 'center' });
}

/** Everyone in this document, as buttons that lead to their cursor (COL-089, COL-093). */
export function TogetherPeople({ together }: { together: Together }) {
  const { t } = useTranslation();
  const [people, setPeople] = useState<PresentEditor[]>([]);
  useEffect(() => {
    const awareness = together.provider.awareness;
    const update = () => setPeople(editorsOf(together));
    update();
    awareness?.on('change', update);
    return () => awareness?.off('change', update);
  }, [together]);
  const names = useMemo(() => people.map((p) => p.name).join(', '), [people]);
  if (people.length === 0) return null;
  return (
    <span className="presence">
      {people.map((p) => (
        <button
          key={p.id}
          type="button"
          className="icon"
          aria-label={t('together.jump', { name: p.name })}
          title={t('together.jump', { name: p.name })}
          onClick={() => jumpTo(p.id)}
        >
          <Avatar name={p.name} size="small" />
        </button>
      ))}
      <span role="status" className="visually-hidden">
        {t('presence.here', { names })}
      </span>
    </span>
  );
}

/** A cursor with a name in words, so it never rests on colour (WCAG 1.4.1). */
export function renderCaret(user: Record<string, string>): HTMLElement {
  const caret = document.createElement('span');
  caret.className = 'collab-caret';
  caret.dataset.person = user.id ?? '';
  const label = document.createElement('span');
  label.className = 'collab-caret-name';
  label.textContent = user.name ?? '';
  caret.append(label);
  return caret;
}
