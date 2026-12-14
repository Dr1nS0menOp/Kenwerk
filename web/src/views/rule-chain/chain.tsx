// SPDX-License-Identifier: Apache-2.0
// The canvas of a rule (PLT-134 to PLT-142, PLT-165 to PLT-167): the steps as an ordered list of
// cards joined by lines, an add button after each, and the zoom. A card is removed with Delete
// or from its menu, dragged to another place, and moved by Alt with an arrow key as well, so
// dragging is never the only way (WCAG 2.5.7).
import type { TFunction } from 'i18next';
import { useId, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ContextMenu, type ScreenPoint } from '../../components/context-menu';
import {
  IconAction,
  IconAutomation,
  IconCondition,
  IconForEach,
  IconPanelWarning,
  IconPlus,
} from '../../components/icons';
import { Menu, MenuItem } from '../../components/menu';
import { ZoomControl } from '../../components/zoom-control';
import type { Problem } from '../rule-definition';
import {
  addAfter,
  afterFind,
  armOf,
  blockEnd,
  isForEach,
  isInArm,
  isPlaceholder,
  kindsAfter,
  mayCopy,
  type AddKind,
  type Card,
  type Chain,
  type Depth,
} from './chain-model';
import { mayMove } from './chain-moves';
import { actsOnPage, cardSentence, kindKey, lookOf, titleKey, type Names } from './sentences';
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
      return isForEach(card) ? <IconForEach size={size} /> : <IconAction size={size} />;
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
  // The steps of an arm act on the page of each item, never on the pages a Find pages step found.
  const lead =
    !isInArm(card) && afterFind(chain, index) && actsOnPage(card) ? t('ruleChain.onEachFound') : '';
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
      className={`step-card kind-${lookOf(card)}${selected ? ' selected' : ''}${count > 0 ? ' needs' : ''}${lifted ? ' lifted' : ''}`}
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
            {isInArm(card) && <span className="visually-hidden">{`${t('ruleChain.insideArm')}. `}</span>}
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

/** The For each step that holds the card at an index, or that is the card itself. */
function ownerOf(chain: Chain, index: number): { head: Card; headIndex: number } | null {
  const card = chain.cards[index];
  if (!card) return null;
  const key = isForEach(card) ? card.key : armOf(card);
  const headIndex = chain.cards.findIndex((c) => c.key === key);
  const head = chain.cards[headIndex];
  return head ? { head, headIndex } : null;
}

/**
 * What the add button after a card says to a screen reader. On the main line it counts steps; in
 * an arm it names the For each step it adds to; below a block it names the block it follows.
 */
function addLabel(t: TFunction, chain: Chain, index: number, depth: Depth): string {
  const owner = ownerOf(chain, index);
  const card = chain.cards[index];
  if (!owner || !card || (depth === 'top' && !isInArm(card) && !isForEach(card))) {
    return t('ruleChain.addStepAfter', { place: index + 1 });
  }
  const title = t(titleKey(owner.head));
  if (depth === 'top') return t('ruleChain.addStepBelow', { title });
  return isForEach(card)
    ? t('ruleChain.addStepInside', { title })
    : t('ruleChain.addStepInsideAfter', { place: index - owner.headIndex, title });
}

function AddStep({
  chain,
  index,
  depth,
  onAdd,
}: {
  chain: Chain;
  index: number;
  depth: Depth;
  onAdd: (kind: AddKind) => void;
}) {
  const { t } = useTranslation();
  const whyId = useId();
  const kinds = kindsAfter(chain, index, depth);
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
        label={addLabel(t, chain, index, depth)}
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

/** Where a dragged step would land, for the line that shows it. */
interface Landing {
  slot: number;
  depth: Depth;
}

/** The classes of the list item of a card: its place in an arm, and the line of a drop before or after it. */
function rowClass(chain: Chain, index: number, landing: Landing | null): string {
  const last = chain.cards.length - 1;
  let line = '';
  if (landing?.slot === index) line = ' drop-before';
  else if (landing?.slot === chain.cards.length && index === last) line = ' drop-after';
  return `chain-step${line}${line && landing?.depth === 'arm' ? ' drop-in-arm' : ''}`;
}

/**
 * One item of the chain: the card and its add button. A For each step also has the head of its
 * arm, with a button that adds the first step inside it; a step of the arm has its own button
 * inside the arm, and the last of them has the one below the whole block on the main line.
 */
function ChainItem({
  chain,
  index,
  className,
  children,
  onAdd,
}: {
  chain: Chain;
  index: number;
  className: string;
  children: ReactNode;
  onAdd: (depth: Depth, kind: AddKind) => void;
}) {
  const { t } = useTranslation();
  const card = chain.cards[index];
  if (!card) return null;
  const next = chain.cards[index + 1];
  const add = (depth: Depth) => (
    <AddStep chain={chain} index={index} depth={depth} onAdd={(kind) => onAdd(depth, kind)} />
  );
  if (isInArm(card)) {
    const endsArm = !next || armOf(next) !== armOf(card);
    return (
      <li className={className}>
        <div className={`arm-part${endsArm ? ' ends' : ''}`}>
          {children}
          {add('arm')}
        </div>
        {endsArm && add('top')}
      </li>
    );
  }
  if (!isForEach(card) || isPlaceholder(card)) {
    return (
      <li className={className}>
        {children}
        {add('top')}
      </li>
    );
  }
  const hasSteps = next !== undefined && armOf(next) === card.key;
  return (
    <li className={className}>
      {children}
      <div
        className={`arm-head${hasSteps ? ' has-steps' : ''}`}
        role="group"
        data-arm-box={card.key}
        aria-label={t('ruleChain.arm', { title: t(titleKey(card)) })}
      >
        <span className="arm-tag">{t('ruleChain.kind.for_each')}</span>
        {!hasSteps && <span className="arm-empty">{t('ruleChain.forEach.armEmpty')}</span>}
        {add('arm')}
      </div>
      {!hasSteps && add('top')}
    </li>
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
    onDrop: (from, slot, depth) => {
      const card = chain.cards[from];
      actions.drop(from, slot, depth);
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
  // A For each step is lifted with its arm.
  const liftedEnd = lifted < 0 ? -1 : blockEnd(chain, lifted);
  const landing: Landing | null =
    drag.drop && !drag.drop.refusal ? { slot: drag.drop.slot, depth: drag.drop.depth } : null;
  const liftedCard = chain.cards[lifted];

  const add = (index: number, depth: Depth, kind: AddKind) => {
    const added = addAfter(chain, index, kind, depth);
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
            <ChainItem
              key={card.key}
              chain={chain}
              index={i}
              className={rowClass(chain, i, landing)}
              onAdd={(depth, kind) => add(i, depth, kind)}
            >
              <StepCard
                card={card}
                index={i}
                chain={chain}
                names={names}
                problems={problems[i] ?? []}
                dangerous={dangerous[i] ?? false}
                selected={selected === i}
                lifted={i >= lifted && i < liftedEnd}
                drag={drag}
                onSelect={() => onSelect(i)}
                onMove={(delta) => {
                  actions.move(i, delta);
                  onFocus(card.key);
                }}
                onRemove={() => actions.remove(i)}
                onMenu={(at) => setMenu({ key: card.key, at })}
              />
            </ChainItem>
          ))}
        </ol>
      </div>
      <div className="chain-zoom-bar">
        <ZoomControl zoom={view.zoom} onChange={view.zoomTo} onFit={view.fit} />
      </div>
      {drag.drop && liftedCard && (
        <div ref={ghost} className="step-ghost" aria-hidden="true">
          <span className={`step-tile kind-${lookOf(liftedCard)}`}>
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
