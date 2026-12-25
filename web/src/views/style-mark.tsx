// SPDX-License-Identifier: Apache-2.0
// The mark of a token whose scopes are not the classic ones (spec 129, section 7 and D8).
import { useTranslation } from 'react-i18next';

export function StyleMark({ kind }: { kind: 'classic' | 'granular' | 'mixed' }) {
  const { t } = useTranslation();
  if (kind === 'classic') return null;
  return <span className="lozenge neutral">{t(`tokens.style_${kind}`)}</span>;
}
