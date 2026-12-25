// SPDX-License-Identifier: Apache-2.0
// The spaces a token or a connection of an app reaches (spec 096).
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api, type Space } from '../api';
import { Field } from '../components/ui';

/** How many spaces a token may be limited to. */
const MAX_TOKEN_SPACES = 50;
/** The spaces a credential reaches: every space the person sees, or a chosen few. */
export function TokenSpaces({
  chosen,
  onChange,
}: {
  chosen: string[] | null;
  onChange: (next: string[] | null) => void;
}) {
  const { t } = useTranslation();
  const spaces = useQuery({ queryKey: ['spaces'], queryFn: () => api.get<{ spaces: Space[] }>('/spaces') });
  const list = chosen ?? [];
  const nameOf = (id: string) => spaces.data?.spaces.find((s) => s.id === id)?.name ?? id;
  const left = (spaces.data?.spaces ?? []).filter((s) => !list.includes(s.id));
  return (
    <>
      <fieldset className="matrix">
        <legend>{t('account.tokenSpaces')}</legend>
        <label className="check">
          <input type="radio" name="token-spaces" checked={chosen === null} onChange={() => onChange(null)} />
          {t('account.tokenEverySpace')}
        </label>
        <label className="check">
          <input type="radio" name="token-spaces" checked={chosen !== null} onChange={() => onChange(list)} />
          {t('account.tokenChosenSpaces')}
        </label>
      </fieldset>
      {chosen !== null && (
        <>
          <ul className="chip-list">
            {list.map((id) => (
              <li key={id} className="chip">
                {nameOf(id)}
                <button
                  type="button"
                  className="ghost"
                  aria-label={t('account.tokenRemoveSpace', { name: nameOf(id) })}
                  onClick={() => onChange(list.filter((s) => s !== id))}
                >
                  {t('common.remove')}
                </button>
              </li>
            ))}
          </ul>
          {list.length < MAX_TOKEN_SPACES ? (
            <Field label={t('account.tokenAddSpace')}>
              <select value="" onChange={(e) => e.target.value && onChange([...list, e.target.value])}>
                <option value="">{t('account.tokenPickSpace')}</option>
                {left.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          ) : (
            <p className="muted">{t('account.tokenSpacesMost', { most: MAX_TOKEN_SPACES })}</p>
          )}
          {list.length === 0 && <p className="muted">{t('account.tokenNoSpaceYet')}</p>}
        </>
      )}
    </>
  );
}
