// SPDX-License-Identifier: Apache-2.0
// Everything can leave and come in (spec 014): the export dialog, the steps of an
// import, and the rules for administrators.
import { pagePath } from '../addresses';
import { useEffect, useMemo, useRef, useState, type ChangeEvent, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  api,
  ApiError,
  type ExportOptions,
  type ExportPolicy,
  type ExportRun,
  type ImportRun,
  type ImportTarget,
  type PublicLink,
  type Space,
  type TreeNode,
  type UploadWatch,
} from '../api';
import { Dialog, ErrorNote, Field, FilePicker, Loading, formatSize } from '../components/ui';
import { offeredNames, useCapabilities } from '../capabilities';
import { ExperimentalOff } from '../components/experimental-off';
import { Link } from '../router';
import { TableBox } from '../components/table-box';
import { Notice } from '../components/notice';
import { changesSince, differs, SaveReset } from '../components/save-reset';
import { pageTitle } from '../page-name';
import { uploadFailureKind } from '../upload-failure';
import { ConfluenceChoices } from './confluence-choices';
import { SiteImport, SiteWrite } from './confluence-site';

const POLL_MS = 1500;
const ENDED = ['done', 'failed', 'expired'];
const IMPORT_ENDED = ['ready', 'done', 'failed', 'undone'];

type Scope = 'page' | 'branch' | 'chosen' | 'space';

/** What each format can hold, so only that is offered (G1). */
const FORMAT_OPTIONS: Record<string, (keyof ExportOptions)[]> = {
  pdf: ['comments', 'restricted'],
  docx: ['comments', 'restricted'],
  odt: ['comments', 'restricted'],
  html: ['comments', 'versions', 'attachments', 'restricted'],
  markdown: ['restricted'],
  text: ['attachments', 'restricted'],
};

function descendantsOf(nodes: TreeNode[], id: string): string[] {
  const below = nodes.filter((n) => n.parent_id === id);
  return below.flatMap((n) => [n.id, ...descendantsOf(nodes, n.id)]);
}

function ParentBox({
  node,
  nodes,
  chosen,
  onChange,
}: {
  node: TreeNode;
  nodes: TreeNode[];
  chosen: Set<string>;
  onChange: (ids: string[], on: boolean) => void;
}) {
  const { t } = useTranslation();
  const ref = useRef<HTMLInputElement>(null);
  const below = useMemo(() => descendantsOf(nodes, node.id), [nodes, node.id]);
  const some = below.some((id) => chosen.has(id));
  const all = below.every((id) => chosen.has(id));
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = below.length > 0 && some && !(all && chosen.has(node.id));
  }, [below.length, some, all, chosen, node.id]);
  return (
    <label className="check">
      <input
        ref={ref}
        type="checkbox"
        checked={chosen.has(node.id)}
        onChange={(e) => onChange([node.id, ...below], e.target.checked)}
      />{' '}
      {pageTitle(t, node.title)}
    </label>
  );
}

/** A nested list of native checkboxes: a tree item may not hold other controls. */
function ChooseList({
  nodes,
  shown,
  parent,
  chosen,
  onChange,
}: {
  nodes: TreeNode[];
  shown: TreeNode[];
  parent: string | null;
  chosen: Set<string>;
  onChange: (ids: string[], on: boolean) => void;
}) {
  const level = shown.filter(
    (n) => n.parent_id === parent || (parent === null && !shown.some((p) => p.id === n.parent_id)),
  );
  if (level.length === 0) return null;
  return (
    <ul className="choose-list">
      {level.map((node) => (
        <li key={node.id}>
          <ParentBox node={node} nodes={nodes} chosen={chosen} onChange={onChange} />
          <ChooseList nodes={nodes} shown={shown} parent={node.id} chosen={chosen} onChange={onChange} />
        </li>
      ))}
    </ul>
  );
}

function ChoosePages({
  spaceId,
  chosen,
  onChange,
}: {
  spaceId: string;
  chosen: Set<string>;
  onChange: (next: Set<string>) => void;
}) {
  const { t } = useTranslation();
  const [filter, setFilter] = useState('');
  const tree = useQuery({
    queryKey: ['tree', spaceId],
    queryFn: () => api.get<{ pages: TreeNode[] }>(`/spaces/${spaceId}/tree`),
  });
  const nodes = useMemo(() => tree.data?.pages ?? [], [tree.data]);
  const shown = filter ? nodes.filter((n) => n.title.toLowerCase().includes(filter.toLowerCase())) : nodes;
  const toggle = (ids: string[], on: boolean) => {
    const next = new Set(chosen);
    ids.forEach((id) => (on ? next.add(id) : next.delete(id)));
    onChange(next);
  };
  return (
    <fieldset className="choices">
      <legend>{t('exchange.choosePages')}</legend>
      <Field label={t('exchange.filter')}>
        <input type="search" value={filter} onChange={(e) => setFilter(e.target.value)} />
      </Field>
      <div className="row">
        <button type="button" className="quiet" onClick={() => onChange(new Set(nodes.map((n) => n.id)))}>
          {t('exchange.selectAll')}
        </button>
        <button type="button" className="quiet" onClick={() => onChange(new Set())}>
          {t('exchange.selectNone')}
        </button>
      </div>
      <ChooseList nodes={nodes} shown={shown} parent={null} chosen={chosen} onChange={toggle} />
      <p role="status" className="muted">
        {t('exchange.chosenCount', { count: chosen.size })}
      </p>
    </fieldset>
  );
}

function RunResult({ run }: { run: ExportRun }) {
  const { t } = useTranslation();
  const { report } = run;
  return (
    <div>
      {run.state === 'done' && (
        <>
          <p role="status" className="note">
            {t('exchange.ready', { name: run.filename, size: formatSize(run.size) })}
          </p>
          <p>
            <a className="button primary" href={`/api/v1/exports/${run.id}/file`}>
              {t('exchange.download')}
            </a>
          </p>
          <p className="muted">{t('exchange.dayLimit')}</p>
        </>
      )}
      {run.state === 'failed' && (
        <p role="alert" className="note note-error">
          {report.explanation || t('exchange.failed')}
        </p>
      )}
      {run.state === 'expired' && (
        <p role="status" className="note">
          {t('exchange.expired')}
        </p>
      )}
      {report.skipped > 0 && <p className="muted">{t('exchange.skipped', { count: report.skipped })}</p>}
      {report.restricted > 0 && (
        <p className="muted">{t('exchange.restrictedLeft', { count: report.restricted })}</p>
      )}
      {(report.drafts?.length ?? 0) > 0 && (
        <p className="muted">{t('exchange.draftsLeft', { names: report.drafts?.join(', ') })}</p>
      )}
      {(report.failed?.length ?? 0) > 0 && (
        <p className="muted">{t('exchange.pagesFailed', { names: report.failed?.join(', ') })}</p>
      )}
    </div>
  );
}

function useRun(id: string | null) {
  return useQuery({
    queryKey: ['export', id],
    queryFn: () => api.poll<ExportRun>(`/exports/${id}`),
    enabled: !!id,
    refetchInterval: (q) => (ENDED.includes(q.state.data?.state ?? '') ? false : POLL_MS),
  });
}

function RunProgress({ id }: { id: string }) {
  const { t } = useTranslation();
  const run = useRun(id);
  if (run.error) return <ErrorNote error={run.error} />;
  if (!run.data || !ENDED.includes(run.data.state)) {
    return (
      <div>
        <progress aria-label={t('exchange.working')} />
        <p role="status">{t('exchange.working')}</p>
        <p className="muted">{t('exchange.mayClose')}</p>
      </div>
    );
  }
  return <RunResult run={run.data} />;
}

const NO_OPTIONS: ExportOptions = {
  comments: false,
  versions: false,
  attachments: false,
  restricted: false,
  paper: 'A4',
  orientation: 'portrait',
  contents: true,
};

/** One dialog for every export: format, then what, then the options that fit (G1). */
export function ExportDialog({
  spaceId,
  page,
  startFormat = '',
  onClose,
}: {
  spaceId: string;
  page?: { id: string };
  /** The format chosen in the sub-menu of More (PAG-148); the dialog can still change it. */
  startFormat?: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const formats = useQuery({
    queryKey: ['export-formats'],
    queryFn: () => api.get<{ formats: string[] }>('/export-formats'),
  });
  // A format whose helper is off or does not answer is not offered (ARC-071).
  const offered = offeredNames(
    (formats.data?.formats ?? []).filter((f) => f !== 'bundle'),
    useCapabilities(),
  );
  const [format, setFormat] = useState(startFormat);
  const [scope, setScope] = useState<Scope>(page ? 'page' : 'space');
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const [options, setOptions] = useState(NO_OPTIONS);
  const [runId, setRunId] = useState<string | null>(null);
  const picked = offered.includes(format) ? format : (offered[0] ?? '');
  const start = useMutation({
    mutationFn: () => {
      const body: Record<string, unknown> = { space_id: spaceId, format: picked, options };
      if (scope === 'page' && page) body.page_ids = [page.id];
      if (scope === 'branch' && page) body.root_id = page.id;
      if (scope === 'chosen') body.page_ids = [...chosen];
      return api.post<ExportRun>('/exports', body);
    },
    onSuccess: (run) => setRunId(run.id),
  });
  const nothing = scope === 'chosen' && chosen.size === 0;
  const flags = FORMAT_OPTIONS[picked] ?? [];
  const setFlag = (key: keyof ExportOptions) => (e: ChangeEvent<HTMLInputElement>) =>
    setOptions({ ...options, [key]: e.target.checked });
  if (runId) {
    return (
      <Dialog title={t('exchange.export')} onClose={onClose}>
        <RunProgress id={runId} />
        <div className="dialog-actions">
          <button type="button" className="quiet" onClick={onClose}>
            {t('common.close')}
          </button>
        </div>
      </Dialog>
    );
  }
  return (
    <Dialog title={t('exchange.export')} onClose={onClose} wide>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          start.mutate();
        }}
      >
        <ErrorNote error={formats.error ?? start.error} />
        <Field label={t('exchange.format')}>
          <select value={picked} onChange={(e) => setFormat(e.target.value)}>
            {offered.map((f) => (
              <option key={f} value={f}>
                {t(`exchange.format_${f}`)}
              </option>
            ))}
          </select>
        </Field>
        <fieldset className="choices">
          <legend>{t('exchange.what')}</legend>
          {page && (
            <>
              <label className="check">
                <input
                  type="radio"
                  name="scope"
                  checked={scope === 'page'}
                  onChange={() => setScope('page')}
                />{' '}
                {t('exchange.scopePage')}
              </label>
              <label className="check">
                <input
                  type="radio"
                  name="scope"
                  checked={scope === 'branch'}
                  onChange={() => setScope('branch')}
                />{' '}
                {t('exchange.scopeBranch')}
              </label>
            </>
          )}
          {!page && (
            <label className="check">
              <input
                type="radio"
                name="scope"
                checked={scope === 'space'}
                onChange={() => setScope('space')}
              />{' '}
              {t('exchange.scopeSpace')}
            </label>
          )}
          <label className="check">
            <input
              type="radio"
              name="scope"
              checked={scope === 'chosen'}
              onChange={() => setScope('chosen')}
            />{' '}
            {t('exchange.scopeChosen')}
          </label>
        </fieldset>
        {scope === 'chosen' && <ChoosePages spaceId={spaceId} chosen={chosen} onChange={setChosen} />}
        {flags.length > 0 && (
          <fieldset className="choices">
            <legend>{t('exchange.options')}</legend>
            {flags.map((flag) => (
              <label key={flag} className="check">
                <input type="checkbox" checked={!!options[flag]} onChange={setFlag(flag)} />{' '}
                {t(`exchange.option_${flag}`)}
              </label>
            ))}
          </fieldset>
        )}
        {picked === 'pdf' && (
          <fieldset className="choices">
            <legend>{t('exchange.paper')}</legend>
            <Field label={t('exchange.paperSize')}>
              <select
                value={options.paper}
                onChange={(e) => setOptions({ ...options, paper: e.target.value })}
              >
                <option value="A4">{t('exchange.paperA4')}</option>
                <option value="Letter">{t('exchange.paperLetter')}</option>
              </select>
            </Field>
            <Field label={t('exchange.orientation')}>
              <select
                value={options.orientation}
                onChange={(e) => setOptions({ ...options, orientation: e.target.value })}
              >
                <option value="portrait">{t('exchange.portrait')}</option>
                <option value="landscape">{t('exchange.landscape')}</option>
              </select>
            </Field>
            <label className="check">
              <input type="checkbox" checked={options.contents} onChange={setFlag('contents')} />{' '}
              {t('exchange.contents')}
            </label>
          </fieldset>
        )}
        {nothing && <p className="muted">{t('exchange.chooseFirst')}</p>}
        <div className="dialog-actions">
          <button type="button" className="quiet" onClick={onClose}>
            {t('common.cancel')}
          </button>
          <button type="submit" className="primary" disabled={nothing || !picked || start.isPending}>
            {t('exchange.exportButton')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Where the notification of a finished export leads. */
export function ExportView({ id }: { id: string }) {
  const { t } = useTranslation();
  return (
    <main id="main" className="plain reading">
      <h1>{t('exchange.export')}</h1>
      <RunProgress id={id} />
    </main>
  );
}

function ReportTree({ run }: { run: ImportRun }) {
  const { t } = useTranslation();
  const { report } = run;
  return (
    <>
      <p>
        {t('exchange.reportCounts', {
          pages: t('exchange.countPages', { count: report.pages }),
          files: t('exchange.countFiles', { count: report.files }),
          comments: t('exchange.countComments', { count: report.comments }),
          versions: t('exchange.countVersions', { count: report.versions }),
        })}
      </p>
      {report.tree.length > 0 && (
        <ul className="choose-list">
          {report.tree.map((line, i) => (
            <li key={`${i}-${line.title}`} className={`report-depth-${Math.min(line.depth, 4)}`}>
              {line.title}
            </li>
          ))}
        </ul>
      )}
      {report.warnings.length > 0 && (
        <>
          <h3>{t('exchange.warnings')}</h3>
          <ul>
            {report.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}

function PeopleTable({ run, onDone }: { run: ImportRun; onDone: () => void }) {
  const { t } = useTranslation();
  const [choice, setChoice] = useState<ImportTarget>({ people: {}, fingerprint: '', space_key: '' });
  const save = useMutation({
    mutationFn: () => api.put<ImportRun>(`/imports/${run.id}/mapping`, choice),
    onSuccess: onDone,
  });
  const people = run.report.people ?? [];
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <ErrorNote error={save.error} />
      <p className="muted">{t('exchange.signer', { fingerprint: run.report.signer })}</p>
      <Field label={t('exchange.fingerprint')} help={t('exchange.fingerprintHelp')}>
        <input
          value={choice.fingerprint}
          onChange={(e) => setChoice({ ...choice, fingerprint: e.target.value })}
        />
      </Field>
      <Field label={t('exchange.spaceKey')} help={t('exchange.spaceKeyHelp')}>
        <input
          value={choice.space_key}
          onChange={(e) => setChoice({ ...choice, space_key: e.target.value })}
        />
      </Field>
      {people.length > 0 && (
        <TableBox>
          <table>
            <caption>{t('exchange.people')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('common.name')}</th>
                <th scope="col">{t('exchange.matchedTo')}</th>
              </tr>
            </thead>
            <tbody>
              {people.map((p) => (
                <tr key={p.id}>
                  <th scope="row">
                    {p.name} <span className="muted">{p.email}</span>
                  </th>
                  <td>{p.matched ? t('exchange.matched') : t('exchange.becomesYou')}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      )}
      <button type="submit" className="quiet">
        {t('common.save')}
      </button>
    </form>
  );
}

function useImport(id: string | null) {
  return useQuery({
    queryKey: ['import', id],
    queryFn: () => api.poll<ImportRun>(`/imports/${id}`),
    enabled: !!id,
    refetchInterval: (q) => (IMPORT_ENDED.includes(q.state.data?.state ?? '') ? false : POLL_MS),
  });
}

/** One run of an import: the report, then the run, then Undo. */
function ImportSteps({ id, spaceId, siteEmail }: { id: string; spaceId?: string; siteEmail?: string }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const q = useImport(id);
  const refresh = async () => {
    await client.invalidateQueries({ queryKey: ['import', id] });
    if (spaceId) await client.invalidateQueries({ queryKey: ['tree', spaceId] });
  };
  const run = useMutation({ mutationFn: () => api.post(`/imports/${id}/run`), onSuccess: refresh });
  const undo = useMutation({
    mutationFn: (rest: boolean) => api.post(`/imports/${id}/undo`, { rest }),
    onSuccess: refresh,
  });
  const data = q.data;
  const state = data?.state;
  useEffect(() => {
    if (spaceId && (state === 'done' || state === 'failed' || state === 'undone')) {
      void client.invalidateQueries({ queryKey: ['tree', spaceId] });
    }
  }, [state, spaceId, client]);
  if (q.error) return <ErrorNote error={q.error} />;
  if (!data || !IMPORT_ENDED.includes(data.state)) {
    const total = data?.report.total ?? 0;
    const done = data?.report.done ?? 0;
    if ((data?.state === 'running' || data?.source === 'site') && total > 0) {
      return (
        <div>
          <progress aria-label={t('exchange.importing')} value={done} max={total} />
          <p role="status">{t('exchange.importProgress', { done, total })}</p>
        </div>
      );
    }
    return (
      <div>
        <progress aria-label={t('exchange.reading')} />
        <p role="status">{data?.state === 'running' ? t('exchange.importing') : t('exchange.reading')}</p>
      </div>
    );
  }
  const touched = data.touched ?? [];
  const confluence = data.kind === 'confluence';
  // An import from Confluence that failed goes on where it stopped; one that made no space yet
  // may still change its key (spec 119, D8).
  // A space read from a site needs its token again to be written (spec 125, D50). One whose read
  // failed has no report and cannot go on.
  const fromSite = data.source === 'site';
  const mayGoOn = confluence && data.state === 'failed' && (!fromSite || !!data.report.confluence);
  const mayChooseKey = confluence && (data.state === 'ready' || (mayGoOn && !data.space_id));
  return (
    <div>
      <ErrorNote error={run.error ?? undo.error} />
      {data.state === 'failed' && (
        <p role="alert" className="note note-error">
          {data.report.reason || t('exchange.importFailed')}
        </p>
      )}
      {data.state === 'done' && (
        <p role="status" className="note">
          {t('exchange.importDone')}
        </p>
      )}
      {data.state === 'undone' && (
        <p role="status" className="note">
          {t('exchange.undone')}
        </p>
      )}
      {data.report.confluence && (
        <p>
          {t('exchange.confluenceSpace', {
            key: data.report.confluence.space.key,
            name: data.report.confluence.space.name,
          })}
        </p>
      )}
      <ReportTree run={data} />
      {data.kind === 'bundle' && data.state === 'ready' && <PeopleTable run={data} onDone={refresh} />}
      {mayChooseKey && <ConfluenceChoices run={data} onDone={refresh} />}
      {fromSite && (data.state === 'ready' || mayGoOn) && (
        <SiteWrite
          importId={id}
          goesOn={mayGoOn}
          mayChooseVersions={!data.space_id}
          firstEmail={siteEmail}
          onStarted={refresh}
        />
      )}
      {!fromSite && (data.state === 'ready' || mayGoOn) && (
        <p>
          <button type="button" className="primary" disabled={run.isPending} onClick={() => run.mutate()}>
            {mayGoOn ? t('exchange.goOn') : t('exchange.runImport')}
          </button>
        </p>
      )}
      {(data.state === 'done' || data.state === 'failed') &&
        data.kind !== 'bundle' &&
        !confluence &&
        touched.length === 0 && (
          <p>
            <button type="button" onClick={() => undo.mutate(false)}>
              {t('exchange.undo')}
            </button>
          </p>
        )}
      {touched.length > 0 && data.state === 'done' && (
        <>
          <p>{t('exchange.touched', { names: touched.join(', ') })}</p>
          <button type="button" onClick={() => undo.mutate(true)}>
            {t('exchange.undoRest')}
          </button>
        </>
      )}
    </div>
  );
}

const MIB = 1024 * 1024;

/** The largest upload an import takes, in MiB, so a file over it is refused before it is sent. */
function useImportLimit() {
  return useQuery({
    queryKey: ['import-limit'],
    queryFn: () => api.get<{ max_import_mib: number }>('/import-limit'),
  });
}

/** The failure of an upload in Kenwerk's words: what the browser or a proxy said is never shown as it is. */
function uploadFailure(error: unknown, limitMiB: number | undefined, t: TFunction): unknown {
  switch (uploadFailureKind(error)) {
    case 'too-large':
      return new Error(
        limitMiB === undefined
          ? t('exchange.refusedForSizeUnknown')
          : t('exchange.refusedForSize', { limit: formatSize(limitMiB * MIB) }),
      );
    case 'lost':
      return new Error(t('exchange.uploadLost'));
    case 'other':
      return error;
  }
}

/**
 * Picks a file for an import and uploads it with its progress. A file over the limit is refused
 * at once with both sizes, and an upload the connection loses says so: never a silent nothing
 * (spec 119, behaviour 7).
 */
function ImportUpload({
  label,
  accept,
  start,
}: {
  label: string;
  accept: string;
  start: (file: File, watch: UploadWatch) => Promise<void>;
}) {
  const { t } = useTranslation();
  const limit = useImportLimit();
  const [share, setShare] = useState(0);
  const [tooLarge, setTooLarge] = useState('');
  const upload = useMutation({
    mutationFn: (file: File) => start(file, { onProgress: setShare }),
    onSettled: () => setShare(0),
  });
  const pick = async (file: File) => {
    // The limit is read afresh at each pick: one that has not loaded yet, or that an
    // administrator changed since, must never let a file through unchecked or refuse it wrongly.
    const known = (await limit.refetch()).data ?? limit.data;
    const max = known?.max_import_mib;
    if (max !== undefined && file.size > max * MIB) {
      setTooLarge(t('exchange.overLimit', { size: formatSize(file.size), limit: formatSize(max * MIB) }));
      return;
    }
    setTooLarge('');
    upload.mutate(file);
  };
  const failure = uploadFailure(upload.error, limit.data?.max_import_mib, t);
  return (
    <>
      {upload.isPending ? (
        <div>
          <progress aria-label={t('exchange.uploading')} value={share} max={1} />
          <p role="status">{t('exchange.uploadingShare', { percent: Math.round(share * 100) })}</p>
        </div>
      ) : (
        <FilePicker label={label} accept={accept} onPick={(file) => void pick(file)} />
      )}
      {tooLarge && <Notice kind="error">{tooLarge}</Notice>}
      <ErrorNote error={failure ?? limit.error} />
    </>
  );
}

/** Space settings, Import: every kind of file, and every import starts with a report. */
export function ImportSection({ space }: { space: Space }) {
  const { t } = useTranslation();
  const [id, setId] = useState<string | null>(null);
  const start = async (file: File, watch: UploadWatch) => {
    const r = await api.upload<{ import_id: string }>(
      `/spaces/${space.id}/imports?report=1&filename=${encodeURIComponent(file.name)}`,
      file,
      watch,
    );
    setId(r.import_id);
  };
  return (
    <section className="action-section">
      <ImportUpload label={t('space.import')} accept=".md,.markdown,.docx,.html,.htm,.zip" start={start} />
      {id && <ImportSteps id={id} spaceId={space.id} />}
    </section>
  );
}

function PolicyRow({
  rule,
  onChange,
}: {
  rule: ExportPolicy['rules'][number];
  onChange: (next: ExportPolicy['rules'][number]) => void;
}) {
  const { t } = useTranslation();
  return (
    <tr>
      <th scope="row">{t(`exchange.format_${rule.format}`)}</th>
      <td>
        <input
          type="checkbox"
          aria-label={t('exchange.formatOn', { format: t(`exchange.format_${rule.format}`) })}
          checked={rule.enabled}
          onChange={(e) => onChange({ ...rule, enabled: e.target.checked })}
        />
      </td>
    </tr>
  );
}

/**
 * Administration, Import a space (ADM-075): a space backup from Confluence (spec 119), and the
 * fingerprint of this instance and the upload of a bundle from another, while the experimental
 * part of bundles is on.
 */
export function ImportSpaceTab() {
  const capabilities = useCapabilities();
  return (
    <>
      <ConfluenceImport />
      <SiteConfluenceImport />
      {capabilities.bundles ? <BundleImport /> : <ExperimentalOff />}
    </>
  );
}

/** A space backup from Confluence, which an administrator imports also with bundles off (spec 119). */
function ConfluenceImport() {
  const { t } = useTranslation();
  const [id, setId] = useState<string | null>(null);
  const start = async (file: File, watch: UploadWatch) => {
    const r = await api.upload<{ id: string }>(
      `/admin/confluence-imports?filename=${encodeURIComponent(file.name)}`,
      file,
      watch,
    );
    setId(r.id);
  };
  return (
    <section className="settings-unit">
      <h2>{t('exchange.fromConfluence')}</h2>
      <p className="muted">{t('exchange.fromConfluenceHelp')}</p>
      <ImportUpload label={t('exchange.chooseConfluence')} accept=".zip" start={start} />
      {id && <ImportSteps id={id} />}
    </section>
  );
}

/** The scoped token of a site: read from the site, reported, and written in a later release. */
function SiteConfluenceImport() {
  return <SiteImport steps={(id, email) => <ImportSteps id={id} siteEmail={email} />} />;
}

function BundleImport() {
  const { t } = useTranslation();
  const key = useQuery({
    queryKey: ['bundle-key'],
    queryFn: () => api.get<{ fingerprint: string }>('/admin/bundles/key'),
  });
  const [bundle, setBundle] = useState<string | null>(null);
  const start = async (file: File, watch: UploadWatch) => {
    const r = await api.upload<{ id: string }>(
      `/admin/bundles?filename=${encodeURIComponent(file.name)}`,
      file,
      watch,
    );
    setBundle(r.id);
  };
  return (
    <section className="settings-unit">
      <h2>{t('exchange.bundles')}</h2>
      <p className="muted">{t('exchange.ownFingerprint', { fingerprint: key.data?.fingerprint ?? '' })}</p>
      <ErrorNote error={key.error} />
      <ImportUpload label={t('exchange.importBundle')} accept=".zip" start={start} />
      {bundle && <ImportSteps id={bundle} />}
    </section>
  );
}

/** Administration, Export and publishing: which formats, what sizes, and the two public switches. */
export function ExportTab() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const q = useQuery({
    queryKey: ['export-policy'],
    queryFn: () => api.get<ExportPolicy>('/admin/export-policy'),
  });
  const links = useQuery({
    queryKey: ['public-links'],
    queryFn: () => api.get<{ links: PublicLink[] }>('/admin/public-links'),
  });
  const [changes, setChanges] = useState<Partial<ExportPolicy>>({});
  const save = useMutation({
    mutationFn: ({ rules, limits }: ExportPolicy) => api.put('/admin/export-policy', { rules, limits }),
    onSuccess: async (_, sent) => {
      await client.invalidateQueries({ queryKey: ['export-policy'] });
      setChanges((now) => changesSince(now, sent));
    },
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const stored = q.data;
  const form: ExportPolicy = { ...stored, ...changes };
  const set = (change: Partial<ExportPolicy>) => setChanges((now) => ({ ...now, ...change }));
  const limits = form.limits;
  const setLimits = (next: Partial<ExportPolicy['limits']>) => set({ limits: { ...limits, ...next } });
  return (
    <>
      <section className="settings-unit">
        <h2>{t('exchange.formats')}</h2>
        {!form.pdf_available && (
          <Notice kind="warning" title={t('exchange.noHelperTitle')}>
            {t('exchange.noHelper')}
          </Notice>
        )}
        <form
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            save.mutate(form);
          }}
        >
          <ErrorNote error={save.error} />
          <TableBox>
            <table>
              <thead>
                <tr>
                  <th scope="col">{t('exchange.format')}</th>
                  <th scope="col">{t('exchange.formatEnabled')}</th>
                </tr>
              </thead>
              <tbody>
                {form.rules.map((rule) => (
                  <PolicyRow
                    key={rule.format}
                    rule={rule}
                    onChange={(next) =>
                      set({ rules: form.rules.map((r) => (r.format === next.format ? next : r)) })
                    }
                  />
                ))}
              </tbody>
            </table>
          </TableBox>
          <Field label={t('exchange.maxExport')}>
            <input
              type="number"
              min={1}
              value={limits.max_export_mib}
              onChange={(e) => setLimits({ max_export_mib: Number(e.target.value) })}
            />
          </Field>
          <Field label={t('exchange.maxImport')}>
            <input
              type="number"
              min={1}
              value={limits.max_import_mib}
              onChange={(e) => setLimits({ max_import_mib: Number(e.target.value) })}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={limits.public_sites_enabled}
              onChange={(e) => setLimits({ public_sites_enabled: e.target.checked })}
            />{' '}
            {t('exchange.sitesOn')} <span className="muted">{t('experimental.label')}</span>
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={limits.public_links_enabled}
              onChange={(e) => setLimits({ public_links_enabled: e.target.checked })}
            />{' '}
            {t('exchange.linksOn')}
          </label>
          <SaveReset
            changed={differs(
              { rules: stored.rules, limits: stored.limits },
              { rules: form.rules, limits: form.limits },
            )}
            busy={save.isPending}
            onReset={() => setChanges({})}
          />
        </form>
      </section>
      <section className="settings-unit">
        <h2>{t('exchange.publicLinks')}</h2>
        {(links.data?.links.length ?? 0) === 0 && <p className="muted">{t('exchange.noPublicLinks')}</p>}
        <ul>
          {links.data?.links.map((l) => (
            <li key={l.id}>
              <Link href={pagePath(l.page_id)}>{pageTitle(t, l.page_title)}</Link>{' '}
              <span className="muted">{t('exchange.madeBy', { name: l.created_by })}</span>
            </li>
          ))}
        </ul>
      </section>
    </>
  );
}

function CopyText({ text }: { text: string }) {
  const { t } = useTranslation();
  const [message, setMessage] = useState('');
  const copy = () => {
    navigator.clipboard.writeText(text).then(
      () => setMessage(t('editor.copied')),
      () => setMessage(t('editor.copyFailed')),
    );
  };
  return (
    <>
      <button type="button" className="ghost" onClick={copy}>
        {t('editor.copy')}
      </button>
      <span role="status" className="muted">
        {message}
      </span>
    </>
  );
}

/** More, Public link: one page for the world, under an address nobody can guess. */
export function PublicLinkDialog({ page, onClose }: { page: { id: string }; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const key = ['public-link', page.id];
  const link = useQuery({
    queryKey: key,
    queryFn: () => api.get<PublicLink>(`/pages/${page.id}/public-link`),
    retry: false,
  });
  const refresh = async () => {
    await client.invalidateQueries({ queryKey: key });
    await client.invalidateQueries({ queryKey: ['public-state', page.id] });
  };
  const make = useMutation({
    mutationFn: () => api.put<PublicLink>(`/pages/${page.id}/public-link`),
    onSuccess: refresh,
  });
  const withdraw = useMutation({
    mutationFn: () => api.del(`/pages/${page.id}/public-link`),
    onSuccess: () => {
      make.reset();
      return refresh();
    },
  });
  // A link that was withdrawn is not found any more, and the query keeps the answer from before.
  const isGone = link.error instanceof ApiError && link.error.status === 404;
  const live = isGone ? undefined : link.data;
  // Only the answer that makes a link holds its address: it is kept as a hash, so it is shown once.
  const madePath = make.data?.page_id === page.id ? make.data.path : undefined;
  return (
    <Dialog title={t('exchange.publicLink')} onClose={onClose}>
      <ErrorNote error={make.error ?? withdraw.error} />
      {live ? (
        <>
          {madePath ? (
            <>
              <p>{t('exchange.linkVersion', { version: live.version })}</p>
              <div className="row">
                <code>{madePath}</code>
                <CopyText text={madePath} />
              </div>
              <p className="muted">{t('exchange.linkShownOnce')}</p>
              <p className="muted">{t('exchange.linkHostHelp')}</p>
            </>
          ) : (
            <>
              <p>{t('exchange.linkVersionPublic', { version: live.version })}</p>
              <p className="muted">{t('exchange.linkAddressGone')}</p>
            </>
          )}
          <p className="muted">{t('exchange.linkHelp')}</p>
          <div className="dialog-actions">
            {!madePath && (
              <button type="button" onClick={() => make.mutate()}>
                {t('exchange.makeNewLink')}
              </button>
            )}
            <button type="button" className="danger" onClick={() => withdraw.mutate()}>
              {t('exchange.withdraw')}
            </button>
          </div>
        </>
      ) : (
        <>
          <p>{t('exchange.linkIntro')}</p>
          <div className="dialog-actions">
            <button type="button" className="primary" onClick={() => make.mutate()}>
              {t('exchange.makeLink')}
            </button>
          </div>
        </>
      )}
    </Dialog>
  );
}

/** Space settings, Export: the dialog, and a bundle of everything. */
export function ExportSection({ space }: { space: Space }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [bundle, setBundle] = useState<string | null>(null);
  const capabilities = useCapabilities();
  const start = useMutation({
    mutationFn: () => api.post<ExportRun>(`/spaces/${space.id}/bundles`),
    onSuccess: (run) => setBundle(run.id),
  });
  return (
    <section className="action-section">
      <ErrorNote error={start.error} />
      <div className="row">
        {space.can?.['space.export'] && (
          <button type="button" className="primary" onClick={() => setOpen(true)}>
            {t('exchange.exportButton')}
          </button>
        )}
        {capabilities.bundles && space.can?.['space.bundle'] && space.can?.['space.export'] && (
          <button type="button" onClick={() => start.mutate()}>
            {t('exchange.exportBundle')}
          </button>
        )}
      </div>
      {bundle && <RunProgress id={bundle} />}
      {open && <ExportDialog spaceId={space.id} onClose={() => setOpen(false)} />}
    </section>
  );
}

/** A page the world can read says so, to everyone who writes on it (EXC-043). */
export function PublicMark({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const state = useQuery({
    queryKey: ['public-state', pageId],
    queryFn: () => api.get<{ public: boolean }>(`/pages/${pageId}/public-state`),
  });
  if (!state.data?.public) return null;
  return <span className="lozenge">{t('exchange.publicMark')}</span>;
}

/** The look of a space on paper. */
export function PDFDesignSection({ space }: { space: Space }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['pdf-design', space.id],
    queryFn: () => api.get<PDFDesignForm>(`/spaces/${space.id}/pdf-design`),
  });
  const [form, setForm] = useState<PDFDesignForm | null>(null);
  useEffect(() => {
    if (q.data) setForm(q.data);
  }, [q.data]);
  const save = useMutation({ mutationFn: () => api.put(`/spaces/${space.id}/pdf-design`, form) });
  if (!form) return null;
  return (
    <section>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          save.mutate();
        }}
      >
        <ErrorNote error={save.error} />
        <Field label={t('exchange.coverTitle')}>
          <input
            value={form.cover_title}
            onChange={(e) => setForm({ ...form, cover_title: e.target.value })}
          />
        </Field>
        <Field label={t('exchange.coverSubtitle')}>
          <input
            value={form.cover_subtitle}
            onChange={(e) => setForm({ ...form, cover_subtitle: e.target.value })}
          />
        </Field>
        <Field label={t('exchange.header')} help={t('exchange.marginHelp')}>
          <input value={form.header} onChange={(e) => setForm({ ...form, header: e.target.value })} />
        </Field>
        <Field label={t('exchange.footer')} help={t('exchange.marginHelp')}>
          <input value={form.footer} onChange={(e) => setForm({ ...form, footer: e.target.value })} />
        </Field>
        <button type="submit">{t('common.save')}</button>
      </form>
    </section>
  );
}

interface PDFDesignForm {
  cover_title: string;
  cover_subtitle: string;
  logo_id: string | null;
  header: string;
  footer: string;
}
