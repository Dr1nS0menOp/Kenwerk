// SPDX-License-Identifier: Apache-2.0
import type { AnyExtension } from '@tiptap/core';
import StarterKit from '@tiptap/starter-kit';
import { TaskItem, TaskList } from '@tiptap/extension-list';
import { TableKit } from '@tiptap/extension-table';
import { KNOWN_NODE_TYPES } from './palette';
import { SheetNode } from '../sheet/sheet-node';
import {
  AttachmentFile,
  AttachmentImage,
  InlineImage,
  pageFileAddress,
  type FileAddress,
} from './attachments';
import { Column, Columns, Decision, Expand, Panel, Spotlight, UnknownBlock } from './blocks';
import { CodeBlock } from './code';
import { Conditional } from './conditional';
import { Dynamic } from './dynamic/dynamic';
import { Anchor, ChartNode, Excerpt, Media, PageFacts } from './dynamic/nodes';
import { DateMark, Instruction, Status, TemplateField, TemplateValue } from './inline';
import { BlockFormat, Highlight, Subscript, Superscript, TextColor } from './marks';
import { Mention } from './people';
import { PageCard, PageLink, PlaceholderLink } from './page-links';
import { ProposalAttribute, ProposedDeletion, ProposedFormat, ProposedInsertion } from './proposals';
import { DocumentCell, DocumentHeaderCell, DocumentTable } from './table';

/** A task has an id, so a tick in a list can find it in the document. */
const DocumentTaskItem = TaskItem.extend({
  addAttributes() {
    return {
      ...this.parent?.(),
      id: {
        default: null,
        parseHTML: (el: HTMLElement) => el.getAttribute('data-task'),
        renderHTML: (attrs: Record<string, string | null>) => (attrs.id ? { 'data-task': attrs.id } : {}),
      },
    };
  },
  addNodeView() {
    const parent = this.parent?.();
    if (!parent) return null;
    const canTick = this.options.onReadOnlyChecked !== undefined;
    return (props) => {
      const view = parent(props);
      // A checkbox that jumps back says nothing, so one that cannot change says so.
      if (!props.editor.isEditable && !canTick && view.dom instanceof HTMLElement) {
        const box = view.dom.querySelector('input');
        if (box) box.disabled = true;
      }
      return view;
    };
  },
});

/** Called with a task's id when a reader ticks it. */
export type TaskToggle = (id: string, done: boolean) => void;

// Every node of the schema, for telling what a stored document holds that this release does
// not know. The list is short and fixed, so it is written out and checked by a test.
const KNOWN_BLOCK_TYPES = new Set(KNOWN_NODE_TYPES);

export const knownBlockType = (type: string) => KNOWN_BLOCK_TYPES.has(type);

/** Everything a document can hold, for reading and for writing. */
export interface DocumentOptions {
  fileAddress?: FileAddress;
  onTask?: TaskToggle;
  /** Editing together: undo comes from the shared document, per person. */
  shared?: boolean;
  /** The published page being read. A link to a page that does not exist yet starts from it. */
  sourcePage?: string;
}

export function documentExtensions({
  fileAddress = pageFileAddress,
  onTask,
  shared = false,
  sourcePage,
}: DocumentOptions = {}): AnyExtension[] {
  return [
    StarterKit.configure({
      codeBlock: false,
      ...(shared ? { undoRedo: false as const } : {}),
      link: {
        openOnClick: false,
        autolink: true,
        protocols: ['http', 'https', 'mailto'],
        HTMLAttributes: { rel: 'noopener noreferrer nofollow', target: '_blank' },
      },
    }),
    TaskList,
    DocumentTaskItem.configure({
      nested: true,
      onReadOnlyChecked: onTask
        ? (node, checked) => {
            const id = node.attrs.id as string | null;
            if (id) onTask(id, checked);
            return id !== null;
          }
        : undefined,
    }),
    TableKit.configure({ table: false, tableCell: false, tableHeader: false }),
    DocumentTable,
    DocumentCell,
    DocumentHeaderCell,
    CodeBlock,
    AttachmentImage.configure({ fileAddress }),
    InlineImage.configure({ fileAddress }),
    AttachmentFile.configure({ fileAddress }),
    Panel,
    Expand,
    Columns,
    Column,
    Decision,
    Spotlight,
    UnknownBlock,
    Dynamic,
    PageFacts,
    Excerpt,
    Anchor,
    ChartNode,
    SheetNode,
    Media,
    PageLink,
    PageCard,
    PlaceholderLink.configure({ sourcePage }),
    Status,
    DateMark,
    Mention,
    TemplateField,
    TemplateValue,
    Conditional,
    Instruction,
    TextColor,
    Highlight,
    Subscript,
    Superscript,
    BlockFormat,
    ProposedInsertion,
    ProposedDeletion,
    ProposedFormat,
    ProposalAttribute,
  ];
}
