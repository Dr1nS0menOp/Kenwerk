// SPDX-License-Identifier: Apache-2.0
// The tabs of the Configuration page, one per process (spec 118, wave CS2b; CSL-602, CSL-603,
// CSL-605): the node that answers keeps the live list, and each other node and each worker shows
// what it reported when it started.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { TableBox } from '../components/table-box';
import { Tabs } from '../components/tabs';
import { Notice } from '../components/notice';
import { useDates } from '../dates';
import { tabWords, THIS_NODE, type ProcessConfig } from './configuration-processes';

const PANEL = 'configuration-panel';

/** The mark on a setting that must agree between the nodes and does not. */
export function DiffersMark() {
  const { t } = useTranslation();
  return <span className="lozenge">{t('installation.differsBetweenNodes')}</span>;
}

/** One tab per process: the node that answered first, then the others as the server lists them. */
export function ProcessTabs({
  others,
  current,
  onChange,
}: {
  others: readonly ProcessConfig[];
  current: string;
  onChange: (tab: string) => void;
}) {
  const { t } = useTranslation();
  const byId = new Map(others.map((p) => [p.id, p]));
  const name = (tab: string): string => {
    const process = byId.get(tab);
    if (!process) return t('installation.tabThisNode');
    const { key, number } = tabWords(process, others);
    return number === null ? t(`installation.tab_${key}`) : t(`installation.tab_${key}Numbered`, { number });
  };
  return (
    <Tabs
      label={t('installation.tabsLabel')}
      panel={PANEL}
      tabs={[THIS_NODE, ...others.map((p) => p.id)]}
      current={current}
      name={name}
      onChange={onChange}
    />
  );
}

/** The panel a tab opens, which the tab names. */
export function ProcessPanel({ tab, children }: { tab: string; children: ReactNode }) {
  return (
    <div id={PANEL} role="tabpanel" aria-labelledby={`${PANEL}-tab-${tab}`}>
      {children}
    </div>
  );
}

/** What a node or a worker reported when it started, with where each value came from. */
export function ReportedSettings({ process }: { process: ProcessConfig }) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <>
      <p className="muted">
        {t('installation.processFacts', {
          release: process.version,
          when: dates.moment(process.seen_at),
        })}
      </p>
      {!process.reported ? (
        <Notice kind="info">{t('installation.processUnreported')}</Notice>
      ) : (
        <TableBox>
          <table>
            <thead>
              <tr>
                <th>{t('running.colSetting')}</th>
                <th>{t('running.colValue')}</th>
                <th>{t('running.colSource')}</th>
              </tr>
            </thead>
            <tbody>
              {process.settings.map((s) => (
                <tr key={s.name}>
                  <th scope="row">
                    <code>{s.name}</code>
                  </th>
                  <td>
                    {s.value} {s.differs && <DiffersMark />}
                  </td>
                  <td>{s.source}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      )}
    </>
  );
}
