// SPDX-License-Identifier: Apache-2.0
// A section the person may fill that holds nothing yet (NAV-173, ADM-114): one centred block with
// a short bold heading, a few lines, the button that makes the first item, and a guide link.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { GuideLink } from './guide-link';
import { useSectionDoc } from './settings-section';

/** Whether the head of the section around already links to the document an empty block would. */
export function headLinksTo(doc: string | undefined, sectionDoc: string | undefined): boolean {
  return sectionDoc !== undefined && (doc ?? sectionDoc) === sectionDoc;
}

export function EmptyState({
  title,
  children,
  action,
  doc,
}: {
  title: string;
  children: ReactNode;
  /** The primary button that makes the first item. */
  action?: ReactNode;
  /** The path of the document that explains the section; without one, the documentation's start. */
  doc?: string;
}) {
  const { t } = useTranslation();
  // The head of the section already links to its document, so the block links only to another one;
  // outside a section it links to its own, or to the start of the documentation (NAV-113).
  const sectionDoc = useSectionDoc();
  const linksAgain = headLinksTo(doc, sectionDoc);
  return (
    <div className="empty-state">
      <p className="empty-state-title">{title}</p>
      <p>{children}</p>
      {action}
      {!linksAgain && <GuideLink path={doc}>{t('settingsSection.guide')}</GuideLink>}
    </div>
  );
}
