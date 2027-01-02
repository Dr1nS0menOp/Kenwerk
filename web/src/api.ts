// SPDX-License-Identifier: Apache-2.0
// The frontend uses only the public API, like any other client (blueprint 01).
// The shared instance, which ./i18n fills for the app: importing that here would fill it for every test
// that imports the client, and those read the keys of the texts.
import i18n from 'i18next';
import type { Condition } from './template-conditions';
import type { FieldSpec } from './template-fields';
import { notePersonChanged, requestPerson } from './request-person';

/** One field of a form the server refused, with why (spec 074, TPL-324). */
export interface FieldProblem {
  field: string;
  problem: string;
  params?: Record<string, string>;
  message: string;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    /** The refused fields of a form, when the failure is about fields. */
    readonly fields: FieldProblem[] = [],
    /** Facts beside the message, such as who holds a whiteboard. Nobody checked them yet. */
    readonly details: Readonly<Record<string, unknown>> = {},
  ) {
    super(message);
  }

  /** The seconds a refusal for going too fast asks to wait, from `Retry-After`. */
  retryAfter?: number;
}

/** How a request goes out, apart from what it asks. */
export interface Sending {
  /** A request no person asked for: it does not keep a session alive (spec 013, D8). */
  background?: boolean;
  /** Ends the request when the answer is no longer wanted, such as a search typed past. */
  signal?: AbortSignal;
  /** Lets the request go on when the tab closes. The browser takes 64 KiB of these at a time. */
  keepalive?: boolean;
}

interface Call extends Sending {
  method: string;
  path: string;
  body?: unknown;
  raw?: Blob | File;
  watch?: UploadWatch;
}

/** Follows an upload while it runs. The share goes from 0 to 1. */
export interface UploadWatch {
  onProgress?: (share: number) => void;
  signal?: AbortSignal;
}

/** True for an upload the person stopped, which is not a failure. */
export const isCancelled = (error: unknown) => error instanceof DOMException && error.name === 'AbortError';

const BACKGROUND_HEADER = 'X-Background';
const PERSON_HEADER = 'X-Person';

/** Names whom the request is for; the server refuses it once someone else signed in. */
function personHeaders(): Record<string, string> {
  const person = requestPerson();
  return person === null ? {} : { [PERSON_HEADER]: person };
}
const NO_CONTENT = 204;
const STOPPED_IN_BETWEEN = [403, 406];

// Module state, on purpose: `api` is used outside React, and what answers a request
// for proof is a dialog inside it. `ReauthProvider` sets this once.
let confirmIdentity: (() => Promise<boolean>) | null = null;
let lastRequestAt = Date.now();

/** Lets a dialog answer `reauth_required`, so the request can be sent again. */
export function answerReauthWith(confirm: (() => Promise<boolean>) | null): void {
  confirmIdentity = confirm;
}

/** When a person last did something the server saw. */
export const lastRequestTime = () => lastRequestAt;

/** Fetch cannot tell how far an upload is. This gives the same Response, so all else stays the same. */
function sendWatched(call: Call, watch: UploadWatch): Promise<Response> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    request.open(call.method, '/api/v1' + call.path);
    request.setRequestHeader('Content-Type', 'application/octet-stream');
    for (const [name, value] of Object.entries(personHeaders())) request.setRequestHeader(name, value);
    request.upload.onprogress = (e) => {
      if (e.lengthComputable) watch.onProgress?.(e.loaded / e.total);
    };
    request.onload = () => {
      const body = request.status === NO_CONTENT ? null : request.responseText;
      resolve(new Response(body, { status: request.status, statusText: request.statusText }));
    };
    request.onerror = () => reject(new TypeError('The upload did not reach the server.'));
    request.onabort = () => reject(new DOMException('The upload was stopped.', 'AbortError'));
    watch.signal?.addEventListener('abort', () => request.abort(), { once: true });
    request.send(call.raw);
  });
}

function sendOnce(call: Call): Promise<Response> {
  if (call.watch) {
    lastRequestAt = Date.now();
    return sendWatched(call, call.watch);
  }
  const headers = personHeaders();
  const init: RequestInit = { method: call.method, credentials: 'same-origin', headers };
  if (call.raw !== undefined) {
    init.body = call.raw;
    headers['Content-Type'] = 'application/octet-stream';
  } else if (call.body !== undefined) {
    init.body = JSON.stringify(call.body);
    headers['Content-Type'] = 'application/json';
  }
  if (call.signal) init.signal = call.signal;
  if (call.keepalive) init.keepalive = true;
  if (call.background) headers[BACKGROUND_HEADER] = '1';
  else lastRequestAt = Date.now();
  return fetch('/api/v1' + call.path, init);
}

async function errorOf(res: Response): Promise<ApiError> {
  let code = 'error';
  let message = res.statusText;
  let fields: FieldProblem[] = [];
  let details: Record<string, unknown> = {};
  let fromKenwerk = false;
  try {
    const e = (await res.json()) as {
      error?: { code: string; message: string; fields?: FieldProblem[]; details?: Record<string, unknown> };
    };
    fromKenwerk = !!e.error;
    if (e.error) ({ code, message } = e.error);
    fields = e.error?.fields ?? [];
    details = e.error?.details ?? {};
  } catch {
    // not JSON: keep the status text
  }
  // Kenwerk words every one of these refusals itself, so one without its words came from something in
  // between, such as a firewall or a proxy.
  if (!fromKenwerk && STOPPED_IN_BETWEEN.includes(res.status)) {
    code = 'stopped_in_between';
    message = i18n.t('app.stoppedInBetween');
  }
  if (code === 'person_changed') notePersonChanged();
  const error = new ApiError(res.status, code, message, fields, details);
  const wait = Number(res.headers.get('Retry-After'));
  if (wait > 0) error.retryAfter = wait;
  return error;
}

async function send(call: Call): Promise<Response> {
  const res = await sendOnce(call);
  if (res.ok) return res;
  const error = await errorOf(res);
  if (error.code !== 'reauth_required' || !confirmIdentity || !(await confirmIdentity())) throw error;
  const again = await sendOnce(call);
  if (!again.ok) throw await errorOf(again);
  return again;
}

async function json<T>(call: Call): Promise<T> {
  const res = await send(call);
  const body = await res.text();
  return (body ? JSON.parse(body) : undefined) as T;
}

export const api = {
  /** A `signal` ends the request early; TanStack Query hands one to every query function. */
  get: <T>(path: string, signal?: AbortSignal) => json<T>({ method: 'GET', path, signal }),
  /** For polling: see `Call.background`. */
  poll: <T>(path: string, signal?: AbortSignal) => json<T>({ method: 'GET', path, background: true, signal }),
  /** An answer that is not JSON, such as the drawing of a whiteboard. */
  text: async (path: string, signal?: AbortSignal) => (await send({ method: 'GET', path, signal })).text(),
  post: <T>(path: string, body?: unknown, sending: Sending = {}) =>
    json<T>({ ...sending, method: 'POST', path, body: body ?? {} }),
  put: <T>(path: string, body?: unknown, sending: Sending = {}) =>
    json<T>({ ...sending, method: 'PUT', path, body: body ?? {} }),
  patch: <T>(path: string, body: unknown) => json<T>({ method: 'PATCH', path, body }),
  del: <T = void>(path: string, body?: unknown, sending: Sending = {}) =>
    json<T>({ ...sending, method: 'DELETE', path, body }),
  upload: <T>(path: string, file: Blob | File, watch?: UploadWatch) =>
    json<T>({ method: 'POST', path, raw: file, watch }),
  replace: <T>(path: string, file: Blob | File) => json<T>({ method: 'PUT', path, raw: file }),
  /** An answer that is read while it comes in. A refusal before it starts is an ApiError, as for the others. */
  stream: (path: string, body: unknown, signal: AbortSignal) => send({ method: 'POST', path, body, signal }),
};

export type Json = Record<string, unknown>;

export interface User {
  id: string;
  email: string;
  display_name: string;
  type: string;
}

export interface Preferences {
  start_screen?: string;
  theme: string;
  shortcuts: boolean;
  contents: boolean;
  hover_cards: boolean;
  hide_follows: boolean;
  show_presence: boolean;
  typing_help: boolean;
  sidebar_width: number;
  /**
   * Parts of the sidebar folded shut before spec 078. Nothing reads it any more; it travels
   * along because the server keeps the whole document.
   */
  sidebar_shut: string[] | null;
  /** Height of the links of a space before spec 078. Kept for the same reason. */
  sidebar_links_height: number;
  /** The person's order of the entries of their own sidebar, or null for the default (NAV-137). */
  sidebar_order: string[] | null;
  /** The entries under More, or null for the default, which hides only Watching (NAV-142). */
  sidebar_hidden: string[] | null;
  /** Groups of the settings sidebar folded shut; the server sends null for none. */
  settings_shut: string[] | null;
  tree_view: string;
  language: string;
  time_zone: string;
  date_format: string;
  first_day: number;
  welcome_dismissed: boolean;
  tour_seen: boolean;
}

export interface Me {
  drawing_origin?: string;
  office_preview?: boolean;
  user: User;
  global_permissions: string[];
  preferences: Preferences;
  /** The key of the person's own space, or empty. */
  personal_space: string;
  needs_second_factor: boolean;
  sign_in: { weak: boolean; prompt: boolean };
  /** Zero means sessions do not end from idleness. */
  idle_minutes: number;
  /** The entry for the AI in the create menu (spec 127, D95); a node of the release before omits it. */
  ai?: AIMenu;
}

/** Nothing, the invitation to connect an AI for a system administrator, or the AI to write with. */
export type AIMenu = { state: 'none' } | { state: 'connect' } | { state: 'write'; name: string };

export interface Person {
  id: string;
  name: string;
  type: string;
  active: boolean;
  job_title: string;
  department: string;
  has_picture: boolean;
}

export interface Profile extends Person {
  email: string;
  location: string;
  about: string;
  time_zone: string;
  visibility?: Record<string, string>;
  locked_fields?: string[];
  is_self: boolean;
}

export interface Token {
  id: string;
  name: string;
  can_write: boolean;
  scopes: string[];
  /** By what it stores: a few broad scopes, fine ones, or both (spec 129). */
  style: 'classic' | 'granular' | 'mixed';
  /** The spaces the token is limited to; empty means every space its person reaches. */
  spaces: string[];
  /** Made for an assistant (spec 096). */
  assistant: boolean;
  expires_at: string;
  created_at: string;
  last_used_at: string | null;
}

export interface LoginEntry {
  method: string;
  ip: string;
  user_agent: string;
  at: string;
}

export interface MemberGroup {
  id: string;
  name: string;
  owner: boolean;
}

export interface Holder {
  subject: Subject;
  name: string;
  role: string;
  source: string;
  via: string;
  /** A person who is a guest of the instance. */
  guest: boolean;
}

export interface GrantPreview {
  gains: string[];
  loses: string[];
  people: number;
  loses_view: boolean;
}

export interface Category {
  id: string;
  name: string;
}

export interface SystemInfo {
  version: string;
}

export interface Space {
  id: string;
  key: string;
  name: string;
  description: string;
  icon: string;
  status: string;
  home_page_id: string | null;
  kind?: string;
  owner_id?: string | null;
  favourite?: boolean;
  can?: Record<string, boolean>;
  has_icon?: boolean;
  title_align?: string;
  review_months?: number;
  approval_required?: boolean;
  features?: Features;
  /** The side of a pair of spaces, draft or published, or empty (spec 073). */
  pair_role?: '' | 'draft' | 'published';
  /** What a person without access sees, for those who may administer the space (spec 094). */
  access_answer?: AccessAnswer;
  /** An administrator turned requests for access off for every space, so asking is not offered (D12). */
  access_ask_off?: boolean;
}

/** What a person without access to a space or its pages is told (spec 094). */
export type AccessAnswer = 'not_found' | 'no_access' | 'no_access_ask';

/** A space as the other side of a pair names it, for those who may see it (spec 073). */
export interface PairSpaceRef {
  id: string;
  key: string;
  name: string;
}

/** The settings of a pair, kept on the draft side (PUB-240). */
export interface PairSettings {
  notify_watchers: boolean;
  mirror_removals: boolean;
  default_note: string;
  /** Controlled pages go only by their approval (PUB-714). */
  only_approval_releases: boolean;
  /** Readers of a twin see who approved it (PUB-730). */
  show_approvers: boolean;
}

/** A space's side of a pair, for the settings section (PUB-1200). */
export interface PublishingState {
  side: '' | 'draft' | 'published';
  pair: {
    id: string;
    created_at: string;
    draft: PairSpaceRef | null;
    published: PairSpaceRef | null;
    settings: PairSettings | null;
    releasers: { type: string; id: string; name: string }[] | null;
    health: { drafts_readable: boolean; out_of_step: number; since: string | null } | null;
  } | null;
  can: { link: boolean; end: boolean; settings: boolean; release: boolean; start: boolean; verify: boolean };
}

/** What linking two spaces would change (PUB-210). */
export interface LinkPreview {
  losing_editors: { people: number; groups: number; everyone: boolean; names: string[] | null };
  drafts_readable: boolean;
  sites: number;
  links: number;
  new_space: boolean;
  restores: number;
  edited_by_hand: number;
}

/** The mark that leaves a page out of releases (PUB-420). */
export interface Exclusion {
  page_id: string;
  with_children: boolean;
  reason: string;
  at: string;
}

/** The release status of a draft page, or the release line of a twin (PUB-330, PUB-1230). */
export interface ReleaseStatus {
  side: '' | 'draft' | 'published';
  status?: ReleaseStatusWord;
  aspects: string[];
  reason?: string;
  released_version?: number;
  twin_version?: number;
  released_at?: string;
  twin_page_id?: string;
  draft_page_id?: string;
  draft_space?: PairSpaceRef;
  can_release: boolean;
  left_out?: Exclusion;
  reader_comments: number;
  /** The approval release of the approved version that did not go (PUB-711). */
  approval_release?: { outcome: 'stopped' | 'cancelled' | 'skipped'; reason: string; at: string };
  /** When what a twin shows was approved, and by whom when the pair shows approvers (PUB-730). */
  approval?: { approved_at: string; version: number; approved_by?: string; signatures?: SignatureView[] };
  can_verify: boolean;
  /** On a draft page, for those who release: what each released version became (PUB-911). */
  released_as?: ReleasedAs[];
  /** On a twin: the person would edit it, were it not for the pair (PUB-1231). */
  would_edit?: boolean;
}

/** A version of a draft page and the version of the published page it became (PUB-911). */
export interface ReleasedAs {
  draft_version: number;
  twin_version: number;
  released_at: string;
  run_id: string;
}

/** What verifying a twin found (PUB-732, PUB-920). */
export type VerifyOutcome =
  'verified' | 'differs' | 'draft_changed' | 'not_released' | 'cannot_verify' | 'draft_purged';

/** What verifying a twin found (PUB-732). */
export interface ReleaseVerification {
  outcome: VerifyOutcome;
  twin_page_id?: string;
  draft_version?: number;
  twin_version?: number;
}

/** One twin in the report of a space-wide verification (PUB-920). */
export interface VerifiedPage {
  twin_page_id: string;
  draft_page_id?: string;
  title: string;
  outcome: VerifyOutcome;
  draft_version?: number;
}

/** The report of a space-wide verification, the result of its job (PUB-920). */
export interface SpaceVerification {
  counts: Partial<Record<VerifyOutcome, number>>;
  pages: VerifiedPage[];
  hidden: number;
}

/** What starting a draft space from a space with content changes, in numbers (PUB-1309). */
export interface StartPreview {
  pages: number;
  hidden: number;
  restricted: number;
  files: number;
  bytes: number;
  posts: number;
  databases: number;
  archived: number;
  unpublished: number;
  move_to_draft: { people: number; groups: number; everyone: boolean; names: string[] | null };
  seconds: number;
}

/** A background job as its maker follows it: when done its result is the job's own, when
 * failed it holds the error. */
export interface JobState {
  id: string;
  status: 'queued' | 'running' | 'done' | 'failed';
  result: unknown;
}

export type ReleaseStatusWord =
  | 'not_released'
  | 'released'
  | 'waiting_approval'
  | 'changed'
  | 'cannot_release'
  | 'left_out'
  | 'left_out_released'
  | 'removed';

/** One row of the release screen (PUB-1211). */
export interface ReleaseRow {
  page_id: string;
  twin_page_id?: string;
  title: string;
  emoji: string;
  path: string[];
  status: ReleaseStatusWord;
  aspects: string[];
  reason?: string;
  released_version: number;
  current_version: number;
  released_at: string | null;
  since: string;
  left_out?: Exclusion;
  twin_restricted: boolean;
}

/** A run of a release as the screen shows it (PUB-453, PUB-910, PUB-1214). */
export interface ReleaseRun {
  id: string;
  scope: 'page' | 'branch' | 'space' | 'pages' | 'take_off';
  status: 'previewed' | 'queued' | 'running' | 'stopped' | 'cancelled' | 'done' | 'failed' | 'expired';
  note: string;
  silent: boolean;
  actor_name: string;
  /** Who started the run: a person, approval or the workflow (PUB-902). */
  actor_type: 'user' | 'approval' | 'workflow';
  /** The person whose act started a run of the system. */
  caused_by_name: string;
  total: number;
  done: number;
  batches: number;
  batches_done: number;
  stop_reason?: string;
  previewed_at: string;
  started_at: string | null;
  finished_at: string | null;
  pages?: RunPage[];
}

/** One page of a run's preview or report. */
export interface RunPage {
  page_id: string;
  twin_page_id?: string;
  title: string;
  action: string;
  aspects: string[];
  reason?: string;
  outcome?: string;
}

/** One part of the release screen (PUB-1210). */
export interface ReleaseScreen {
  tiles: {
    not_released: number;
    changed: number;
    cannot_release: number;
    removed: number;
    left_out: number;
    waiting_approval: number;
  };
  rows: ReleaseRow[];
  more: boolean;
  going: ReleaseRun | null;
}

/** What a run of more than one page would do (PUB-430). */
export interface RunPreview {
  id: string;
  scope: string;
  counts: {
    make: number;
    change: number;
    update: number;
    take_off: number;
    archive: number;
    left_out: number;
    restricted: number;
    cannot: number;
    hidden: number;
  };
  pages: RunPage[];
  skipped: RunPage[];
  kept_below: RunPage[];
  files: number;
  bytes: number;
  room: number | null;
  fits: boolean;
  links_as_text: number;
  batches: number;
  expires_at: string;
}

/** What releasing one page would do (PUB-430). */
export interface ReleasePreview {
  id: string;
  version: number;
  action: 'make' | 'change' | 'update' | 'none';
  aspects: string[];
  placed_higher: boolean;
  files: number;
  bytes: number;
  links_as_text: number;
  expires_at: string;
}

export interface DirectorySpace extends Space {
  page_count: number;
  last_changed: string;
  administrators: string[];
}

export interface Shortcut {
  id?: string;
  label: string;
  target: string;
}

export interface SpaceOverview {
  page_count: number;
  administrators: string[];
  owners: { id: string; name: string }[];
  recent: ListedPage[];
  posts: BlogPost[];
}

export interface BlogPost {
  id: string;
  title: string;
  emoji: string;
  space_id: string;
  space_key: string;
  space_name: string;
  author_name: string;
  published_at: string;
  excerpt: string;
}

export interface Stage {
  text: string;
  color: string;
}

export interface LabelCount {
  label: string;
  count: number;
}

export interface Verified {
  by: string;
  by_name: string;
  at: string;
  until: string;
  version: number;
  changed_after: boolean;
  expired: boolean;
}

export interface ApprovalMark {
  round_id: string;
  status: string;
  approved_version: number;
  is_current: boolean;
  asked: number;
  answered: number;
  must_answer: boolean;
}

export interface ApprovalRound {
  id: string;
  asked_by: string;
  asked_by_name: string;
  message: string;
  due_on: string;
  title: string;
  base_version: number;
  approved_version: number;
  status: string;
  created_at: string;
  answers: { user_id: string; name: string; answer: string; comment: string }[];
  document?: Json;
}

/**
 * A question of a template, with its settings (spec 074, wave GT2), as the server sends it.
 * The kind is read with `fieldSpecOf`, which treats a kind this release does not know as a line.
 */
export type TemplateField = Omit<FieldSpec, 'kind'> & { kind: string };

export interface TemplateSummary {
  id: string;
  space_id: string | null;
  name: string;
  description: string;
  category: string;
  labels: string[];
  title_pattern: string;
  steps: TemplateStep[];
  default_parent: string | null;
  hidden: boolean;
  promoted: boolean;
  starter: boolean;
  favourite: boolean;
  version: number;
  /** Uses a part of guided templates, offered only while that part is on (spec 074). */
  guided: boolean;
  /** The template version a form opened on this answer is bound to (TPL-603). */
  template_version: number;
  /** The workflow a page made from it enters (spec 064, DOC-560). */
  workflow_id: string | null;
  fields?: TemplateField[];
  /** How many pages the template makes (TPL-1021). */
  pages?: number;
  document?: Json;
  /** The groups the form's conditions test that the reader is in, and those gone (TPL-402). */
  condition_groups?: { member: string[]; missing: string[] };
  /** The state of the newest version (spec 074, TPL-510); template_version is the one in use. */
  state?: TemplateState;
  /** The person asking owns it. */
  mine?: boolean;
  /** A condition of the newest version tests a group that was deleted (TPL-1468). */
  groups_gone?: boolean;
}

/** The states of a template and of its versions (spec 074, TPL-510, TPL-602). */
export type TemplateState = 'draft' | 'waiting' | 'approved' | 'sent_back' | 'withdrawn' | 'superseded';

/** One proposal or decision about a version of a template (TPL-522). */
export interface TemplateDecision {
  id: string;
  version: number;
  decision: 'proposed' | 'approved' | 'sent_back' | 'withdrawn';
  person_id: string;
  person_name: string;
  comment: string;
  at: string;
}

/** The history of a template, and what the reader may do with it (TPL-602, TPL-1030). */
export interface TemplateHistory {
  versions: TemplateVersionRow[];
  approved: number;
  state: TemplateState;
  can: { propose: boolean; decide: boolean; withdraw: boolean; nobody_else: boolean };
}

/** Who may use and edit a template, and where one of all spaces is offered (TPL-500, TPL-502). */
export interface TemplateRights {
  use: { type: 'user' | 'group'; id: string }[];
  edit: { type: 'user' | 'group'; id: string }[];
  chosen: boolean;
  spaces: string[];
  names: Record<string, string>;
  all_spaces: boolean;
}

/** A step of a template's form, which a condition may hide (spec 074, TPL-330, TPL-421). */
export interface TemplateStep {
  title: string;
  fields: string[];
  condition?: Condition;
}

/** A rule that adds a label to the page of an entry (spec 074, TPL-423). */
export interface LabelRule {
  entry: string;
  label?: string;
  field?: string;
  when?: Condition;
}

/** One page a set will make, as the check step shows it (TPL-340). */
export interface PlannedPage {
  entry: string;
  entry_name: string;
  parent_entry: string;
  id: string;
  title: string;
  exists: boolean;
  labels: string[];
  restricted: '' | 'view' | 'edit';
}

/** What the dry run of a set answers (TPL-341). */
export interface SetCheck {
  version: number;
  pages: PlannedPage[];
  parent_id: string | null;
  default_parent_unusable: boolean;
  background: boolean;
  publish: boolean;
}

/** A version of a template, as its history lists it (ORG-060). */
export interface TemplateVersionRow {
  number: number;
  author_id: string;
  author_name: string;
  state: TemplateState;
  created_at: string;
  pages: number;
  decisions: TemplateDecision[];
  /** How many sets the version made, for those who manage the template (TPL-613). */
  sets?: number;
}

/** One readable line of what a version changed besides its texts (TPL-602). */
export interface TemplateSettingChange {
  code: string;
  entry?: string;
  field?: string;
  step?: string;
  value?: string;
  required?: boolean;
  condition?: Condition;
}

/** What a version changed, page by page (ORG-060), and the rest as a list (TPL-602). */
export interface TemplateChanges {
  number: number;
  previous: number;
  settings: boolean;
  list: TemplateSettingChange[];
  entries: {
    key: string;
    name: string;
    change: 'added' | 'removed' | 'changed' | 'same';
    blocks: DiffBlock[];
  }[];
}

/** The sets one version made, as its managers see them (TPL-613). */
export interface TemplateVersionSets {
  version: number;
  count: number;
  hidden: number;
  sets: { id: string; created_at: string; pages: number; root: PageRef }[];
}

/** Where a page came from, for its Details panel (TPL-611, TPL-612). */
export interface TemplateOrigin {
  made: boolean;
  made_at: string;
  named: boolean;
  template_id?: string;
  name?: string;
  version?: number;
  deleted: boolean;
  history: boolean;
  newer: boolean;
  set: PageRef[];
}

/** What an import left out and asks to choose again (TPL-852). */
export interface TemplateImportNotes {
  people_left_out: number;
  groups_to_choose: string[];
  condition_groups_to_choose: number;
  suggestions_left_out: string[];
}

/** Who a page made from an entry of a template is restricted to (spec 074, TPL-130). */
export interface EntryRestrictions {
  view: { type: 'user' | 'group'; id: string }[];
  edit: { type: 'user' | 'group'; id: string }[];
  /** An import asks for the lists to be chosen again before approval (TPL-852). */
  choose_again?: boolean;
}

/** One page a guided template makes (spec 074, TPL-100). */
export interface TemplateEntry {
  key: string;
  name: string;
  kind: 'page' | 'folder';
  parent: string;
  title_pattern: string;
  labels: string[];
  restrictions: EntryRestrictions;
  workflow_id: string | null;
  /** The page is made only when this holds (TPL-420). */
  condition?: Condition;
  document?: Json;
}

/** The pages a template makes, as its newest version says. */
export interface TemplateEntries {
  version: number;
  publish: boolean;
  default_parent: string | null;
  entries: TemplateEntry[];
  label_rules: LabelRule[];
  /** Today's names of the groups and spaces its conditions test, by id. */
  names: Record<string, string>;
}

/** What making pages from a template answers: the set, or the job that makes a large one. */
export type SetOutcome = { kind: 'made'; page: Page; set_id: string } | { kind: 'queued'; job_id: string };

export interface ContentRow {
  id: string;
  parent_id: string | null;
  title: string;
  owner_id: string;
  owner_name: string;
  owner_disabled: boolean;
  stage_text: string;
  stage_color: string;
  labels: string[];
  created_at: string;
  updated_at: string;
  children: number;
}

export interface BulkFailure {
  id: string;
  reason: string;
}

export interface ArchivedPage {
  id: string;
  parent_id: string | null;
  title: string;
  archived_at: string;
  archived_by_name: string;
}

export interface CopyImpact {
  restrictions_lost: string[];
  needs_manage: boolean;
  /** False when the target space has no room for the files of the page. */
  fits: boolean;
}

export interface MoveImpact {
  pages: number;
  hidden: boolean;
  restrictions_lost: string[];
  restrictions_gained: string[];
  needs_manage: boolean;
  other_space: boolean;
  /** False when the target space has no room for the files of the branch. */
  fits: boolean;
}

export interface TreeNode {
  id: string;
  parent_id: string | null;
  position: number;
  title: string;
  status: string;
  emoji: string;
  restricted: boolean;
  has_draft: boolean;
  updated_at: string;
  updated_by_name: string;
  visited_at: string | null;
  kind: string;
  link_target: string;
  /** How a link entry opens: `open` goes to its address, `card` shows a card of it (spec 127). */
  link_display: string;
  owner_name: string;
  stage_text: string;
  stage_color: string;
  /** Rows this person gets below this one. Only the parts of a tree say this. */
  has_children?: boolean;
}

/** A part of a tree, and the levels that go on past it. */
export interface TreeParts {
  pages: TreeNode[];
  more: { parent_id: string | null; offset: number }[];
}

/** What a filter or a flat view found, with the rows above the matches. */
export interface TreeFound {
  pages: TreeNode[];
  matches: string[];
  capped: boolean;
}

export interface PageLook {
  language: string;
  emoji: string;
  full_width: boolean;
  title_align: string;
  hide_children: boolean;
  header_attachment_id: string | null;
  header_position: number;
}

export interface Page extends PageLook {
  comments_closed: boolean;
  id: string;
  space_id: string;
  parent_id: string | null;
  title: string;
  status: string;
  current_version: number;
  created_by: string;
  updated_at: string;
  kind: string;
  owner_id: string;
  stage_text: string;
  stage_color: string;
  review_on: string;
  archived_at: string | null;
  published_at: string | null;
  link_target: string;
  /** How a link entry opens: `open` goes to its address, `card` shows a card of it (spec 127). */
  link_display: string;
  /** A page that needs no publishing: its versions are made by themselves (spec 127). */
  live?: boolean;
}

/** Why a live document makes no versions by itself for now. */
export type LivePause = 'writer' | 'controlled' | 'changed' | 'refused' | 'stale_draft' | 'service';

/** What a live document says about its automatic versions. */
export interface LiveInfo {
  automatic_at: string | null;
  paused?: LivePause;
}

/** A page without its text: enough for a menu or a dialog. */
export interface PageSummary extends Page {
  favourite: boolean;
  can: Record<string, boolean>;
}

/** What is on in a space, by name. The server always sends every feature. */
export interface Features {
  comments: boolean;
  reactions: boolean;
  [name: string]: boolean;
}

export interface PageDetail extends PageSummary {
  /** Only on a live document. */
  live_info?: LiveInfo;
  features: Features;
  /** Not there for a whiteboard: its drawing has a route of its own. */
  document: Json;
  breadcrumbs: { id: string; title: string; emoji: string }[];
  created_by_name: string;
  updated_by_name: string;
  has_draft: boolean;
  restricted: boolean;
  owner_name: string;
  owner_disabled: boolean;
  labels: string[];
  verified: Verified | null;
  seen_version: number;
  scheduled: { at: string; silent: boolean } | null;
  approval: ApprovalMark | null;
  control: ControlInfo | null;
  /** The person reads this page only because they are asked to review it (DOC-203). */
  review_only: boolean;
  /** The current key of the page's space, and the page's canonical address (spec 094). */
  space_key: string;
  address: string;
  /** The AI that wrote the page from a request, until its first publish (spec 127, D93). */
  written_with?: string;
}

/** What a state means to Kenwerk, whatever a space calls it (spec 064). */
export type WorkflowStateKind = 'draft' | 'in_review' | 'approved' | 'rejected' | 'obsolete';

/** Which step the system takes when a review passes or asks for changes (spec 064, DC2). */
export type WorkflowOutcome = 'approved' | 'changes' | 'overdue' | 'review_due';

export interface WorkflowTransition {
  id: string;
  name: string;
  description: string;
  from: string;
  to: string;
  requires_comment: boolean;
  outcome?: WorkflowOutcome;
  /** The meaning of the signature the step requires, when it requires one (DOC-700). */
  signature_meaning?: string;
}

/** How many reviewers must approve: all, a number of them, or any one. */
export type ReviewRule = 'all' | 'quorum' | 'any';

export interface WorkflowReviewer {
  type: 'user' | 'group' | 'role';
  id: string;
}

export interface WorkflowReview {
  reviewers: WorkflowReviewer[];
  rule: ReviewRule;
  quorum?: number;
  authors_may_review: boolean;
  authors_may_add: boolean;
  /** How long the reviewers have, in working days, and who is asked when it runs out (DOC-230). */
  due?: WorkflowDue;
}

export interface WorkflowDue {
  working_days: number;
  remind_before: number;
  escalate?: WorkflowReviewer[];
}

export interface WorkflowState {
  id: string;
  name: string;
  description: string;
  kind: WorkflowStateKind;
  start: boolean;
  timed: boolean;
  review?: WorkflowReview;
  /** An approved state that releases its pages to the published space (spec 073, PUB-710). */
  release_when_approved?: boolean;
  /** A review state in which no new version can be published while its round runs (DOC-331). */
  lock_editing?: boolean;
  /** The review period of a timed approved state, in months (DOC-800). */
  review_months?: number;
  /** Groups asked to confirm they read each version approved into the state (DOC-820). */
  read_and_understood?: { groups: string[] };
}

export interface WorkflowDefinition {
  states: WorkflowState[];
  transitions: WorkflowTransition[];
}

export interface Workflow {
  id: string;
  space_id: string;
  name: string;
  description: string;
  version: number;
  definition: WorkflowDefinition;
  archived: boolean;
  created_at: string;
  /** When its newest version was saved. */
  saved_at: string;
  /** Names of the people, groups and roles its reviews name, for those who may change it. */
  names?: Record<string, string>;
  pages: number;
  space_workflow: boolean;
  /** The kinds the workflow of the whole space governs; absent for any other workflow. */
  space_kinds?: string[];
  /** Labels that keep pages out of the workflow of the whole space (DOC-402). */
  exempt_labels?: string[];
  template_id: string | null;
  template_version: number | null;
  template_latest: number | null;
}

/** Where pages land when the workflow that governs them changes, for the preview (DOC-140). */
export interface Landing {
  pages: number;
  approved: number;
  start: number;
  kept: number;
  leaving: number;
  revealed: number;
  unchanged: number;
  replaced_workflows: { id: string; title: string }[];
}

/** A rule a workflow breaks, with the state or transition it is about. */
export interface WorkflowProblem {
  rule: string;
  subject?: string;
  message: string;
}

/** One difference between two versions of a workflow. */
export interface WorkflowChange {
  kind: string;
  id: string;
  from?: string;
  to?: string;
}

export interface WorkflowVersion {
  version: number;
  definition: WorkflowDefinition;
  saved_by: string;
  saved_at: string;
  changes: WorkflowChange[];
}

/** A workflow Kenwerk ships, which a space copies to start (DOC-131). */
export interface WorkflowExample {
  key: string;
  name: string;
  description: string;
  definition: WorkflowDefinition;
}

export interface WorkflowTemplateCopy {
  workflow_id: string;
  workflow_name: string;
  space_id: string;
  space_name: string;
  version: number;
}

/** An instance template of a workflow (DOC-130). */
export interface WorkflowTemplate {
  id: string;
  name: string;
  description: string;
  version: number;
  definition: WorkflowDefinition;
  saved_at: string;
  /** Names of the people, groups and roles it names, for administrators. */
  names?: Record<string, string>;
  copies?: WorkflowTemplateCopy[];
}

export interface ReviewerRow {
  user_id: string;
  name: string;
  source: 'user' | 'group' | 'role' | 'added';
  source_name: string;
  answer: '' | 'approve' | 'changes';
  comment: string;
  answered_at: string | null;
  removed: boolean;
  removed_reason: string;
  /** How the person came to be asked besides the entries of the state (DOC-240 to DOC-242). */
  via: '' | 'delegated' | 'stand_in' | 'escalated';
  via_from: string;
  via_reason: string;
}

export interface ReviewComment {
  id: string;
  user_id: string;
  name: string;
  body: string;
  created_at: string;
}

export interface ReviewText {
  version: number;
  title: string;
  document: Json;
}

/** The round of a controlled page, for its authors and reviewers (DOC-250, DOC-921). */
export interface ReviewPanelData {
  round_id: string | null;
  status: string;
  ended_reason: string;
  started_at: string | null;
  state_id: string;
  state_name: string;
  in_review: boolean;
  rule: ReviewRule | '';
  needed: number;
  approved: number;
  asked: number;
  independent: boolean;
  my_answer: '' | 'approve' | 'changes';
  reviewers: ReviewerRow[];
  comments: ReviewComment[];
  base: ReviewText | null;
  head: ReviewText | null;
  /** The change from the approved version, when the server compares for the panel. */
  changes?: DiffBlock[];
  can: { answer: boolean; add: boolean; remove: boolean; comment: boolean; delegate: boolean; hand: boolean };
  /** The meaning an approval is signed with, or empty when approvals are not signed. */
  signature_meaning: string;
  /** The due date of the stage, when its state sets one (DOC-230, DOC-924). */
  due_at: string | null;
  overdue: boolean;
}

/** A request to confirm reading the version readers see (DOC-820, DOC-824). */
export interface ReadRequest {
  version: number;
  confirmed: boolean;
  /** The person opened this version in this session, so the confirmation is offered. */
  can_confirm: boolean;
}

/** Why the conditions of a step hold it back (DOC-120). */
export type BlockedReason =
  | 'label_missing'
  | 'label_present'
  | 'label_gone'
  | 'unchanged'
  | 'no_attachment'
  | 'none_holds'
  | 'bad_conditions';

/** The workflow of a controlled page, as the band near its title shows it. */
export interface ControlInfo {
  workflow_id: string;
  workflow_name: string;
  workflow_version: number;
  state_id: string;
  state_name: string;
  state_kind: WorkflowStateKind;
  approved_version: number | null;
  approved_at: string | null;
  approved_by: string;
  head_version: number;
  shows_working: boolean;
  governed_by: 'space' | 'page' | 'branch';
  governed_from: string | null;
  governed_from_title: string;
  set_by: string;
  transitions: WorkflowTransition[];
  /** The person is asked to review the page now. */
  reviewing: boolean;
  /** The page waits for the answers of reviewers. */
  in_review: boolean;
  /** The signatures of the version on display (DOC-740). */
  signatures: SignatureView[];
  /** The due date of the stage the page is in (DOC-230). */
  due_at: string | null;
  overdue: boolean;
  /** The next periodic review date (DOC-801). */
  next_review_at: string | null;
  read_request?: ReadRequest;
  /** Approved by one of the approval rounds from before workflows, never signed (DOC-1103). */
  carried_over: boolean;
  /** Why each step its conditions hold back cannot be taken now. */
  blocked: Record<string, BlockedReason>;
  /** No new version can be published while the review runs (DOC-331). */
  locked: boolean;
}

/** A signature as a page and its history show it. */
export interface SignatureView {
  id: string;
  version: number;
  signer_name: string;
  meaning: string;
  meaning_name: string;
  signed_at: string;
  method: 'password_and_code' | 'passkey' | 'identity_provider';
  mark: 'valid' | 'does_not_match';
  reason?: string;
}

/** What a signature states (DOC-721). */
export interface SignatureMeaning {
  key: string;
  name: string;
  description: string;
  built_in: boolean;
}

/** What the signing dialog shows before anything else, and how to confirm (DOC-720). */
export interface SignaturePrompt {
  page_id: string;
  title: string;
  version: number;
  step_name: string;
  meaning: SignatureMeaning;
  start: {
    token: string;
    methods: ('password_and_code' | 'passkey' | 'identity_provider')[];
    passkey?: { publicKey: PublicKeyCredentialRequestOptionsJSON };
    expires_at: string;
  };
}

export interface Draft {
  title: string;
  document: Json;
  base_version: number;
  updated_at: string;
  /** What the draft knows of the shared proposals of the page (spec 105, section 2.12). */
  proposal_generation?: number | null;
  proposal_decisions?: { accept: string[] | null; reject: string[] | null; withdraw: string[] | null } | null;
}

export interface Version {
  number: number;
  title: string;
  author_name: string;
  summary: string;
  restored_from: number | null;
  imported?: boolean;
  created_at: string;
  document?: Json;
  removed?: boolean;
  signatures?: SignatureView[];
}

export interface WordOp {
  op: 'equal' | 'added' | 'removed';
  text: string;
}

export interface DiffBlock {
  op: 'equal' | 'added' | 'removed' | 'changed';
  type: string;
  before?: string;
  after?: string;
  words?: WordOp[];
  node?: Json;
  previous?: Json;
}

export interface Attachment {
  id: string;
  page_id: string;
  filename: string;
  version: number;
  size: number;
  content_type: string;
  inline: boolean;
  office: boolean;
  created_by: string;
  updated_at: string;
  /** Set while the file waits for the virus scanner, or after it rejected the file (spec 111). */
  quarantine?: 'pending' | 'rejected';
}

/** A file as the list of a page shows it. */
export interface FileRow extends Attachment {
  comment: string;
  added_by: string;
  created_at: string;
  labels: string[];
  in_use: boolean;
  clearable: boolean;
}

export interface Subject {
  type: string;
  id: string;
}

export interface Grant {
  subject: Subject;
  name: string;
  permissions: string[];
}

export interface NamedSubject extends Subject {
  name: string;
}

export interface Restrictions {
  view: NamedSubject[];
  edit: NamedSubject[];
  inherited: { page_id: string; title: string }[];
}

export interface DirectoryEntry {
  type: string;
  id: string;
  name: string;
  detail: string;
}

export interface TrashItem {
  id: string;
  object_type: string;
  title: string;
  deleted_at: string;
  purge_after: string;
  deleted_by_name: string;
  hidden: boolean;
}

export interface SearchResult {
  page_id: string;
  space_key: string;
  space_name: string;
  title: string;
  snippet: string;
  updated_at: string;
  emoji?: string;
  kind?: string;
  stage_text?: string;
  stage_color?: string;
  archived?: boolean;
  /** A result from the draft space of a pair (spec 073, PUB-801). */
  draft?: boolean;
  /** The home page of its space, which a list marks as one (NAV-156). */
  home?: boolean;
  breadcrumbs?: { id: string; title: string }[];
  comment_id?: string;
  /** Set when a task was found (COL-040); the rest of the result is about its page. */
  task?: { id: string; done: boolean; due: string | null; assignee_name: string };
}

export interface SearchAnswer {
  results: SearchResult[];
  total: number;
  capped: boolean;
  suggestion: string;
  /** The search gave up: no results then means "not known", never "nothing there". */
  timed_out: boolean;
}

export interface ListedPage {
  id: string;
  title: string;
  emoji: string;
  space_key: string;
  space_name: string;
  at: string;
  unpublished: boolean;
}

export interface PageRef {
  id: string;
  title: string;
  emoji: string;
  space_key: string;
  space_name: string;
}

export interface PageFacts {
  created_at: string;
  created_by_name: string;
  updated_at: string;
  updated_by_name: string;
  contributors: { id: string; name: string; versions: number }[];
  incoming: PageRef[];
  outgoing: PageRef[];
  children: PageRef[];
}

export interface CommentAnchor {
  kind: 'text' | 'image' | 'proposal';
  /** For a thread on a proposal: which one, what it removes and adds, and what became of it. */
  proposal_id?: string;
  before?: string;
  after?: string;
  outcome?: 'accepted' | 'rejected' | 'withdrawn' | 'closed' | 'dropped';
  exact?: string;
  prefix?: string;
  suffix?: string;
  offset?: number;
  version?: number;
  attachment_id?: string;
}

export interface Reaction {
  emoji: string;
  count: number;
  mine: boolean;
}

export interface Reactor {
  emoji: string;
  names: string[];
  more: number;
}

export interface Comment {
  id: string;
  page_id: string;
  parent_id: string | null;
  author_id: string;
  author_name: string;
  author_active: boolean;
  body: Json | null;
  anchor: CommentAnchor | null;
  status: 'open' | 'resolved';
  editors_only: boolean;
  removed: boolean;
  unread: boolean;
  created_at: string;
  edited_at: string | null;
  resolved_at: string | null;
  resolved_by: string;
  reactions: Reaction[];
  can: { edit: boolean; delete: boolean; resolve: boolean };
  replies: Comment[];
}

export interface CommentPage {
  threads: Comment[];
  inline: Comment[];
  total: number;
  unread: number;
  closed: boolean;
  seen_at: string;
}

export interface MentionCandidate {
  kind: 'user' | 'group';
  id: string;
  name: string;
  members?: number;
  can_view: boolean;
}

export interface TaskItem {
  id: string;
  text: string;
  done: boolean;
  due: string | null;
  page_id: string;
  page_title: string;
  space_name: string;
  assignee_name: string;
}

export interface Notification {
  id: string;
  type: string;
  reason: string;
  actors: string[];
  count: number;
  page_id: string;
  page_title: string;
  /** The kind of content, for its icon (COL-118). */
  page_kind: string;
  space_id: string;
  space_name: string;
  /** The key of the space, for a link to one of its screens (spec 114). */
  space_key?: string;
  /** The canonical address of the page, read with the row (spec 094). */
  address: string;
  comment_id: string | null;
  read: boolean;
  at: string;
  /** The start of the comment, when the panel asked for it and the person may read it. */
  excerpt?: string;
  /** What the first proposals of the line remove and add (spec 105). */
  proposals?: { before: string; after: string }[];
  data: {
    message?: string;
    request_id?: string;
    export_id?: string;
    filename?: string;
    email?: string;
    /** A message of a rule about a page in the trash. */
    trashed?: boolean;
    answer?: 'approved' | 'refused';
    reason?: string;
    /** What became of an approval release (PUB-820). */
    outcome?: string;
    /** The template a proposal or a decision is about, and what was decided (spec 074, TPL-722). */
    template_id?: string;
    decision?: 'proposed' | 'approved' | 'sent_back' | 'withdrawn';
    /** How many pages of a set the person may see, or the pages of a set that mention them (TPL-720, TPL-721). */
    pages?: number | string[];
    /** A set made in the background is ready (TPL-1433). */
    ready?: boolean;
    /** Why a scheduled publish did not go out (spec 106, D10). */
    failure?: 'version_conflict' | 'published' | 'refused';
    /** How many proposals were made, or what became of them (spec 105). */
    count?: number;
    accepted?: number;
    rejected?: number;
    closed?: number;
    /** For a message of a rule about itself: its name, and what happened to it (spec 121, wave AU11). */
    rule?: string;
    /** The rule itself, which a notice that hangs on no page points at. */
    rule_id?: string;
    what?: 'failed' | 'paused' | 'stopped' | 'taken_over' | 'changed_by_other' | 'skipped_values';
  };
}

export interface NotificationSettings {
  channels: Record<string, string>;
  digest_frequency: string;
  digest_day: number;
  digest_hour: number;
  time_zone: string;
  quiet_start: string;
  quiet_end: string;
  paused_until: string;
  auto_watch_create: boolean;
  auto_watch_edit: boolean;
  auto_watch_comment: boolean;
  notify_own: boolean;
  comment_order: string;
}

export interface WatchEntry {
  type: 'page' | 'branch' | 'space';
  id: string;
  title: string;
  space_name: string;
  since: string;
}

export interface FeedItem {
  page_id: string;
  title: string;
  emoji: string;
  space_key: string;
  space_name: string;
  excerpt: string;
  author_name: string;
  kind: string;
  at: string;
  reactions: number;
  comments: number;
  /** The pages of a release run the person may see, for an item of kind released. */
  pages?: number;
}

export interface AccessEntry {
  type: string;
  id: string;
  name: string;
}

export interface AccessLevel {
  title: string;
  kind: string;
  pages: number;
  can_manage: boolean;
}

export interface AccessRequest {
  id: string;
  page_id: string;
  requester_name: string;
  kind: string;
  status: string;
  effect: string;
  levels: AccessLevel[];
  can_allow: boolean;
  created_at: string;
}

export interface MailEntry {
  id: string;
  kind: string;
  status: string;
  attempts: number;
  last_error: string;
  created_at: string;
  sent_at: string | null;
}

export interface DeleteImpact {
  pages: number;
  incoming: PageRef[];
  incoming_total: number;
}

export interface QuickResults {
  pages: SearchResult[];
  posts?: SearchResult[];
  spaces: Space[];
  files: { id: string; filename: string; page_id: string; page_title: string; space_name: string }[];
  people: { id: string; name: string }[];
}

export interface Job {
  id: string;
  status: string;
  result: {
    pages?: number;
    files?: number;
    warnings?: string[];
    error?: string;
    done?: number;
    failed?: BulkFailure[];
  };
}

export interface UserDetail {
  id: string;
  type: string;
  status: string;
  email: string;
  display_name: string;
  source: string;
  has_password: boolean;
  totp_enabled: boolean;
  /** Password login stopped after too many wrong passwords in a row. */
  password_locked: boolean;
  passkeys: number;
  global_permissions: string[];
  expires_at: string | null;
  last_login_at: string | null;
  /** When the account was disabled, while it is (spec 114, D10). */
  disabled_at?: string | null;
  /** Disabled 90 days ago or longer and not anonymised: a reminder to act (SEC-913). */
  left_long_ago?: boolean;
  /** The keys of the spaces a guest can open. Empty for members. */
  spaces?: string[];
}

/** A reset link an administrator sent: mailed, or handed back once to pass on. */
export type ResetLink = { mailed: true } | { mailed: false; link: string };

export interface Group {
  id: string;
  name: string;
  description: string;
  source: string;
  members: number;
  global_permissions: string[];
}

/** The credential an audit event came through; an event of the browser has none (spec 096). */
export interface Via {
  kind: 'token' | 'grant';
  /** Whether the credential is for an AI assistant. */
  assistant: boolean;
}

export interface AuditEvent {
  id: string;
  /** Zero while the event waits for the sealer (ADR-041). */
  seq: number;
  sealed: boolean;
  occurred_at: string;
  actor_type: string;
  actor_id?: string;
  action: string;
  object_type?: string;
  object_id?: string;
  result: string;
  ip?: string;
  details?: Json;
  via?: Via;
  via_name?: string;
}

export interface ExportOptions {
  comments: boolean;
  versions: boolean;
  attachments: boolean;
  restricted: boolean;
  paper: string;
  orientation: string;
  contents: boolean;
}

export interface ExportRun {
  id: string;
  format: string;
  state: string;
  filename: string;
  size: number;
  report: {
    pages: number;
    skipped: number;
    restricted: number;
    drafts?: string[];
    failed?: string[];
    explanation?: string;
  };
}

export interface ExportPolicy {
  rules: { format: string; enabled: boolean; group_ids: string[] }[];
  limits: {
    max_export_mib: number;
    max_import_mib: number;
    public_sites_enabled: boolean;
    public_links_enabled: boolean;
  };
  pdf_available: boolean;
}

export interface ImportTarget {
  people: Record<string, string>;
  fingerprint: string;
  space_key: string;
}

/** What an administrator gives to connect to a Confluence Cloud site (spec 125). */
export interface SiteRequest {
  address: string;
  cloud_id: string;
  email: string;
  token: string;
  /** 0 asks for the usual pace. */
  calls_per_minute: number;
  allow_hosts: boolean;
}

/** A connection to a site. It never holds the token. */
export interface SiteConnection {
  id: string;
  account: string;
  host: string;
  scopes: string[];
}

export interface SiteSpace {
  id: string;
  key: string;
  name: string;
  type: string;
}

/** A read of a site that can still go on, as the list of them names it (spec 125). */
export interface SiteImportItem {
  id: string;
  name: string;
  state: string;
}

export interface ImportRun {
  id: string;
  kind: string;
  state: string;
  filename: string;
  /** Where the content comes from: an upload, or a read of a site (spec 125). */
  source?: 'upload' | 'site';
  /** The space the import made, once it made one. */
  space_id: string | null;
  touched: string[] | null;
  report: {
    pages: number;
    files: number;
    comments: number;
    versions: number;
    tree: { title: string; depth: number }[];
    warnings: string[];
    people?: { id: string; name: string; email: string; matched?: string }[];
    signer?: string;
    reason?: string;
    /** How far a long import is, in pages (spec 119). */
    done?: number;
    total?: number;
    /** What an import from Confluence adds: counts, and the accounts until the run starts. */
    confluence?: ConfluenceReport;
  };
}

/** One account of a Confluence backup, with what it touches (spec 119, D17). */
export interface ConfluenceAccount {
  account: string;
  user_key?: string;
  username?: string;
  aaid?: string;
  pages: number;
  comments: number;
  restrictions: number;
  mentions: number;
  mapped: boolean;
  named: boolean;
}

/**
 * A group of a Confluence backup that restricts a page or holds access to the space. The group
 * here with the same name is only offered; nothing goes to it until an administrator confirms it
 * (spec 119, D35).
 */
export interface ConfluenceGroup {
  /** The name of the group in small letters, which a confirmation names. */
  key: string;
  name: string;
  restrictions: number;
  grants: number;
  suggested?: { id: string; name: string };
  confirmed: boolean;
}

export interface ConfluenceReport {
  space: { key: string; name: string };
  /** The people step; it is gone from a run that has started. */
  accounts?: ConfluenceAccount[];
  /** The groups of the people step; gone from a run that has started, like the accounts. */
  groups?: ConfluenceGroup[];
  people: {
    accounts: number;
    mapped: number;
    named: number;
    unmatched: number;
    more: number;
    groups: number;
    groups_confirmed: number;
    groups_more: number;
  };
  closed_pages: number;
  /** The Jira sites the macros name, by server id, with how many macros each has. */
  jira_sites: Record<string, number>;
  macros: Record<string, number>;
  plugins: Record<string, number>;
  folders: number;
  databases: number;
}

/** What an administrator has chosen so far for an import from Confluence. */
export interface ConfluenceMapping {
  space_key: string;
  accounts?: Record<string, string>;
  names?: Record<string, string>;
  jira_sites?: Record<string, string>;
  /** The group here that holds each confirmed group of the backup, by its name in small letters. */
  groups?: Record<string, string>;
  /** Of a space read from a site: bring older versions of files too. */
  older_file_versions?: boolean;
}

export interface PublicLink {
  id: string;
  page_id: string;
  page_title: string;
  version: number;
  /** Only in the answer that makes the link: the address is kept as a hash. */
  path?: string;
  created_by: string;
}

export interface PublicSite {
  id: string;
  space_id: string;
  name: string;
  address: string;
  language: string;
  accent: string;
  show_names: boolean;
  search_engines: boolean;
  update_mode: string;
  live_build: number;
}

export interface SiteChoice {
  id: string;
  parent_id: string | null;
  title: string;
  chosen: boolean;
  blocked: boolean;
}

export interface SiteReport {
  added: string[];
  changed: string[];
  removed: string[];
  left_out: string[];
  dead_links: string[];
  no_alt: string[];
  metadata: string[];
  /** Pages that seem to hold a secret; a report from before it was checked has none. */
  secrets?: string[];
  stopped?: string;
}

export interface SiteBuild {
  number: number;
  state: string;
  report: SiteReport;
}

export const NIL_ID = '00000000-0000-0000-0000-000000000000';
export const GLOBAL_PERMISSIONS = [
  'use_product',
  'create_space',
  'view_profiles',
  'create_personal_space',
  'invite_people',
  'administrator',
  'system_administrator',
];
