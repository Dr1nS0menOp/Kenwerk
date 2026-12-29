// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import '../i18n';
import type { Via } from '../api';
import { ViaNote } from './via-note';

const shown = (via: Via | null | undefined, name?: string) =>
  renderToStaticMarkup(<ViaNote via={via} name={name} />);
const note = (text: string) => `<span class="muted">${text}</span>`;

describe('what an action in the log came through', () => {
  it('is empty for what a person did in the browser', () => {
    expect(shown(undefined)).toBe('');
    expect(shown(null, '')).toBe('');
  });

  it('names the app, and the token of the reader', () => {
    expect(shown({ kind: 'grant', assistant: true }, 'Test assistant')).toBe(note('through Test assistant'));
    expect(shown({ kind: 'token', assistant: false }, 'Nightly sums')).toBe(
      note('through the token Nightly sums'),
    );
  });

  it('says what it was when there is no name to show', () => {
    expect(shown({ kind: 'grant', assistant: true }, '')).toBe(note('through a connected app'));
    expect(shown({ kind: 'token', assistant: true }, '')).toBe(note('through an assistant&#x27;s token'));
    expect(shown({ kind: 'token', assistant: false }, '')).toBe(note('through an API token'));
  });
});
