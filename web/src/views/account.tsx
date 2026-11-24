// SPDX-License-Identifier: Apache-2.0
// Your account: your data (Privacy). The tokens are in account-tokens.tsx.
import { useTranslation } from 'react-i18next';
import { useMutation } from '@tanstack/react-query';
import { api } from '../api';
import { AccountSectionHead } from '../components/account-frame';
import { ErrorNote } from '../components/ui';

function saveAsFile(name: string, content: unknown) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(content, null, 2)], { type: 'application/json' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  link.click();
  URL.revokeObjectURL(url);
}

/** Privacy (ACC-109): what the instance holds about the person, to take along. */
export function PersonalDataView() {
  const { t } = useTranslation();
  const download = useMutation({
    mutationFn: () => api.post<unknown>('/me/export'),
    onSuccess: (data) => saveAsFile('my-kenwerk-data.json', data),
  });
  return (
    <AccountSectionHead id="privacy">
      <section className="account-part">
        <h2>{t('account.download')}</h2>
        <p className="muted">{t('account.downloadHelp')}</p>
        <ErrorNote error={download.error} />
        <button type="button" disabled={download.isPending} onClick={() => download.mutate()}>
          {t('account.download')}
        </button>
      </section>
    </AccountSectionHead>
  );
}
