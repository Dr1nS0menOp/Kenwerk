// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Json, PageDetail } from '../api';
import { startsAsProposals } from './edit';

const written: Json = {
  type: 'doc',
  content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Start.' }] }],
};
const empty: Json = { type: 'doc', content: [{ type: 'paragraph' }] };

const page = (status: string, asked: boolean, document: Json) =>
  ({ status, document, features: { edits_start_as_proposals: asked } }) as unknown as PageDetail;

describe('a space where edits start as proposals (spec 105, D98)', () => {
  it('opens the editor of a published page with Suggest changes on', () => {
    expect(startsAsProposals(page('published', true, written))).toBe(true);
    expect(startsAsProposals(page('published', false, written))).toBe(false);
  });

  it('leaves out a page with nothing to propose a change to', () => {
    expect(startsAsProposals(page('draft', true, written))).toBe(false);
    expect(startsAsProposals(page('published', true, empty))).toBe(false);
  });
});
