// SPDX-License-Identifier: Apache-2.0
// The way from a screen that says something is not there, or not open to the person, to the
// administrators (spec 107, D10, NAV-118). The link is the same plain address on every such
// screen and carries nothing of what was asked for, so it never tells whether a page exists.
import { useTranslation } from 'react-i18next';
import { Link } from '../router';

/** The address of the contact page; never with a page, a space or the address the person came from. */
export const CONTACT_PATH = '/contact';

export function ContactLine() {
  const { t } = useTranslation();
  return (
    <p className="contact-line">
      {t('contact.lead')} <Link href={CONTACT_PATH}>{t('contact.link')}</Link>
    </p>
  );
}
