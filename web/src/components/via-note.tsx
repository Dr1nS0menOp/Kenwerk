// SPDX-License-Identifier: Apache-2.0
// What an action came through, beside the person it counts for (spec 096).
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import type { Via } from '../api';

function viaText(t: TFunction, via: Via, name: string): string {
  if (via.kind === 'grant') return name ? t('via.app', { name }) : t('via.unnamedApp');
  if (name) return t('via.token', { name });
  return via.assistant ? t('via.assistantToken') : t('via.unnamedToken');
}

/** The app or token an event came through. The name is empty when the reader may not know it. */
export function ViaNote({ via, name = '' }: { via?: Via | null; name?: string }) {
  const { t } = useTranslation();
  if (!via) return null;
  return <span className="muted">{viaText(t, via, name)}</span>;
}
