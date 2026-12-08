// SPDX-License-Identifier: Apache-2.0
// An explanation button (PLT-112, PLT-126): a small round button with the mark of information
// that shows its text on hover and on focus. Escape puts the text away without moving the focus
// (WCAG 1.4.13), and the text stays while the pointer is over it.
import { useId, useState, type ReactNode } from 'react';
import { IconInfo } from './icons';

const MARK_SIZE = 16;

export function Explain({ label, children }: { label: string; children: ReactNode }) {
  const textId = useId();
  const [dismissed, setDismissed] = useState(false);
  return (
    <span
      className={dismissed ? 'explain dismissed' : 'explain'}
      onMouseLeave={() => setDismissed(false)}
      onBlur={() => setDismissed(false)}
      onKeyDown={(e) => {
        if (e.key === 'Escape') setDismissed(true);
      }}
    >
      <button type="button" className="icon" aria-label={label} aria-describedby={textId}>
        <IconInfo size={MARK_SIZE} />
      </button>
      <span id={textId} role="tooltip" className="explain-text">
        {children}
      </span>
    </span>
  );
}
