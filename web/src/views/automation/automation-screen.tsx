// SPDX-License-Identifier: Apache-2.0
// The Automation screen (spec 121): the head with Create rule and More, and four tabs that each
// have an address of their own: Rules, Run log, Templates and Usage. The space's settings and the
// administration show the same screen; only where it stands differs (PLT-105 to PLT-108).
import { useTranslation } from 'react-i18next';
import { useCapabilities } from '../../capabilities';
import { ExperimentalOff } from '../../components/experimental-off';
import { Tabs } from '../../components/tabs';
import { navigate } from '../../router';
import { AutomationHead } from './automation-head';
import { TABS, tabAddress, type AutomationTab } from './automation-model';
import { whereBase, type Where } from './automation-where';
import { RulesTab } from './rules-tab';
import { RunLogTab } from './run-log-tab';
import { TemplatesTab } from './templates-tab';
import { UsageTab } from './usage-tab';

const PANEL_ID = 'automation-panel';

function TabContent({ tab, where }: { tab: AutomationTab; where: Where }) {
  switch (tab) {
    case 'runs':
      return <RunLogTab where={where} />;
    case 'templates':
      return <TemplatesTab where={where} />;
    case 'usage':
      return <UsageTab where={where} />;
    default:
      return <RulesTab where={where} />;
  }
}

export function AutomationScreen({ where, tab }: { where: Where; tab: AutomationTab }) {
  const { t } = useTranslation();
  const capabilities = useCapabilities();
  if (!capabilities.automation) return <ExperimentalOff />;
  return (
    <>
      <AutomationHead where={where} />
      <Tabs
        label={t('automation.tabsLabel')}
        panel={PANEL_ID}
        tabs={TABS}
        current={tab}
        name={(name) => t(`automation.tab_${name}`)}
        onChange={(next) => navigate(tabAddress(whereBase(where), next))}
      />
      <div id={PANEL_ID} role="tabpanel" aria-labelledby={`${PANEL_ID}-tab-${tab}`}>
        <TabContent tab={tab} where={where} />
      </div>
    </>
  );
}
