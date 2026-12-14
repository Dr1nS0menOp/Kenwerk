// SPDX-License-Identifier: Apache-2.0
// What can be done to a step of the chain, from the keyboard, from the menu of a card, from the
// settings of a step and by dragging: one way each, said aloud in whole sentences (PLT-165,
// PLT-166, WCAG 4.1.3). The moves themselves are the pure functions of the model.
import type { SetStateAction } from 'react';
import { useTranslation } from 'react-i18next';
import { useToast } from '../../components/toast';
import { armOf, blockAt, copyAt, placeOf, removeAt, restoreAt, type Chain, type Depth } from './chain-model';
import { moveAt, moveTo } from './chain-moves';
import { titleKey } from './sentences';
import type { Draft } from './use-draft';

interface Options {
  chain: Chain;
  setChain: (action: SetStateAction<Chain>) => void;
  /** The draft (chain and name) as it is now, even between two drawings. */
  currentDraft: () => Draft;
  selected: number | null;
  onSelect: (index: number | null) => void;
  onSay: (words: string) => void;
  /** Puts the focus on a card once it is drawn. */
  onFocus: (key: string) => void;
  /** Undo of the history, for the toast that follows a removal. */
  onUndo: () => void;
}

export interface StepActions {
  move: (index: number, delta: -1 | 1) => void;
  copy: (index: number) => void;
  remove: (index: number) => void;
  drop: (from: number, slot: number, depth: Depth) => void;
}

export function useStepActions({
  chain,
  setChain,
  currentDraft,
  selected,
  onSelect,
  onSay,
  onFocus,
  onUndo,
}: Options): StepActions {
  const { t } = useTranslation();
  const toast = useToast();

  /** The selected step stays selected wherever it went, and none when it is gone. */
  const reselect = (after: Chain) => {
    const key = selected === null ? undefined : chain.cards[selected]?.key;
    const at = after.cards.findIndex((card) => card.key === key);
    if (selected !== null) onSelect(at < 0 ? null : at);
  };

  /** Says where a step went; a step that crossed the border of a For each step says so. */
  const said = (moved: Chain, index: number) => {
    const card = moved.cards[index];
    if (!card) return;
    const before = chain.cards.find((c) => c.key === card.key);
    const was = before && armOf(before);
    const now = armOf(card);
    let key = 'ruleChain.moved';
    if (was === undefined && now !== undefined) key = 'ruleChain.movedInto';
    else if (was !== undefined && now === undefined) key = 'ruleChain.movedOut';
    const { place, of } = placeOf(moved, index);
    onSay(t(key, { title: t(titleKey(card)), place, of }));
  };

  return {
    move: (index, delta) => {
      const card = chain.cards[index];
      const moved = moveAt(chain, index, delta);
      if (!card || moved.chain === chain) {
        onSay(t('ruleChain.cannotMove'));
        return;
      }
      setChain(moved.chain);
      reselect(moved.chain);
      said(moved.chain, moved.index);
    },
    drop: (from, slot, depth) => {
      const card = chain.cards[from];
      const moved = moveTo(chain, from, slot, depth);
      if (!card || moved.chain === chain) {
        onSay(t('ruleChain.droppedBack', { title: card ? t(titleKey(card)) : '' }));
        return;
      }
      setChain(moved.chain);
      reselect(moved.chain);
      said(moved.chain, moved.index);
    },
    copy: (index) => {
      const card = chain.cards[index];
      const copied = copyAt(chain, index);
      if (!card || copied.chain === chain) return;
      setChain(copied.chain);
      onSelect(copied.index);
      onSay(t('ruleChain.copiedStep', { title: t(titleKey(card)) }));
    },
    remove: (index) => {
      const card = chain.cards[index];
      if (!card || card.kind === 'trigger') return;
      // A For each step goes with its arm, and comes back with it.
      const block = blockAt(chain, index);
      setChain(removeAt(chain, index));
      // The draft right after the removal: whatever came after it, in the chain or in the name, is not undone by the toast.
      const afterRemoval = currentDraft();
      const next = afterRemoval.chain;
      onSelect(null);
      const neighbour = next.cards[index] ?? next.cards[index - 1];
      if (neighbour) onFocus(neighbour.key);
      // Undo takes the removal back through the history while nothing came after it; when
      // something did, the card is put back where it was, as a change of its own.
      toast({
        message: t('ruleChain.removed', { title: t(titleKey(card)) }),
        action: {
          label: t('ruleChain.undo'),
          run: () => {
            if (currentDraft() === afterRemoval) onUndo();
            else setChain((now) => restoreAt(now, index, block));
          },
        },
      });
    },
  };
}
