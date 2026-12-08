// SPDX-License-Identifier: Apache-2.0
// The canvas of a rule (PLT-134 to PLT-142, PLT-165 to PLT-167): the steps as an ordered list of
// cards joined by lines, an add button after each, and the zoom. A card is removed with Delete
// or from its menu, dragged to another place, and moved by Alt with an arrow key as well, so
// dragging is never the only way (WCAG 2.5.7).
import { useId, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { ContextMenu, type ScreenPoint } from '../../components/context-menu';
import {
  IconAction,
  IconAutomation,
  IconCondition,
  IconPanelWarning,
  IconPlus,
} from '../../components/icons';
import { Menu, MenuItem } from '../../components/menu';
import { ZoomControl } from '../../components/zoom-control';
import type { Problem } from '../rule-definition';
import {
  addAfter,
  afterFind,
  isPlaceholder,
  kindsAfter,
  mayCopy,
  mayMove,
  type AddKind,
  type Card,
  type Chain,
} from './chain-model';
import { actsOnPage, cardSentence, kindKey, titleKey, type Names } from './sentences';
import { useCanvasControls } from './use-canvas-controls';
import { useCardDrag } from './use-card-drag';
import type { StepActions } from './use-step-actions';
import { useSentence } from './words';

const TILE_ICON_SIZE = 18;
const SMALL_ICON_SIZE = 14;

/** The icon of a card's kind (PLT-135). */
export function KindIcon({ card, size = TILE_ICON_SIZE }: { card: Card; size?: number }) {
  switch (card.kind) {
    case 'trigger':
      return <IconAutomation size={size} />;
    case 'action':
      return <IconAction size={size} />;
    default:
      return <IconCondition size={size} />;
  }
}

/** Moves the focus to a card by its key, after a move or when its settings close. */
export function focusCard(key: string) {
  document.querySelector<HTMLElement>(`[data-card="${key}"]`)?.focus();
}

interface StepCardProps {
  card: Card;
  index: number;
  chain: Chain;
  names: Names;
  problems: Problem[];
  dangerous: boolean;
  selected: boolean;
  lifted: boolean;
  drag: ReturnType<typeof useCardDrag>;
  onSelect: () => void;
  onMove: (delta: -1 | 1) => void;
  onRemove: () => void;
  onMenu: (at: ScreenPoint) => void;
}

/** Where the menu of a card opens: at the pointer, or beside the card when the keyboard asked for it. */
function menuPoint(e: MouseEvent<HTMLElement>): ScreenPoint {
  const box = e.currentTarget.getBoundingClientRect();
  const inside =
    e.clientX >= box.left && e.clientX <= box.right && e.clientY >= box.top && e.clientY <= box.bottom;
  if (inside && (e.clientX !== 0 || e.clientY !== 0)) return { x: e.clientX, y: e.clientY };
  return { x: box.left + box.width / 2, y: box.bottom };
}

function StepCard({
  card,
  index,
  chain,
  names,
  problems,
  dangerous,
  selected,
  lifted,
  drag,
  onSelect,
  onMove,
  onRemove,
  onMenu,
}: StepCardProps) {
  const { t } = useTranslation();
  const sentence = useSentence(cardSentence(card, names));
  const title = t(titleKey(card));
  const lead = afterFind(chain, index) && actsOnPage(card) ? t('ruleChain.onEachFound') : '';
  // A placeholder is one step that needs input, whatever the check says of it.
  const count = isPlaceholder(card) ? 1 : problems.length;
  const keys = (e: KeyboardEvent<HTMLButtonElement>) => {
    if (e.altKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
      e.preventDefault();
      onMove(e.key === 'ArrowUp' ? -1 : 1);
      return;
    }
    const plain = !e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey;
    if (plain && (e.key === 'Delete' || e.key === 'Backspace') && card.kind !== 'trigger') {
      e.preventDefault();
      onRemove();
    }
  };
  // The name screen readers hear is the card's own words, with its kind before them and its
  // problems after them in words (PLT-135); the visible count is hidden from them (WCAG 2.5.3).
  return (
    <button
      type="button"
      data-card={card.key}
      className={`step-card kind-${card.kind}${selected ? ' selected' : ''}${count > 0 ? ' needs' : ''}${lifted ? ' lifted' : ''}`}
      aria-pressed={selected}
      onClick={() => {
        if (!drag.isEndOfDrag(card.key)) onSelect();
      }}
      onKeyDown={keys}
      onPointerDown={drag.press(index)}
      onContextMenu={(e) => {
        e.preventDefault();
        // A finger's long press is the hold of a drag; its menu opens when the card is let go.
        if (!drag.wasTouch()) onMenu(menuPoint(e));
      }}
    >
      <span className="step-tile" aria-hidden="true">
        <KindIcon card={card} />
      </span>
      <span className="step-words">
        <span className="step-title">
          {/* One inline run, so the name reads "When: Page published." without a gap a flex item adds. */}
          <span>
            <span className="visually-hidden">{`${t(kindKey(card))}: `}</span>
            {title}
            <span className="visually-hidden">{'. '}</span>
          </span>
          {dangerous && <span className="danger-word">{t('ruleChain.dangerous')}</span>}
          {count > 0 && (
            <span className="step-warning" aria-hidden="true">
              <IconPanelWarning size={SMALL_ICON_SIZE} />
              {count}
            </span>
          )}
        </span>
        {lead && <span className="step-lead">{lead} </span>}
        <span className={`step-line tone-${sentence.tone}`}>{sentence.text}</span>
        {count > 0 && <span className="visually-hidden">{`. ${t('ruleChain.problems', { count })}`}</span>}
      </span>
    </button>
  );
}

function AddStep({ chain, index, onAdd }: { chain: Chain; index: number; onAdd: (kind: AddKind) => void }) {
  const { t } = useTranslation();
  const whyId = useId();
  const kinds = kindsAfter(chain, index);
  if (kinds.length === 0) {
    return (
      <span className="chain-add">
        <span id={whyId} hidden>
          {t('ruleChain.chooseTypeFirst')}
        </span>
        <button
          type="button"
          className="add-step"
          aria-disabled="true"
          aria-label={t('ruleChain.addStep')}
          aria-describedby={whyId}
          title={t('ruleChain.chooseTypeFirst')}
        >
          <IconPlus size={SMALL_ICON_SIZE} />
        </button>
      </span>
    );
  }
  return (
    <span className="chain-add">
      <Menu
        label={t('ruleChain.addStepAfter', { place: index + 1 })}
        className="add-step"
        align="start"
        floating
        trigger={<IconPlus size={SMALL_ICON_SIZE} />}
      >
        {kinds.map((kind) => (
          <MenuItem key={kind} onClick={() => onAdd(kind)}>
            {t(`ruleChain.add_${kind}`)}
          </MenuItem>
        ))}
      </Menu>
    </span>
  );
}

/** What the menu of a card offers: the same as the heading row of its settings, and Change for the trigger. */
function CardMenuItems({
  chain,
  index,
  actions,
  onChange,
}: {
  chain: Chain;
  index: number;
  actions: StepActions;
  onChange: () => void;
}) {
  const { t } = useTranslation();
  if (chain.cards[index]?.kind === 'trigger') {
    return <MenuItem onClick={onChange}>{t('ruleChain.changeStep')}</MenuItem>;
  }
  return (
    <>
      <MenuItem disabled={!mayMove(chain, index, -1)} onClick={() => actions.move(index, -1)}>
        {t('ruleChain.moveUp')}
      </MenuItem>
      <MenuItem disabled={!mayMove(chain, index, 1)} onClick={() => actions.move(index, 1)}>
        {t('ruleChain.moveDown')}
      </MenuItem>
      <MenuItem disabled={!mayCopy(chain, index)} onClick={() => actions.copy(index)}>
        {t('ruleChain.copyStep')}
      </MenuItem>
      <MenuItem className="danger" onClick={() => actions.remove(index)}>
        {t('ruleChain.removeStep')}
      </MenuItem>
    </>
  );
}

export function Canvas({
  chain,
  names,
  problems,
  dangerous,
  selected,
  actions,
  onChange,
  onSelect,
  onSay,
  onFocus,
}: {
  chain: Chain;
  names: Names;
  problems: Problem[][];
  /** Which cards are dangerous steps, by their place in the chain. */
  dangerous: boolean[];
  selected: number | null;
  actions: StepActions;
  onChange: (chain: Chain) => void;
  onSelect: (index: number | null) => void;
  onSay: (words: string) => void;
  /** Puts the focus on a card once it is drawn. */
  onFocus: (key: string) => void;
}) {
  const { t } = useTranslation();
  const hintId = useId();
  const canvas = useRef<HTMLDivElement>(null);
  const picture = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLOListElement>(null);
  const ghost = useRef<HTMLDivElement>(null);
  const view = useCanvasControls(canvas, picture);
  const [menu, setMenu] = useState<{ key: string; at: ScreenPoint } | null>(null);

  const drag = useCardDrag({
    chain,
    canvas,
    list,
    ghost,
    onDrop: (from, slot) => {
      const card = chain.cards[from];
      actions.drop(from, slot);
      if (card) onFocus(card.key);
    },
    onSay,
    onMenu: (index, at) => {
      const card = chain.cards[index];
      if (card) setMenu({ key: card.key, at });
    },
  });
  const menuIndex = menu ? chain.cards.findIndex((card) => card.key === menu.key) : -1;
  const menuCard = chain.cards[menuIndex];
  const lifted = drag.drop?.from ?? -1;
  const landing = drag.drop && !drag.drop.refusal ? drag.drop.slot : -1;
  const liftedCard = chain.cards[lifted];

  const add = (index: number, kind: AddKind) => {
    const added = addAfter(chain, index, kind);
    onChange(added.chain);
    onSelect(added.index);
    onSay(t(`ruleChain.added_${kind}`));
  };
  const closeMenu = () => {
    if (menu) onFocus(menu.key);
    setMenu(null);
  };
  return (
    <div
      ref={canvas}
      className={`chain-canvas${drag.drop ? ' dragging' : ''}`}
      role="region"
      aria-label={t('ruleChain.canvas')}
      aria-describedby={hintId}
      tabIndex={0}
      {...view.handlers}
    >
      <span id={hintId} hidden>
        {t('ruleChain.canvasHint')}
      </span>
      <div ref={picture} className={`chain-zoom zoom-${view.zoom}`}>
        <ol ref={list} className="chain" aria-label={t('ruleChain.steps')}>
          {chain.cards.map((card, i) => (
            <li
              key={card.key}
              className={`chain-step${landing === i ? ' drop-before' : ''}${
                landing === chain.cards.length && i === chain.cards.length - 1 ? ' drop-after' : ''
              }`}
            >
              <StepCard
                card={card}
                index={i}
                chain={chain}
                names={names}
                problems={problems[i] ?? []}
                dangerous={dangerous[i] ?? false}
                selected={selected === i}
                lifted={lifted === i}
                drag={drag}
                onSelect={() => onSelect(i)}
                onMove={(delta) => {
                  actions.move(i, delta);
                  onFocus(card.key);
                }}
                onRemove={() => actions.remove(i)}
                onMenu={(at) => setMenu({ key: card.key, at })}
              />
              <AddStep chain={chain} index={i} onAdd={(kind) => add(i, kind)} />
            </li>
          ))}
        </ol>
      </div>
      <div className="chain-zoom-bar">
        <ZoomControl zoom={view.zoom} onChange={view.zoomTo} onFit={view.fit} />
      </div>
      {drag.drop && liftedCard && (
        <div ref={ghost} className="step-ghost" aria-hidden="true">
          <span className={`step-tile kind-${liftedCard.kind}`}>
            <KindIcon card={liftedCard} />
          </span>
          {t(titleKey(liftedCard))}
        </div>
      )}
      {menu && menuCard && (
        <ContextMenu
          label={t('ruleChain.cardMenu', { title: t(titleKey(menuCard)) })}
          at={menu.at}
          onClose={closeMenu}
        >
          <CardMenuItems
            chain={chain}
            index={menuIndex}
            actions={actions}
            onChange={() => onSelect(menuIndex)}
          />
        </ContextMenu>
      )}
    </div>
  );
}
