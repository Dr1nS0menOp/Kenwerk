// SPDX-License-Identifier: Apache-2.0
// The Templates tab (PLT-121 to PLT-124): a tinted band, a search and filters, and the library in
// sections, one per category, each a grid of equal cards. A card is one link that opens the
// template in the editor; with the form (no cards of rules) it makes the rule first.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useCapabilities } from '../../capabilities';
import { useListAddress } from '../../components/list-address';
import { Link } from '../../router';
import { ToolRow } from '../../components/tool-row';
import { choiceFilter, type ToolFilter } from '../../components/tool-row-model';
import { IconAutomation, IconSettings, IconStatus } from '../../components/icons';
import { ErrorNote, Loading } from '../../components/ui';
import { whereBase, type Where } from './automation-where';
import { ruleTemplatesQuery } from './rule-templates';
import { useStartRule } from './start-rule';
import { iconOf } from './tile-icons';
import {
  availableTemplates,
  cardTiles,
  libraryOf,
  narrowTemplates,
  sectionsOf,
  templateLink,
  toolsOf,
  type LibraryTemplate,
} from './templates-model';

const TILE_ICON = 18;
const FILTER_ICON = 16;
/** The parameters of the address that narrow the library: the search and the three filters. */
const TEMPLATE_PARAMS = ['q', 'category', 'trigger', 'tool'] as const;

function useTemplateWords() {
  const { t } = useTranslation();
  const trigger = (kind: string) => t(`rules2.trigger_${kind.replace('.', '_')}`);
  const step = (type: string) => t(`rules2.action_${type}`);
  return {
    name: (key: string) => t(`rules2.template_${key}`),
    help: (key: string) => t(`rules2.templateHelp_${key}`),
    trigger,
    /**
     * What a screen reader hears of a card: its name and the line it shows, so the name holds the
     * words that are seen, then when it starts and what it then does, and that it is dangerous
     * when the word is on the card (PLT-123, PLT-194).
     */
    card: (template: LibraryTemplate) =>
      t(template.dangerous ? 'automation.cardNameDangerous' : 'automation.cardName', {
        name: t(`rules2.template_${template.key}`),
        help: t(`rules2.templateHelp_${template.key}`),
        trigger: trigger(template.trigger),
        actions: template.actions.map(step).join(', '),
      }),
    /** The words the search reads: the title, the line, the trigger and every step (PLT-192). */
    searchable: (template: LibraryTemplate) =>
      [
        t(`rules2.template_${template.key}`),
        t(`rules2.templateHelp_${template.key}`),
        trigger(template.trigger),
        ...template.steps.map(step),
      ].join(' '),
  };
}

function TemplateCard({ template, where }: { template: LibraryTemplate; where: Where }) {
  const { t } = useTranslation();
  const words = useTemplateWords();
  const { start, cards } = useStartRule(where);
  const face = (
    <>
      <span className="card-tiles" aria-hidden="true">
        {cardTiles(template).map((tile) => {
          const Icon = iconOf(tile);
          return (
            <span key={`${tile.kind}-${tile.type}`} className={`card-tile ${tile.kind}`}>
              <Icon size={TILE_ICON} />
            </span>
          );
        })}
      </span>
      <span className="card-title">{words.name(template.key)}</span>{' '}
      <span className="card-help">{words.help(template.key)}</span>
      {template.dangerous && (
        <>
          {' '}
          <span className="danger-word" aria-hidden="true">
            {t('ruleChain.dangerous')}
          </span>
        </>
      )}
    </>
  );
  if (cards) {
    return (
      <Link
        className="template-card"
        href={templateLink(whereBase(where), template.key)}
        aria-label={words.card(template)}
      >
        {face}
      </Link>
    );
  }
  return (
    <button
      type="button"
      className="template-card"
      aria-label={words.card(template)}
      onClick={() => start(template.key)}
    >
      {face}
    </button>
  );
}

function useTemplateFilters(offered: LibraryTemplate[], order: string[]): ToolFilter[] {
  const { t } = useTranslation();
  const words = useTemplateWords();
  const sections = order.filter((section) => offered.some((template) => template.category === section));
  const triggers = [...new Set(offered.map((template) => template.trigger))];
  const tools = toolsOf(offered);
  const filters = [
    choiceFilter({
      param: 'category',
      label: t('automation.category'),
      icon: <IconStatus size={FILTER_ICON} />,
      place: 'row',
      values: sections,
      name: (section) => t(`automation.category_${section}`),
    }),
    choiceFilter({
      param: 'trigger',
      label: t('rules2.trigger'),
      icon: <IconAutomation size={FILTER_ICON} />,
      place: 'row',
      values: triggers,
      name: words.trigger,
    }),
  ];
  // A filter with one value would only repeat the page, so the tool filter waits for a second tool.
  if (tools.length > 1) {
    filters.push(
      choiceFilter({
        param: 'tool',
        label: t('automation.tool'),
        icon: <IconSettings size={FILTER_ICON} />,
        place: 'row',
        values: tools,
        name: (tool) => t(`automation.tool_${tool}`),
      }),
    );
  }
  return filters;
}

export function TemplatesTab({ where }: { where: Where }) {
  const { t } = useTranslation();
  const capabilities = useCapabilities();
  const { params, clear } = useListAddress();
  // The search field keeps its own text, so a new key makes it start again from the emptied address.
  const [clears, setClears] = useState(0);
  const clearSearch = () => {
    clear(TEMPLATE_PARAMS);
    setClears((n) => n + 1);
  };
  const words = useTemplateWords();
  const catalogue = useQuery(ruleTemplatesQuery(where.kind === 'space' ? 'space' : 'instance'));
  const library = libraryOf(catalogue.data?.templates ?? []);
  const order = catalogue.data?.sections ?? [];
  const offered = availableTemplates(library, capabilities);
  const filters = useTemplateFilters(offered, order);
  const shown = narrowTemplates(
    offered,
    {
      q: params.get('q') ?? '',
      category: params.get('category') ?? '',
      trigger: params.get('trigger') ?? '',
      tool: params.get('tool') ?? '',
    },
    words.searchable,
  );
  return (
    <>
      <section className="template-band">
        <h2>{t('automation.templatesTitle')}</h2>
        <p>{t('automation.templatesLead')}</p>
      </section>
      <ToolRow
        key={clears}
        label={t('automation.findTemplates')}
        search={{ label: t('automation.searchTemplates'), placeholder: t('automation.searchTemplates') }}
        filters={filters}
      />
      <ErrorNote error={catalogue.error} />
      {catalogue.isPending && <Loading />}
      {catalogue.data && shown.length === 0 && (
        <p className="muted">
          {t('automation.noTemplateFits')}{' '}
          <button type="button" onClick={clearSearch}>
            {t('automation.clearTemplateSearch')}
          </button>
        </p>
      )}
      {sectionsOf(shown, order).map((section) => (
        <section key={section.category} aria-labelledby={`templates-${section.category}`}>
          <h3 id={`templates-${section.category}`}>{t(`automation.category_${section.category}`)}</h3>
          <ul className="template-grid">
            {section.templates.map((template) => (
              <li key={template.key}>
                <TemplateCard template={template} where={where} />
              </li>
            ))}
          </ul>
        </section>
      ))}
    </>
  );
}
