// SPDX-License-Identifier: Apache-2.0
// Putting pages under a workflow (spec 116, DOC-140, DOC-400, DOC-410): for the whole space in
// its settings, and for a page or a branch from the page's menu. Every change is previewed first:
// the server runs it and rolls it back, so the counts are the change's own, and readers who will
// stop seeing a page are named before anyone applies it.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Landing, type PageDetail, type Space, type Workflow } from '../api';
import { Notice } from './notice';
import { Dialog, ErrorNote, Field, Loading } from './ui';

/** The kinds of item a workflow governs, in the order the settings offer them. */
const GOVERNED_KINDS = ['page', 'post', 'database'] as const;
type GovernedKind = (typeof GOVERNED_KINDS)[number];

/** A change to the space workflow: set the chosen one, or turn it off. */
type SpaceChange = 'set' | 'off';

/** The workflows a space can put pages under now. */
function useActiveWorkflows(spaceId: string) {
  const q = useQuery({
    queryKey: ['workflows', spaceId],
    queryFn: () => api.get<{ workflows: Workflow[] }>(`/spaces/${spaceId}/workflows`),
  });
  return { ...q, active: (q.data?.workflows ?? []).filter((w) => !w.archived) };
}

/** What a change would do, said before it is applied. */
export function LandingNotice({ landing }: { landing: Landing }) {
  const { t } = useTranslation();
  const lines = [
    landing.approved > 0 && t('assign.approved', { count: landing.approved }),
    landing.kept > 0 && t('assign.kept', { count: landing.kept }),
    landing.start > 0 && t('assign.start', { count: landing.start }),
    landing.leaving > 0 && t('assign.leaving', { count: landing.leaving }),
    landing.revealed > 0 && t('assign.revealed', { count: landing.revealed }),
    landing.unchanged > 0 && t('assign.unchanged', { count: landing.unchanged }),
    landing.replaced_workflows.length > 0 &&
      t('assign.replaced', { count: landing.replaced_workflows.length }),
  ].filter((line): line is string => typeof line === 'string');
  const hides = landing.start > 0 || landing.revealed > 0;
  const body = (
    <>
      <p>{t('assign.pages', { count: landing.pages })}</p>
      {lines.length > 0 && (
        <ul>
          {lines.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      )}
    </>
  );
  return hides ? (
    <Notice kind="warning" title={t('assign.readersChange')}>
      {body}
    </Notice>
  ) : (
    <Notice kind="info">{body}</Notice>
  );
}

/** The workflow of the whole space, in its settings (DOC-400, DOC-401, DOC-421). */
export function SpaceAssignment({ space }: { space: Space }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const workflows = useActiveWorkflows(space.id);
  const current = workflows.active.find((w) => w.space_workflow);
  const [chosen, setChosen] = useState<string | null>(null);
  // Until the person changes them, the kinds are those of the assignment today.
  const [changedKinds, setKinds] = useState<GovernedKind[] | null>(null);
  const [landing, setLanding] = useState<Landing | null>(null);
  const workflowId = chosen ?? current?.id ?? '';
  const kinds = changedKinds ?? GOVERNED_KINDS.filter((k) => current?.space_kinds?.includes(k) ?? true);
  // Turning the space workflow off names no workflow and no kinds; a change keeps the labels
  // that exempt pages, which only the API sets (DOC-402).
  const bodyFor = (change: SpaceChange) =>
    change === 'off'
      ? { workflow_id: null, kinds: [] }
      : { workflow_id: workflowId, kinds, exempt_labels: current?.exempt_labels ?? [] };
  const preview = useMutation({
    mutationFn: (change: SpaceChange) =>
      api.put<Landing>(`/spaces/${space.id}/workflow`, { ...bodyFor(change), preview: true }),
    onSuccess: setLanding,
  });
  const apply = useMutation({
    mutationFn: (change: SpaceChange) => api.put<Landing>(`/spaces/${space.id}/workflow`, bodyFor(change)),
    onSuccess: async () => {
      setLanding(null);
      setChosen(null);
      setKinds(null);
      await client.invalidateQueries({ queryKey: ['workflows', space.id] });
    },
  });
  if (workflows.isPending) return <Loading />;
  const turningOff = landing !== null && preview.variables === 'off';
  const toggle = (kind: GovernedKind, on: boolean) => {
    setLanding(null);
    setKinds(on ? [...kinds, kind] : kinds.filter((k) => k !== kind));
  };
  return (
    <section>
      <h3>{t('assign.spaceTitle')}</h3>
      <p className="muted">
        {current ? t('assign.spaceCurrent', { name: current.name }) : t('assign.spaceNone')}
      </p>
      {workflows.active.length > 0 && (
        <>
          <Field label={t('assign.chooseWorkflow')}>
            <select
              value={workflowId}
              onChange={(e) => {
                setLanding(null);
                setChosen(e.target.value);
              }}
            >
              <option value="" disabled>
                {t('assign.choose')}
              </option>
              {workflows.active.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <fieldset>
            <legend>{t('assign.kinds')}</legend>
            {GOVERNED_KINDS.map((kind) => (
              <label key={kind} className="check">
                <input
                  type="checkbox"
                  checked={kinds.includes(kind)}
                  onChange={(e) => toggle(kind, e.target.checked)}
                />{' '}
                {t(`assign.kind_${kind}`)}
              </label>
            ))}
          </fieldset>
        </>
      )}
      <ErrorNote error={workflows.error ?? preview.error ?? apply.error} />
      {landing && <LandingNotice landing={landing} />}
      <div className="dialog-actions">
        {current && (
          <button
            type="button"
            className="quiet"
            disabled={preview.isPending}
            onClick={() => preview.mutate('off')}
          >
            {t('assign.spaceOff')}
          </button>
        )}
        {landing ? (
          <button
            type="button"
            className="primary"
            disabled={apply.isPending}
            onClick={() => apply.mutate(turningOff ? 'off' : 'set')}
          >
            {turningOff ? t('assign.applyOff') : t('assign.apply')}
          </button>
        ) : (
          <button
            type="button"
            className="primary"
            disabled={preview.isPending || workflowId === '' || kinds.length === 0}
            onClick={() => preview.mutate('set')}
          >
            {t('assign.preview')}
          </button>
        )}
      </div>
    </section>
  );
}

/** The workflow of a page or of its branch, from the page's menu (DOC-410, DOC-411). */
export function PageWorkflowDialog({ page, onClose }: { page: PageDetail; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const workflows = useActiveWorkflows(page.space_id);
  const own = page.control && page.control.governed_by !== 'space' && page.control.governed_from === page.id;
  const [workflowId, setWorkflowId] = useState(own ? (page.control?.workflow_id ?? '') : '');
  const [branch, setBranch] = useState(page.control?.governed_by === 'branch');
  const [landing, setLanding] = useState<Landing | null>(null);
  const [removing, setRemoving] = useState(false);
  // The preview has already named the page workflows a branch replaces, so applying replaces them.
  const change = { workflow_id: removing ? null : workflowId, branch, replace_children: true };
  const preview = useMutation({
    mutationFn: () => api.put<Landing>(`/pages/${page.id}/workflow`, { ...change, preview: true }),
    onSuccess: setLanding,
  });
  const apply = useMutation({
    mutationFn: () => api.put<Landing>(`/pages/${page.id}/workflow`, change),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['page', page.id] });
      onClose();
    },
  });
  const reset = () => {
    setLanding(null);
    preview.reset();
  };
  const governedElsewhere = page.control && !own;
  return (
    <Dialog title={t('assign.pageTitle')} onClose={onClose}>
      {workflows.isPending && <Loading />}
      {governedElsewhere ? (
        <p>
          {page.control?.governed_by === 'space'
            ? t('assign.bySpace', { name: page.control.workflow_name })
            : t('assign.byBranch', {
                name: page.control?.workflow_name,
                page: page.control?.governed_from_title,
              })}
        </p>
      ) : (
        <>
          {workflows.active.length === 0 && !workflows.isPending && (
            <p className="muted">{t('assign.noWorkflows')}</p>
          )}
          {workflows.active.length > 0 && !removing && (
            <>
              <Field label={t('assign.chooseWorkflow')}>
                <select
                  value={workflowId}
                  onChange={(e) => {
                    reset();
                    setWorkflowId(e.target.value);
                  }}
                >
                  <option value="" disabled>
                    {t('assign.choose')}
                  </option>
                  {workflows.active.map((w) => (
                    <option key={w.id} value={w.id}>
                      {w.name}
                    </option>
                  ))}
                </select>
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={branch}
                  onChange={(e) => {
                    reset();
                    setBranch(e.target.checked);
                  }}
                />{' '}
                {t('assign.branch')}
              </label>
            </>
          )}
          {removing && <p>{t('assign.removeIntro')}</p>}
          <ErrorNote error={workflows.error ?? preview.error ?? apply.error} />
          {landing && <LandingNotice landing={landing} />}
          <div className="dialog-actions">
            <button type="button" className="quiet" onClick={onClose}>
              {t('common.cancel')}
            </button>
            {own && !removing && (
              <button
                type="button"
                className="quiet"
                onClick={() => {
                  reset();
                  setRemoving(true);
                }}
              >
                {t('assign.remove')}
              </button>
            )}
            {landing ? (
              <button
                type="button"
                className="primary"
                disabled={apply.isPending}
                onClick={() => apply.mutate()}
              >
                {removing ? t('assign.applyRemove') : t('assign.apply')}
              </button>
            ) : (
              <button
                type="button"
                className="primary"
                disabled={preview.isPending || (!removing && workflowId === '')}
                onClick={() => preview.mutate()}
              >
                {t('assign.preview')}
              </button>
            )}
          </div>
        </>
      )}
    </Dialog>
  );
}
