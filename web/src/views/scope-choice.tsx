// SPDX-License-Identifier: Apache-2.0
// What a new token may do (spec 129, section 7): a few classic scopes to tick, or a matrix of
// resources by actions. Both list what GET /scopes offers; the server still decides.
import { useTranslation } from 'react-i18next';
import { TableBox } from '../components/table-box';
import {
  SCOPE_GROUPS,
  resourceKey,
  scopeGroup,
  tickEveryRead,
  tickScope,
  type ScopeCatalogue,
  type ScopeInfo,
} from './tokens-model';
import { useScopeText } from './scope-words';

interface ChoiceProps {
  /** The scopes of this style on offer to this person. */
  offered: ScopeInfo[];
  /** The catalogue's resources, whose family places a row in its group. */
  resources: ScopeCatalogue['resources'];
  held: string[];
  onChange: (next: string[]) => void;
  /** A token limited to some spaces never reaches Administration. */
  noAdmin: boolean;
}

const unavailable = (scope: ScopeInfo, noAdmin: boolean) =>
  noAdmin && scope.classes.includes('administration');

/** The classic scopes as checkboxes, in their four headed groups. */
export function ClassicScopes({ offered, resources, held, onChange, noAdmin }: ChoiceProps) {
  const { t } = useTranslation();
  const scopeText = useScopeText();
  return (
    <>
      {SCOPE_GROUPS.map((group) => {
        const scopes = offered.filter((s) => scopeGroup(s, resources) === group);
        if (scopes.length === 0) return null;
        return (
          <fieldset key={group} className="matrix">
            <legend>{t(`tokens.group_${group}`)}</legend>
            {group === 'admin' && noAdmin && <p className="muted">{t('tokens.noAdminWithSpaces')}</p>}
            {scopes.map((scope) => (
              <label key={scope.name}>
                <input
                  type="checkbox"
                  checked={held.includes(scope.name)}
                  disabled={unavailable(scope, noAdmin)}
                  onChange={(e) =>
                    onChange(
                      e.target.checked ? [...held, scope.name] : held.filter((name) => name !== scope.name),
                    )
                  }
                />
                {scopeText(scope.name)}
              </label>
            ))}
          </fieldset>
        );
      })}
    </>
  );
}

/** One resource: its name and words, then a box for each action it has. */
function ResourceRow({
  resource,
  actions,
  ...choice
}: ChoiceProps & { resource: string; actions: string[] }) {
  const { t } = useTranslation();
  const name = t(`${resourceKey(resource)}.name`, { defaultValue: resource });
  return (
    <tr>
      <th scope="row">
        <span className="two-lines">
          <span>{name}</span>
          <span className="muted">{t(`${resourceKey(resource)}.about`, { defaultValue: '' })}</span>
        </span>
      </th>
      {actions.map((action) => {
        const scope = choice.offered.find((s) => s.resource === resource && s.action === action);
        return (
          <td key={action}>
            {scope && (
              <input
                type="checkbox"
                aria-label={t('tokens.cell', {
                  resource: name,
                  action: t(`scopeActions.${action}`).toLocaleLowerCase(),
                })}
                checked={choice.held.includes(scope.name)}
                disabled={unavailable(scope, choice.noAdmin)}
                onChange={(e) =>
                  choice.onChange(tickScope(choice.held, scope, e.target.checked, choice.offered))
                }
              />
            )}
          </td>
        );
      })}
    </tr>
  );
}

/** The resources of one group, in the catalogue's order. */
function resourcesOf({ offered, resources }: ChoiceProps, group: string): string[] {
  const inGroup = offered.filter((s) => scopeGroup(s, resources) === group);
  return [...new Set(inGroup.flatMap((s) => s.resource ?? []))];
}

/** The granular scopes as one table: a row per resource, a column per action (spec 129, D13). */
export function ScopeMatrix({ actions, ...choice }: ChoiceProps & { actions: string[] }) {
  const { t } = useTranslation();
  const available = choice.offered.filter((s) => !unavailable(s, choice.noAdmin));
  return (
    <>
      <button
        type="button"
        className="quiet"
        onClick={() => choice.onChange(tickEveryRead(choice.held, available))}
      >
        {t('tokens.everyRead')}
      </button>
      <TableBox>
        <table className="scope-table">
          <caption className="visually-hidden">{t('tokens.matrix')}</caption>
          <thead>
            <tr>
              <th>{t('tokens.kind')}</th>
              {actions.map((action) => (
                <th key={action}>{t(`scopeActions.${action}`)}</th>
              ))}
            </tr>
          </thead>
          {SCOPE_GROUPS.map((group) => {
            const rows = resourcesOf(choice, group);
            if (rows.length === 0) return null;
            return (
              <tbody key={group}>
                <tr className="scope-group">
                  <th colSpan={actions.length + 1} scope="rowgroup">
                    {t(`tokens.group_${group}`)}
                    {group === 'admin' && choice.noAdmin && (
                      <span className="muted"> {t('tokens.noAdminWithSpaces')}</span>
                    )}
                  </th>
                </tr>
                {rows.map((resource) => (
                  <ResourceRow key={resource} resource={resource} actions={actions} {...choice} />
                ))}
              </tbody>
            );
          })}
        </table>
      </TableBox>
    </>
  );
}
