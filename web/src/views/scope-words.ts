// SPDX-License-Identifier: Apache-2.0
// The words of scopes and of a token's summary (spec 129): every scope and resource the server
// names has its words in the translation file, and the classes of GET /scopes decide the rest.
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { scopeKey, scopeSummary, type ScopeCatalogue, type ScopePart } from './tokens-model';

/** The catalogue of scopes, which does not change while a release runs. */
export function useScopeCatalogue() {
  return useQuery({
    queryKey: ['scopes'],
    queryFn: () => api.get<ScopeCatalogue>('/scopes'),
    staleTime: Infinity,
  });
}

/** The text of a scope an app or a token holds; its name where it has no words, never a key. */
export function useScopeText() {
  const { t } = useTranslation();
  return (scope: string) => t(scopeKey(scope), { defaultValue: scope });
}

/**
 * The summary of a token's scopes in words, such as "Read and write, Export". Empty until the
 * catalogue, which says what each scope does, is there.
 */
export function useScopeWords() {
  const { t } = useTranslation();
  const scopes = useScopeCatalogue().data?.scopes ?? [];
  return (held: readonly string[]) =>
    scopeSummary(held, scopes)
      .map((part: ScopePart) => t(`tokens.summary_${part}`))
      .join(', ');
}
