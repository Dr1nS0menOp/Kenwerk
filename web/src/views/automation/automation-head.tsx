// SPDX-License-Identifier: Apache-2.0
// What the Automation screen puts at the end of its title row (PLT-105, PLT-106): Create rule with
// its other way in behind an arrow, and More with Import and Export all rules. In the settings of a
// space an administrator also finds the way to the rules of the instance there (PLT-116). A file is
// imported by the server in one go, so a file with a rule that cannot be added adds none.
import { useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Me } from '../../api';
import { SectionActions } from '../../components/settings-section';
import { Menu, MenuItem, MenuLink } from '../../components/menu';
import { Link } from '../../router';
import { SplitButton } from '../../components/split-button';
import { ErrorNote } from '../../components/ui';
import { ruleListPath, type Rule } from '../rule-definition';
import { tabAddress } from './automation-model';
import { whereBase, whereSpaceId, type Where } from './automation-where';
import { parseRulesFile, RulesFileError, saveRulesFile } from './rule-files';
import { useStartRule } from './start-rule';

const INSTANCE_AUTOMATION = '/admin/automation';

/** Imports a file of rules in one request: every rule is added, each switched off, or none is. */
function useImportRules(spaceId: string | null) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const load = useMutation({
    mutationFn: async (file: File) => {
      const rules = parseRulesFile(await file.text());
      await api.post(`${ruleListPath(spaceId)}/import`, { rules });
    },
    onSettled: () => client.invalidateQueries({ queryKey: ['rules', spaceId] }),
  });
  const error =
    load.error instanceof RulesFileError
      ? new Error(t(`automation.import_${load.error.reason}`))
      : load.error;
  return { load: load.mutate, error };
}

/** Exports the rules the person may export: not those of the instance a space only reads. */
function useExportAll(spaceId: string | null) {
  return useMutation({
    mutationFn: async () => {
      const { rules } = await api.get<{ rules: Rule[] }>(ruleListPath(spaceId));
      saveRulesFile(
        rules.filter((rule) => !rule.read_only),
        'rules',
      );
    },
  });
}

function useIsAdministrator(): boolean {
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  return me.data?.global_permissions.includes('administrator') ?? false;
}

export function AutomationHead({ where }: { where: Where }) {
  const { t } = useTranslation();
  const spaceId = whereSpaceId(where);
  const { start, error: startError } = useStartRule(where);
  const { load, error: importError } = useImportRules(spaceId);
  const exportAll = useExportAll(spaceId);
  const isAdministrator = useIsAdministrator();
  const picker = useRef<HTMLInputElement>(null);
  return (
    <>
      <SectionActions>
        {where.kind === 'space' && isAdministrator && (
          <Link href={INSTANCE_AUTOMATION}>{t('automation.instanceAutomation')}</Link>
        )}
        <SplitButton
          label={t('automation.create')}
          onClick={() => start()}
          menuLabel={t('automation.createMenu')}
        >
          <MenuItem onClick={() => start()}>{t('rules2.fromEmpty')}</MenuItem>
          <MenuLink href={tabAddress(whereBase(where), 'templates')}>{t('automation.fromTemplate')}</MenuLink>
        </SplitButton>
        <Menu label={t('automation.more')} className="button" trigger={t('automation.more')}>
          <MenuItem onClick={() => picker.current?.click()}>{t('rules2.import')}</MenuItem>
          <MenuItem onClick={() => exportAll.mutate()}>{t('automation.exportAll')}</MenuItem>
        </Menu>
      </SectionActions>
      <input
        ref={picker}
        type="file"
        accept="application/json"
        className="visually-hidden"
        tabIndex={-1}
        aria-label={t('rules2.import')}
        onChange={(e) => {
          const file = e.target.files?.[0];
          if (file) load(file);
          e.target.value = '';
        }}
      />
      <ErrorNote error={startError ?? importError ?? exportAll.error} />
    </>
  );
}
