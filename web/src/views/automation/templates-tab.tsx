// SPDX-License-Identifier: Apache-2.0
// The Templates tab (PLT-121 to PLT-124): a tinted band, a search and filters, and the library in
// sections, one per category, each a grid of equal cards. A card is one link that opens the
// template in the editor; with the form (no cards of rules) it makes the rule first.
import { useTranslation } from 'react-i18next';
import { useCapabilities } from '../../capabilities';
import { useListAddress } from '../../components/list-address';
import { Link } from '../../router';
import { ToolRow } from '../../components/tool-row';
import { choiceFilter, type ToolFilter } from '../../components/tool-row-model';
import { IconAutomation, IconStatus } from '../../components/icons';
import { whereBase, type Where } from './automation-where';
import { useStartRule } from './start-rule';
import { iconOf } from './tile-icons';
import {
  CATEGORIES,
  LIBRARY,
  availableTemplates,
  cardTiles,
  narrowTemplates,
  sectionsOf,
  templateLink,
  type LibraryTemplate,
} from './templates-model';

const TILE_ICON = 18;
const FILTER_ICON = 16;

function useTemplateWords() {
  const { t } = useTranslation();
  const trigger = (kind: string) => t(`rules2.trigger_${kind.replace('.', '_')}`);
  return {
    name: (key: string) => t(`rules2.template_${key}`),
    help: (key: string) => t(`rules2.templateHelp_${key}`),
    trigger,
    /**
     * What a screen reader hears of a card: its name and the line it shows, so the name holds the
     * words that are seen, then when it starts and what it then does (PLT-123).
     */
    card: (template: LibraryTemplate) =>
      t('automation.cardName', {
        name: t(`rules2.template_${template.key}`),
        help: t(`rules2.templateHelp_${template.key}`),
        trigger: trigger(template.trigger),
        actions: template.actions.map((action) => t(`rules2.action_${action}`)).join(', '),
      }),
  };
}

function TemplateCard({ template, where }: { template: LibraryTemplate; where: Where }) {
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

function useTemplateFilters(offered: LibraryTemplate[]): ToolFilter[] {
  const { t } = useTranslation();
  const words = useTemplateWords();
  const categories = CATEGORIES.filter((category) =>
    offered.some((template) => template.category === category),
  );
  const triggers = [...new Set(offered.map((template) => template.trigger))];
  return [
    choiceFilter({
      param: 'category',
      label: t('automation.category'),
      icon: <IconStatus size={FILTER_ICON} />,
      place: 'row',
      values: categories,
      name: (category) => t(`automation.category_${category}`),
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
}

export function TemplatesTab({ where }: { where: Where }) {
  const { t } = useTranslation();
  const capabilities = useCapabilities();
  const { params } = useListAddress();
  const words = useTemplateWords();
  const offered = availableTemplates(LIBRARY, capabilities);
  const filters = useTemplateFilters(offered);
  const shown = narrowTemplates(
    offered,
    {
      q: params.get('q') ?? '',
      category: params.get('category') ?? '',
      trigger: params.get('trigger') ?? '',
    },
    words.name,
  );
  return (
    <>
      <section className="template-band">
        <h2>{t('automation.templatesTitle')}</h2>
        <p>{t('automation.templatesLead')}</p>
      </section>
      <ToolRow
        label={t('automation.findTemplates')}
        search={{ label: t('automation.searchTemplates'), placeholder: t('automation.searchTemplates') }}
        filters={filters}
      />
      {shown.length === 0 && <p className="muted">{t('automation.noTemplateFits')}</p>}
      {sectionsOf(shown).map((section) => (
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
