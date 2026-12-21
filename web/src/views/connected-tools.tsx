// SPDX-License-Identifier: Apache-2.0
// Connected tools, a screen below Security (spec 127, NC1): the Nextcloud of this instance, whether
// the person linked their account to it, and Link, Link again and Unlink. Linking goes through
// Nextcloud's own sign-in in this browser; Kenwerk keeps the tokens sealed and never shows them.
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useDates } from '../dates';
import { replaceAddress, useLocation } from '../router';
import { AccountSectionHead } from '../components/account-frame';
import { TableBox, TableEmpty } from '../components/table-box';
import { ConfirmButton, ErrorNote } from '../components/ui';
import { Notice } from '../components/notice';

interface MyAccount {
  remote_user: string;
  linked_at: string;
  last_used_at: string | null;
  needs_relink: boolean;
}

export interface MyTool {
  connection_id: string;
  name: string;
  address: string;
  may_link: boolean;
  account: MyAccount | null;
}

const MY_TOOLS_KEY = ['my-tools'];
const TOOL_COLUMNS = 4;

function hostOf(address: string): string {
  try {
    return new URL(address).host;
  } catch {
    return address;
  }
}

/**
 * The account column: who the person is in Nextcloud, or that there is no link. The server lists
 * the tool to a person it no longer lets link only while they have an account, so they can unlink.
 */
function AccountCell({ tool }: { tool: MyTool }) {
  const { t } = useTranslation();
  const dates = useDates();
  if (!tool.account) return <span className="muted">{t('connectedTools.notLinked')}</span>;
  return (
    <span className="two-lines">
      <span>{t('connectedTools.linkedAs', { user: tool.account.remote_user })}</span>
      <span className="muted">
        {tool.may_link
          ? t('connectedTools.linkedAt', { moment: dates.moment(tool.account.linked_at) })
          : t('connectedTools.notOpen')}
      </span>
    </span>
  );
}

/** Link, Link again and Unlink, as far as the person may. */
function ToolActions({ tool, onLink, onUnlink }: { tool: MyTool; onLink: () => void; onUnlink: () => void }) {
  const { t } = useTranslation();
  if (!tool.account) {
    return (
      <button type="button" className="primary" onClick={onLink}>
        {t('connectedTools.link')}
      </button>
    );
  }
  return (
    <span className="row">
      {tool.may_link && (
        <button type="button" className="ghost" onClick={onLink}>
          {t('connectedTools.linkAgain')}
        </button>
      )}
      <ConfirmButton
        label={t('connectedTools.unlink')}
        message={t('connectedTools.unlinkConfirm', { name: tool.name })}
        className="ghost"
        onConfirm={onUnlink}
      />
    </span>
  );
}

/**
 * What came back from Nextcloud's sign-in, which ends on this screen's address. The return itself
 * stores nothing: the person finishes the link from their own session (spec 127, D54).
 */
function LinkReturn() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const location = useLocation();
  const link = location.searchParams.get('link');
  // The address says what came of it, so a reload does not offer to finish a link again.
  const confirm = useMutation({
    mutationFn: () => api.post('/me/tools/nextcloud/confirm'),
    onSuccess: () => replaceAddress(`${location.pathname}?link=done`),
    onError: () => replaceAddress(`${location.pathname}?link=failed`),
    onSettled: () => client.invalidateQueries({ queryKey: MY_TOOLS_KEY }),
  });
  if (link === 'done') return <Notice kind="info">{t('connectedTools.linkDone')}</Notice>;
  if (link === 'failed') return <Notice kind="error">{t('connectedTools.linkFailed')}</Notice>;
  if (link !== 'confirm') return null;
  return (
    <Notice
      kind="info"
      actions={
        <button
          type="button"
          className="primary"
          disabled={confirm.isPending}
          onClick={() => confirm.mutate()}
        >
          {t('connectedTools.linkFinish')}
        </button>
      }
    >
      {t('connectedTools.linkConfirm')}
    </Notice>
  );
}

export function ConnectedToolsView() {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const q = useQuery({ queryKey: MY_TOOLS_KEY, queryFn: () => api.get<{ tools: MyTool[] }>('/me/tools') });
  const link = useMutation({
    mutationFn: () => api.post<{ redirect: string }>('/me/tools/nextcloud/link'),
    onSuccess: (answer) => window.location.assign(answer.redirect),
  });
  const unlink = useMutation({
    mutationFn: () => api.del('/me/tools/nextcloud'),
    onSettled: () => client.invalidateQueries({ queryKey: MY_TOOLS_KEY }),
  });
  const tools = q.data?.tools ?? [];
  const relink = tools.find((tool) => tool.may_link && tool.account?.needs_relink);
  return (
    <AccountSectionHead id="tools">
      <section className="account-part">
        <LinkReturn />
        {relink && (
          <Notice kind="warning" title={t('connectedTools.needsRelinkTitle')}>
            {t('connectedTools.needsRelink', { name: relink.name })}
          </Notice>
        )}
        <p className="muted">{t('connectedTools.help')}</p>
        <ErrorNote error={q.error ?? link.error ?? unlink.error} />
        <TableBox>
          <table className="airy">
            <thead>
              <tr>
                <th>{t('connectedTools.tool')}</th>
                <th>{t('connectedTools.account')}</th>
                <th>{t('admin.lastUsed')}</th>
                <th>
                  <span className="visually-hidden">{t('common.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {q.data && tools.length === 0 && (
                <TableEmpty columns={TOOL_COLUMNS}>{t('connectedTools.none')}</TableEmpty>
              )}
              {tools.map((tool) => (
                <tr key={tool.connection_id}>
                  <td>
                    <span className="two-lines">
                      <span>{tool.name}</span>
                      <span className="muted">{hostOf(tool.address)}</span>
                    </span>
                  </td>
                  <td>
                    <AccountCell tool={tool} />
                  </td>
                  <td>
                    {tool.account?.last_used_at
                      ? dates.moment(tool.account.last_used_at)
                      : t('connectedApps.neverUsed')}
                  </td>
                  <td>
                    <ToolActions tool={tool} onLink={() => link.mutate()} onUnlink={() => unlink.mutate()} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
        <p className="muted">{t('connectedTools.removeThere')}</p>
      </section>
    </AccountSectionHead>
  );
}
