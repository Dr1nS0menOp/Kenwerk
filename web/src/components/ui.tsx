// SPDX-License-Identifier: Apache-2.0
import {
  useEffect,
  useRef,
  useState,
  type InputHTMLAttributes,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import { useTranslation } from 'react-i18next';
import { ApiError, type Space } from '../api';
import { useDates } from '../dates';
import { animalOf, animalPicture } from './animals';
import { IconClose, IconUpload } from './icons';
import { Notice } from './notice';
import { tintIndex } from '../tint';

export function Loading() {
  const { t } = useTranslation();
  return (
    <p role="status" className="muted">
      {t('app.loading')}
    </p>
  );
}

export function ErrorNote({ error }: { error: unknown }) {
  const { t } = useTranslation();
  if (!error) return null;
  const notFound = error instanceof ApiError && error.status === 404;
  // A refusal over HTTP/2 from something in front of the server has no words at all: an empty notice
  // would say nothing, so the general words stand in.
  const text = notFound
    ? t('app.notFound')
    : error instanceof Error && error.message
      ? error.message
      : t('app.error');
  // Every failure looks the same: an error notice, which is an alert (NAV-150).
  return <Notice kind="error">{text}</Notice>;
}

/** A modal built on the native dialog element: focus trap and Escape come for free. */
export function Dialog({
  title,
  onClose,
  children,
  wide,
  full,
  side,
  nearTop,
  tools,
  onEscape,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  wide?: boolean;
  /** Stands near the top of the screen, so what it adds grows downwards (COL-102). */
  nearTop?: boolean;
  /** Buttons in the title row, before Close, such as More. */
  tools?: ReactNode;
  /** Stands at the side and leaves the page in view, for settings that show at once. */
  side?: boolean;
  /** Fills the window, for something a person works in, such as a viewer. */
  full?: boolean;
  /**
   * Takes Escape instead of closing at once, so a dialog that holds typed answers can ask
   * first (spec 074, TPL-332). The close button calls onClose as always.
   */
  onEscape?: () => void;
}) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
  }, []);
  return (
    <dialog
      ref={ref}
      onClose={
        onEscape
          ? (e) => {
              if (e.target !== e.currentTarget) return;
              // The browser lets a page hold Escape only so often and then closes the dialog. What was
              // typed is still in it, so it opens again, and the question comes over it.
              e.currentTarget.showModal();
              onEscape();
            }
          : onClose
      }
      onCancel={
        onEscape
          ? (e) => {
              // The event bubbles from a dialog opened on top of this one; that one answers it.
              if (e.target !== e.currentTarget) return;
              // One that cannot be held closes the dialog next; onClose asks then. Asking here too
              // would open the question under the dialog that opens again.
              if (!e.cancelable) return;
              e.preventDefault();
              onEscape();
            }
          : undefined
      }
      aria-label={title}
      className={
        [full ? 'full' : side ? 'side' : wide ? 'wide' : '', nearTop ? 'near-top' : ''].join(' ').trim() ||
        undefined
      }
    >
      <header className="dialog-head">
        <h2>{title}</h2>
        {tools}
        {full ? (
          <button type="button" onClick={onClose}>
            <IconClose size={16} /> {t('common.close')}
          </button>
        ) : (
          <button type="button" className="icon" aria-label={t('common.close')} onClick={onClose}>
            <IconClose />
          </button>
        )}
      </header>
      {children}
    </dialog>
  );
}

/** Asks before something that is hard to undo. The browser's own dialog does not fit the design. */
export function ConfirmDialog({
  title,
  message,
  confirmLabel,
  tone = 'danger',
  onConfirm,
  onClose,
}: {
  title: string;
  message: string;
  confirmLabel: string;
  tone?: 'danger' | 'primary';
  onConfirm: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Dialog title={title} onClose={onClose}>
      <p>{message}</p>
      <div className="dialog-actions">
        <button type="button" className="quiet" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          type="button"
          className={tone}
          onClick={() => {
            onClose();
            onConfirm();
          }}
        >
          {confirmLabel}
        </button>
      </div>
    </Dialog>
  );
}

/** A button that asks first. */
export function ConfirmButton({
  label,
  message,
  className,
  tone,
  onConfirm,
}: {
  label: string;
  message: string;
  className?: string;
  tone?: 'danger' | 'primary';
  onConfirm: () => void;
}) {
  const [asking, setAsking] = useState(false);
  return (
    <>
      <button type="button" className={className} onClick={() => setAsking(true)}>
        {label}
      </button>
      {asking && (
        <ConfirmDialog
          title={label}
          message={message}
          confirmLabel={label}
          tone={tone}
          onConfirm={onConfirm}
          onClose={() => setAsking(false)}
        />
      )}
    </>
  );
}

/** The ids a Field gives its help and its error, for the input's aria-describedby. */
export const fieldHelpId = (id: string) => `${id}-help`;
export const fieldErrorId = (id: string) => `${id}-error`;

/**
 * A labelled input. With an `id`, the help and the error get ids of their own, which the
 * input names in aria-describedby (fieldHelpId, fieldErrorId), and the error stands in
 * words under the input (WCAG 3.3.1).
 */
/**
 * The input of a one-time code, named as password managers and browser extensions know one, so that
 * none takes it for another field. No numeric keyboard is forced: a recovery code holds letters.
 */
export function CodeInput(props: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input name="totp" autoComplete="one-time-code" autoCapitalize="off" spellCheck={false} {...props} />
  );
}

export function Field({
  label,
  help,
  error,
  id,
  children,
}: {
  label: string;
  help?: string;
  error?: string;
  id?: string;
  children: ReactNode;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {help && (
        <small className="muted" id={id ? fieldHelpId(id) : undefined}>
          {help}
        </small>
      )}
      {error && (
        <span className="field-error" id={id ? fieldErrorId(id) : undefined}>
          {error}
        </span>
      )}
    </label>
  );
}

/** A file input that looks like a button, and still works from the keyboard. */
export function FilePicker({
  label,
  accept,
  className,
  onPick,
}: {
  label: string;
  accept?: string;
  className?: string;
  onPick: (file: File) => void;
}) {
  return (
    <label className={`button file-picker ${className ?? ''}`}>
      <IconUpload size={16} /> {label}
      <input
        type="file"
        className="visually-hidden"
        accept={accept}
        onChange={(e) => {
          const file = e.target.files?.[0];
          if (file) onPick(file);
          e.target.value = '';
        }}
      />
    </label>
  );
}

export function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  const firstLetter = (word: string | undefined) => Array.from(word ?? '')[0] ?? '';
  const last = words.length > 1 ? firstLetter(words[words.length - 1]) : '';
  return (firstLetter(words[0]) + last).toUpperCase() || '?';
}

function firstCharacter(text: string): string {
  const [first] = new Intl.Segmenter().segment(text);
  return first?.segment ?? '';
}

export function Avatar({ name, size }: { name: string; size?: 'small' | 'large' }) {
  return (
    // From the style sheet: these letters are decoration, and the name of a button holding
    // this picture would otherwise have to contain them (WCAG 2.5.3).
    <span
      className={`avatar tint-${tintIndex(name)} ${size ?? ''}`}
      aria-hidden="true"
      data-initials={initials(name)}
    />
  );
}

export function SpaceBadge({
  space,
  size,
}: {
  space: Pick<Space, 'key' | 'name' | 'icon'> & Partial<Pick<Space, 'id' | 'has_icon'>>;
  size?: 'small' | 'large';
}) {
  // A picture someone uploaded comes first.
  const animal = space.has_icon ? null : animalOf(space);
  // The name of the space is always beside it, so the picture needs no words of its own.
  if (animal)
    return <img className={`space-badge animal ${size ?? ''}`} src={animalPicture(animal)} alt="" />;
  const mark = firstCharacter(space.icon.trim()) || firstCharacter(space.name).toUpperCase();
  return (
    <span className={`space-badge tint-${tintIndex(space.key)} ${size ?? ''}`} aria-hidden="true">
      {space.has_icon ? (
        <img className="space-picture" src={`/api/v1/spaces/${space.id}/icon`} alt="" />
      ) : (
        mark
      )}
    </span>
  );
}

/** A time that reads easily, with the exact moment on hover and for screen readers. */
/** Tabs with the keys of the ARIA tabs pattern: the arrows move, and the focus moves along. */
export function Tabs<Name extends string>({
  names,
  current,
  label,
  nameOf,
  panel,
  onChange,
  orientation = 'horizontal',
}: {
  names: readonly Name[];
  current: Name;
  label: string;
  nameOf: (name: Name) => string;
  panel?: string;
  onChange: (next: Name) => void;
  /** A column of tabs takes Up and Down as well; a narrow screen may still lay it out as a row. */
  orientation?: 'horizontal' | 'vertical';
}) {
  const keys = (e: KeyboardEvent<HTMLDivElement>) => {
    const forward = getComputedStyle(e.currentTarget).direction === 'rtl' ? 'ArrowLeft' : 'ArrowRight';
    const backward = forward === 'ArrowLeft' ? 'ArrowRight' : 'ArrowLeft';
    const vertical = orientation === 'vertical';
    const step =
      e.key === forward || (vertical && e.key === 'ArrowDown')
        ? 1
        : e.key === backward || (vertical && e.key === 'ArrowUp')
          ? -1
          : 0;
    if (!step) return;
    e.preventDefault();
    const at = (names.indexOf(current) + step + names.length) % names.length;
    const next = names[at];
    if (!next) return;
    onChange(next);
    e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')[at]?.focus();
  };
  return (
    <div
      role="tablist"
      aria-label={label}
      aria-orientation={orientation}
      className={orientation === 'vertical' ? 'tabs vertical' : 'tabs'}
      onKeyDown={keys}
    >
      {names.map((name) => (
        <button
          key={name}
          type="button"
          role="tab"
          aria-selected={current === name}
          aria-controls={panel}
          tabIndex={current === name ? 0 : -1}
          onClick={() => onChange(name)}
        >
          {nameOf(name)}
        </button>
      ))}
    </div>
  );
}

export function RelativeTime({ value }: { value: string }) {
  const dates = useDates();
  return (
    <time dateTime={value} title={dates.moment(value)}>
      {dates.relative(value)}
    </time>
  );
}

/** A password a person chooses. They can see what they type, and paste always works (WCAG 3.3.8). */
export function NewPasswordField({
  label,
  value,
  onChange,
}: {
  label: string;
  value: string;
  onChange: (next: string) => void;
}) {
  const { t } = useTranslation();
  const [shown, setShown] = useState(false);
  return (
    <>
      <Field label={label} help={t('account.passwordHelp')}>
        <input
          type={shown ? 'text' : 'password'}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          autoComplete="new-password"
          required
        />
      </Field>
      <label className="check">
        <input type="checkbox" checked={shown} onChange={(e) => setShown(e.target.checked)} />
        {t('account.showPassword')}
      </label>
    </>
  );
}

export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MiB`;
}
