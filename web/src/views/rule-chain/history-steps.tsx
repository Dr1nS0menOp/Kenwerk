// SPDX-License-Identifier: Apache-2.0
// Undo and Redo on the screen of a rule (PLT-168): what they do to the draft, the words said
// for each, the two buttons of the header strip, and the keys Ctrl Z, Ctrl Shift Z and Ctrl Y.
import { useEffect, useId } from 'react';
import { useTranslation } from 'react-i18next';
import { IconRedo, IconUndo } from '../../components/icons';
import { changeBetween, type Chain } from './chain-model';
import { titleKey } from './sentences';
import { isTextEntry, type Taken, type useDraft } from './use-draft';

type Verb = 'undone' | 'redone';

export function useHistorySteps({
  history,
  chain,
  selected,
  onSelect,
  onSay,
}: {
  history: ReturnType<typeof useDraft>;
  chain: Chain;
  selected: number | null;
  onSelect: (index: number | null) => void;
  onSay: (words: string) => void;
}) {
  const { t } = useTranslation();

  /** Says what the step changed, in a whole sentence. */
  const say = (taken: Taken, verb: Verb) => {
    // Undo takes back the change that led to the draft it came from; Redo repeats the one that led to its result.
    const [older, newer] = verb === 'undone' ? [taken.to, taken.from] : [taken.from, taken.to];
    const change = changeBetween(older.chain, newer.chain);
    if (change.kind !== 'none') {
      onSay(t(`ruleChain.${verb}_${change.kind}`, { title: t(titleKey(change.card)) }));
    } else if (older.name !== newer.name) {
      onSay(t(`ruleChain.${verb}_renamed`));
    } else if (older.details !== newer.details) {
      onSay(t(`ruleChain.${verb}_details`));
    } else {
      onSay(t(`ruleChain.${verb}_other`));
    }
  };

  /** The step that was selected stays selected if it is still there, and none is selected otherwise. */
  const reselect = (taken: Taken) => {
    if (selected === null) return;
    const key = chain.cards[selected]?.key;
    const at = taken.to.chain.cards.findIndex((card) => card.key === key);
    onSelect(at < 0 ? null : at);
  };

  const step = (take: () => Taken | null, verb: Verb) => {
    const taken = take();
    if (!taken) return;
    reselect(taken);
    say(taken, verb);
  };
  return {
    undoDraft: () => step(history.undo, 'undone'),
    redoDraft: () => step(history.redo, 'redone'),
  };
}

/** Ctrl Z, Ctrl Shift Z and Ctrl Y, except in a text field, where they are the field's own. */
export function useHistoryKeys({
  blocked,
  undo,
  redo,
}: {
  /** A dialog is open: its own keys come first. */
  blocked: boolean;
  undo: () => void;
  redo: () => void;
}) {
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey || blocked || isTextEntry(e.target)) return;
      const key = e.key.toLowerCase();
      const wantsRedo = (key === 'z' && e.shiftKey) || key === 'y';
      const wantsUndo = key === 'z' && !e.shiftKey;
      if (!wantsRedo && !wantsUndo) return;
      e.preventDefault();
      if (wantsRedo) redo();
      else undo();
    };
    window.addEventListener('keydown', keys);
    return () => window.removeEventListener('keydown', keys);
  });
}

/** The two buttons keep their place and their stop while there is nothing to do, and say why. */
export function HistoryButtons({
  canUndo,
  canRedo,
  onUndo,
  onRedo,
}: {
  canUndo: boolean;
  canRedo: boolean;
  onUndo: () => void;
  onRedo: () => void;
}) {
  const { t } = useTranslation();
  const undoWhy = useId();
  const redoWhy = useId();
  return (
    <span className="history-buttons">
      <span id={undoWhy} hidden>
        {t('ruleChain.nothingToUndo')}
      </span>
      <span id={redoWhy} hidden>
        {t('ruleChain.nothingToRedo')}
      </span>
      <button
        type="button"
        className="icon"
        aria-label={t('ruleChain.undoChange')}
        title={canUndo ? t('ruleChain.undoChange') : t('ruleChain.nothingToUndo')}
        aria-disabled={!canUndo || undefined}
        aria-describedby={canUndo ? undefined : undoWhy}
        onClick={() => {
          if (canUndo) onUndo();
        }}
      >
        <IconUndo size={18} />
      </button>
      <button
        type="button"
        className="icon"
        aria-label={t('ruleChain.redoChange')}
        title={canRedo ? t('ruleChain.redoChange') : t('ruleChain.nothingToRedo')}
        aria-disabled={!canRedo || undefined}
        aria-describedby={canRedo ? undefined : redoWhy}
        onClick={() => {
          if (canRedo) onRedo();
        }}
      >
        <IconRedo size={18} />
      </button>
    </span>
  );
}
