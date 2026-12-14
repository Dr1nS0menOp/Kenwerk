// SPDX-License-Identifier: Apache-2.0
// The Rules tab (PLT-110 to PLT-116): the rules in a table that sorts by every column, with the row
// of filters above it, a switch that turns a rule on or off at once, and a menu of copy, export and
// delete. In the list of a space the rules of the instance that act there are shown too, and only read.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Space } from '../../api';
import { Explain } from '../../components/explain';
import { IconMore } from '../../components/icons';
import { BOTH_WAYS, nextSort, sortStateOf, useListAddress } from '../../components/list-address';
import { Menu, MenuItem } from '../../components/menu';
import { Notice } from '../../components/notice';
import { SortHeading } from '../../components/sort-heading';
import { Switch } from '../../components/switch';
import { TableBox, TableEmpty } from '../../components/table-box';
import { ToolRow } from '../../components/tool-row';
import { Avatar, ConfirmDialog, ErrorNote, Loading, RelativeTime, SpaceBadge } from '../../components/ui';
import { Link } from '../../router';
import { ruleListPath, type Rule } from '../rule-definition';
import { SwitchOnDialog } from '../switch-on';
import {
  needsConfirmingFirst,
  RULE_PARAMS,
  RULE_SORT_DEFAULT,
  rulesQuery,
  switchState,
} from './automation-model';
import { whereSpaceId, type Where } from './automation-where';
import { useRuleListFilters } from './filters';
import { saveRulesFile } from './rule-files';
import { TabHead } from './tab-head';

const COLUMNS = 9;
const MORE_SIZE = 18;

/** Where a rule acts: the space's badge and name, or for a rule of the instance every space or the chosen ones (PLT-112). */
function PlaceCell({ rule, spaces }: { rule: Rule; spaces: Map<string, string> }) {
  const { t } = useTranslation();
  if (rule.space && rule.space_id) {
    return (
      <span className="place">
        <SpaceBadge space={{ ...rule.space, id: rule.space_id }} size="small" />
        <span>{rule.space.name}</span>
      </span>
    );
  }
  const chosen = rule.definition.spaces ?? [];
  if (chosen.length === 0) {
    return (
      <span className="place">
        <span>{rule.read_only ? t('automation.place_instance_row') : t('automation.everySpace')}</span>
      </span>
    );
  }
  return (
    <ul className="chip-list">
      {chosen.map((id) => (
        <li key={id} className="chip">
          {spaces.get(id) ?? t('automation.aSpace')}
        </li>
      ))}
    </ul>
  );
}

function WhySwitchIsOff({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const state = switchState(rule);
  if (!state.reason) return null;
  const words = {
    problems: t('automation.reason_problems', { count: state.count ?? 0 }),
    held: t('automation.reason_held'),
    paused: t('automation.reason_paused'),
    read_only: t('automation.reason_read_only'),
  }[state.reason];
  return <span className="muted switch-reason">{words}</span>;
}

function RuleRow({ rule, where, spaces }: { rule: Rule; where: Where; spaces: Map<string, string> }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const spaceId = whereSpaceId(where);
  const [asking, setAsking] = useState(false);
  // A rule with a dangerous step is switched on in a dialog that asks for a try first (PLT-178).
  const [switching, setSwitching] = useState(false);
  const refresh = () => client.invalidateQueries({ queryKey: ['rules', spaceId] });
  const state = switchState(rule);
  // The account is sent as it is, so a switch never hands a rule to whoever pressed it.
  const toggle = useMutation({
    mutationFn: () =>
      api.put(`/rules/${rule.id}`, {
        name: rule.name,
        enabled: !state.on,
        definition: rule.definition,
        account_id: rule.account_id,
      }),
    onSettled: refresh,
  });
  const copy = useMutation({
    mutationFn: () =>
      api.post(ruleListPath(spaceId), {
        name: t('rules2.copyName', { name: rule.name }),
        enabled: false,
        definition: rule.definition,
      }),
    onSettled: refresh,
  });
  const remove = useMutation({ mutationFn: () => api.del(`/rules/${rule.id}`), onSettled: refresh });
  const readOnly = rule.read_only;
  return (
    <tr className={readOnly ? 'is-read-only' : undefined}>
      <td className="rule-name">
        {readOnly ? <span>{rule.name}</span> : <Link href={`/rules/${rule.id}`}>{rule.name}</Link>}
        {rule.description && (
          <Explain label={t('automation.aboutRule', { name: rule.name })}>{rule.description}</Explain>
        )}
      </td>
      <td>{rule.labels.length > 0 && rule.labels.join(', ')}</td>
      <td>{t(`rules2.trigger_${rule.definition.trigger.kind.replace('.', '_')}`)}</td>
      <td>
        {rule.owner_name === '' ? (
          <span className="muted">{t('automation.ownerHidden')}</span>
        ) : (
          <span className="place">
            <Avatar name={rule.owner_name} size="small" />
            <span>{rule.owner_name}</span>
          </span>
        )}
      </td>
      <td>
        <PlaceCell rule={rule} spaces={spaces} />
      </td>
      <td>
        <RelativeTime value={rule.updated_at} />
      </td>
      <td>{rule.last_run_at ? <RelativeTime value={rule.last_run_at} /> : t('rules2.never')}</td>
      <td className="switch-cell">
        <Switch
          checked={state.on}
          disabled={!state.enabled || toggle.isPending}
          onChange={() => (needsConfirmingFirst(rule) ? setSwitching(true) : toggle.mutate())}
        >
          <span className="visually-hidden">{t('automation.turnOnOff', { name: rule.name })}</span>
        </Switch>
        <WhySwitchIsOff rule={rule} />
        <ErrorNote error={toggle.error} />
        {switching && (
          <SwitchOnDialog
            rule={rule}
            onClose={() => setSwitching(false)}
            onDone={() => {
              setSwitching(false);
              void refresh();
            }}
          />
        )}
      </td>
      <td className="row-actions">
        {!readOnly && (
          <Menu
            label={t('automation.moreOf', { name: rule.name })}
            trigger={<IconMore size={MORE_SIZE} />}
            floating
          >
            <MenuItem onClick={() => copy.mutate()}>{t('rules2.copy')}</MenuItem>
            <MenuItem onClick={() => saveRulesFile([rule], rule.name)}>{t('rules2.export')}</MenuItem>
            <MenuItem onClick={() => setAsking(true)}>{t('common.delete')}</MenuItem>
          </Menu>
        )}
        <ErrorNote error={copy.error ?? remove.error} />
        {asking && (
          <ConfirmDialog
            title={t('common.delete')}
            message={t('rules2.deleteConfirm', { name: rule.name })}
            confirmLabel={t('common.delete')}
            onConfirm={() => remove.mutate()}
            onClose={() => setAsking(false)}
          />
        )}
      </td>
    </tr>
  );
}

/** The names of the spaces of the instance, for the chips of a rule that acts in chosen spaces. */
function useSpaceNames(where: Where): Map<string, string> {
  const spaces = useQuery({
    queryKey: ['admin-spaces'],
    queryFn: () => api.get<{ spaces: Space[] }>('/admin/spaces'),
    enabled: where.kind === 'admin',
  });
  return new Map((spaces.data?.spaces ?? []).map((space) => [space.id, space.name]));
}

export function RulesTab({ where }: { where: Where }) {
  const { t } = useTranslation();
  const { params, set } = useListAddress();
  const spaceId = whereSpaceId(where);
  const query = rulesQuery(params);
  const q = useQuery({
    queryKey: ['rules', spaceId, query],
    queryFn: () =>
      api.get<{ rules: Rule[]; truncated: boolean }>(`${ruleListPath(spaceId)}${query ? `?${query}` : ''}`),
    placeholderData: (previous) => previous,
  });
  const rules = q.data?.rules ?? [];
  const filters = useRuleListFilters(where, [...new Set(rules.flatMap((rule) => rule.labels))].sort());
  const spaces = useSpaceNames(where);
  const sort = params.get('sort') ?? '';
  const heading = (column: string, label: string) => (
    <SortHeading
      label={label}
      state={sortStateOf(sort, column, RULE_SORT_DEFAULT, BOTH_WAYS)}
      onSort={() => set('sort', nextSort(sort, column, RULE_SORT_DEFAULT, BOTH_WAYS))}
    />
  );
  const narrowed = RULE_PARAMS.some((key) => key !== 'sort' && params.get(key));
  return (
    <>
      <TabHead title={t('automation.tab_rules')} />
      <ToolRow
        label={t('automation.findRules')}
        search={{ label: t('automation.searchRules'), placeholder: t('automation.searchRules') }}
        filters={filters}
        sortParam="sort"
      />
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {q.data?.truncated && <Notice kind="info">{t('automation.rulesCut', { count: rules.length })}</Notice>}
      {q.data && (
        <TableBox>
          <table className="airy rules-table">
            <caption className="visually-hidden">{t('automation.rulesCaption')}</caption>
            <thead>
              <tr>
                {heading('name', t('common.name'))}
                {heading('labels', t('automation.labels'))}
                {heading('trigger', t('rules2.trigger'))}
                {heading('owner', t('rules2.owner'))}
                {heading('place', t('automation.place'))}
                {heading('changed', t('automation.changed'))}
                {heading('last_run', t('rules2.lastRun'))}
                {heading('on', t('automation.switch'))}
                <th scope="col">
                  <span className="visually-hidden">{t('common.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rules.length === 0 && (
                <TableEmpty columns={COLUMNS}>
                  {narrowed ? t('automation.noRuleFits') : t('automation.noRulesYet')}
                </TableEmpty>
              )}
              {rules.map((rule) => (
                <RuleRow key={rule.id} rule={rule} where={where} spaces={spaces} />
              ))}
            </tbody>
          </table>
        </TableBox>
      )}
    </>
  );
}
