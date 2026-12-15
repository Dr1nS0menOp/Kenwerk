// SPDX-License-Identifier: Apache-2.0
// What an administrator decides after the report of an import from Confluence: the key of the new
// space, who each account of the backup is here, and the address of each Jira site (spec 119).
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery } from '@tanstack/react-query';
import {
  api,
  type ConfluenceAccount,
  type ConfluenceGroup,
  type ConfluenceMapping,
  type ImportRun,
} from '../api';
import { ErrorNote, Field, Loading } from '../components/ui';
import { SubjectPicker } from '../components/picker';
import { TableBox } from '../components/table-box';

/** How many accounts the table shows before an administrator asks for all of them. */
const FIRST_ACCOUNTS = 50;

interface PickedPerson {
  id: string;
  /** Empty when the person was chosen in an earlier visit and the name is not known here. */
  name: string;
}

interface Choices {
  key: string;
  people: Record<string, PickedPerson>;
  names: Record<string, string>;
  sites: Record<string, string>;
  /** The group here that holds each group of the backup, by the name of the group in small letters. */
  groups: Record<string, string>;
}

function choicesOf(stored: ConfluenceMapping): Choices {
  const people: Record<string, PickedPerson> = {};
  for (const [account, id] of Object.entries(stored.accounts ?? {})) people[account] = { id, name: '' };
  return {
    key: stored.space_key,
    people,
    names: stored.names ?? {},
    sites: stored.jira_sites ?? {},
    groups: stored.groups ?? {},
  };
}

/** The name an account goes by in the table: its username, else its key, else its identifier. */
function accountLabel(a: ConfluenceAccount): string {
  return a.username || a.user_key || a.aaid || a.account;
}

function without<T>(from: Record<string, T>, key: string): Record<string, T> {
  const rest = { ...from };
  delete rest[key];
  return rest;
}

function AccountRow({
  account,
  choices,
  onChange,
}: {
  account: ConfluenceAccount;
  choices: Choices;
  onChange: (next: Choices) => void;
}) {
  const { t } = useTranslation();
  const label = accountLabel(account);
  const person = choices.people[account.account];
  return (
    <tr>
      <th scope="row">{label}</th>
      <td>{account.pages}</td>
      <td>{account.comments}</td>
      <td>{account.restrictions}</td>
      <td>
        {person ? (
          <div className="row">
            <span>{person.name || t('exchange.mappedPerson')}</span>
            <button
              type="button"
              className="ghost"
              onClick={() => onChange({ ...choices, people: without(choices.people, account.account) })}
            >
              {t('exchange.changePerson')}
            </button>
          </div>
        ) : (
          <SubjectPicker
            usersOnly
            label={t('exchange.pickPerson', { account: label })}
            onPick={(entry) =>
              onChange({
                ...choices,
                people: { ...choices.people, [account.account]: { id: entry.id, name: entry.name } },
                names: without(choices.names, account.account),
              })
            }
          />
        )}
      </td>
      <td>
        <input
          aria-label={t('exchange.displayNameOf', { account: label })}
          value={person ? '' : (choices.names[account.account] ?? '')}
          disabled={!!person}
          maxLength={100}
          onChange={(e) =>
            onChange({
              ...choices,
              names:
                e.target.value === ''
                  ? without(choices.names, account.account)
                  : { ...choices.names, [account.account]: e.target.value },
            })
          }
        />
      </td>
    </tr>
  );
}

function AccountTable({
  accounts,
  choices,
  onChange,
}: {
  accounts: ConfluenceAccount[];
  choices: Choices;
  onChange: (next: Choices) => void;
}) {
  const { t } = useTranslation();
  const [showAll, setShowAll] = useState(false);
  const shown = showAll ? accounts : accounts.slice(0, FIRST_ACCOUNTS);
  return (
    <>
      <TableBox>
        <table className="accounts">
          <caption className="visually-hidden">{t('exchange.accounts')}</caption>
          <thead>
            <tr>
              <th scope="col">{t('exchange.account')}</th>
              <th scope="col">{t('exchange.accountPages')}</th>
              <th scope="col">{t('exchange.accountComments')}</th>
              <th scope="col">{t('exchange.accountRestrictions')}</th>
              <th scope="col">{t('exchange.personHere')}</th>
              <th scope="col">{t('exchange.displayName')}</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((a) => (
              <AccountRow key={a.account} account={a} choices={choices} onChange={onChange} />
            ))}
          </tbody>
        </table>
      </TableBox>
      {!showAll && accounts.length > FIRST_ACCOUNTS && (
        <button type="button" className="quiet" onClick={() => setShowAll(true)}>
          {t('exchange.showAllAccounts', { count: accounts.length })}
        </button>
      )}
    </>
  );
}

function GroupRow({
  group,
  choices,
  onChange,
}: {
  group: ConfluenceGroup;
  choices: Choices;
  onChange: (next: Choices) => void;
}) {
  const { t } = useTranslation();
  const chosen = choices.groups[group.key];
  const offered = group.suggested;
  return (
    <tr>
      <th scope="row">{group.name}</th>
      <td>{group.restrictions}</td>
      <td>{group.grants}</td>
      <td>
        {offered && (!chosen || chosen === offered.id) ? (
          <label className="check">
            <input
              type="checkbox"
              checked={chosen === offered.id}
              onChange={(e) =>
                onChange({
                  ...choices,
                  groups: e.target.checked
                    ? { ...choices.groups, [group.key]: offered.id }
                    : without(choices.groups, group.key),
                })
              }
            />
            {t('exchange.useGroup', { name: offered.name })}
          </label>
        ) : chosen ? (
          <div className="row">
            <span>{t('exchange.groupChosenBefore')}</span>
            <button
              type="button"
              className="ghost"
              onClick={() => onChange({ ...choices, groups: without(choices.groups, group.key) })}
            >
              {t('exchange.changePerson')}
            </button>
          </div>
        ) : (
          <span className="muted">{t('exchange.noGroupHere')}</span>
        )}
      </td>
    </tr>
  );
}

function GroupTable({
  groups,
  more,
  choices,
  onChange,
}: {
  groups: ConfluenceGroup[];
  more: number;
  choices: Choices;
  onChange: (next: Choices) => void;
}) {
  const { t } = useTranslation();
  return (
    <fieldset>
      <legend>{t('exchange.groups')}</legend>
      <p className="muted">{t('exchange.groupsHelp')}</p>
      <TableBox>
        <table className="accounts">
          <caption className="visually-hidden">{t('exchange.groups')}</caption>
          <thead>
            <tr>
              <th scope="col">{t('exchange.group')}</th>
              <th scope="col">{t('exchange.accountRestrictions')}</th>
              <th scope="col">{t('exchange.groupAccess')}</th>
              <th scope="col">{t('exchange.groupHere')}</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <GroupRow key={g.key} group={g} choices={choices} onChange={onChange} />
            ))}
          </tbody>
        </table>
      </TableBox>
      {more > 0 && <p className="muted">{t('exchange.groupsMore', { count: more })}</p>}
    </fieldset>
  );
}

function JiraSites({
  counts,
  choices,
  onChange,
}: {
  counts: Record<string, number>;
  choices: Choices;
  onChange: (next: Choices) => void;
}) {
  const { t } = useTranslation();
  const servers = Object.keys(counts).sort();
  if (servers.length === 0) return null;
  return (
    <fieldset>
      <legend>{t('exchange.jiraSites')}</legend>
      <p className="muted">{t('exchange.jiraSitesHelp')}</p>
      {servers.map((server) => (
        <Field
          key={server}
          label={t('exchange.jiraSite', { server })}
          help={t('exchange.jiraSiteMacros', { count: counts[server] })}
        >
          <input
            type="url"
            value={choices.sites[server] ?? ''}
            onChange={(e) =>
              onChange({
                ...choices,
                sites:
                  e.target.value === ''
                    ? without(choices.sites, server)
                    : { ...choices.sites, [server]: e.target.value },
              })
            }
          />
        </Field>
      ))}
    </fieldset>
  );
}

function ChoicesForm({
  run,
  stored,
  onDone,
}: {
  run: ImportRun;
  stored: ConfluenceMapping;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const [choices, setChoices] = useState(() => choicesOf(stored));
  const saveChoices = () => {
    const accounts: Record<string, string> = {};
    for (const [account, person] of Object.entries(choices.people)) accounts[account] = person.id;
    return api.put<ImportRun>(`/imports/${run.id}/mapping`, {
      space_key: choices.key,
      accounts,
      names: choices.names,
      jira_sites: choices.sites,
      groups: choices.groups,
    });
  };
  const save = useMutation({ mutationFn: saveChoices, onSuccess: onDone });
  // The backup is read again with the saved choices, which takes about as long as the first reading.
  const recount = useMutation({
    mutationFn: async () => {
      await saveChoices();
      return api.post<ImportRun>(`/imports/${run.id}/recount`, {});
    },
    onSuccess: onDone,
  });
  const busy = save.isPending || recount.isPending;
  const report = run.report.confluence;
  const accounts = report?.accounts ?? [];
  const groups = report?.groups ?? [];
  const people = report?.people;
  // The counts of the choices come from the choices as they are now; the report counts the closed
  // pages with the choices it was made with.
  const mapped = Object.keys(choices.people).length;
  const named = Object.keys(choices.names).filter((account) => !(account in choices.people)).length;
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <ErrorNote error={save.error ?? recount.error} />
      <Field label={t('exchange.spaceKey')} help={t('exchange.spaceKeyHelp')}>
        <input value={choices.key} onChange={(e) => setChoices({ ...choices, key: e.target.value })} />
      </Field>
      <p className="muted">{t('exchange.confluencePeople')}</p>
      {people && people.accounts > 0 && (
        <p role="status">
          {t('exchange.peopleCounts', {
            accounts: people.accounts,
            mapped,
            named,
            unmatched: people.accounts - mapped - named,
          })}
          {report &&
            report.closed_pages > 0 &&
            ' ' + t('exchange.closedPages', { count: report.closed_pages })}
        </p>
      )}
      {accounts.length > 0 && <AccountTable accounts={accounts} choices={choices} onChange={setChoices} />}
      {groups.length > 0 && (
        <GroupTable groups={groups} more={people?.groups_more ?? 0} choices={choices} onChange={setChoices} />
      )}
      <JiraSites counts={report?.jira_sites ?? {}} choices={choices} onChange={setChoices} />
      <button type="submit" className="quiet" disabled={busy}>
        {t('common.save')}
      </button>{' '}
      <button type="button" className="quiet" disabled={busy} onClick={() => recount.mutate()}>
        {t('exchange.recount')}
      </button>
      <p className="muted">{t('exchange.recountHelp')}</p>
    </form>
  );
}

/** The choices of an import from Confluence, filled with what is stored for it so far (spec 119, D17). */
export function ConfluenceChoices({ run, onDone }: { run: ImportRun; onDone: () => void }) {
  const stored = useQuery({
    queryKey: ['import-mapping', run.id],
    queryFn: () => api.get<ConfluenceMapping>(`/imports/${run.id}/mapping`),
    // The form keeps what is typed in it, so it is filled once; a later visit asks again.
    staleTime: Infinity,
    gcTime: 0,
  });
  if (stored.error) return <ErrorNote error={stored.error} />;
  if (!stored.data) return <Loading />;
  return <ChoicesForm run={run} stored={stored.data} onDone={onDone} />;
}
