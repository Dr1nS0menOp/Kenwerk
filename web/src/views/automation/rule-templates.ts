// SPDX-License-Identifier: Apache-2.0
// The templates a rule may start from, as the server lists them (spec 127, wave AT1; PLT-190): one
// catalogue for the screen, the API and MCP. The words of each template are in the file of texts.
import { queryOptions } from '@tanstack/react-query';
import { api } from '../../api';
import type { Definition } from '../rule-definition';

/** One choice a template leaves to the person, and the kind of value it takes. */
export interface TemplateChoice {
  name: string;
  kind: 'text' | 'label' | 'id' | 'ids' | 'days';
  /** What the choice is about, in a word the screen translates: a label, a group, a page. */
  about: string;
  optional: boolean;
}

/** A template as `GET /rule-templates` lists it. */
export interface RuleTemplate {
  key: string;
  section: string;
  /** English, for clients without a screen; the screen reads its own words by the key. */
  title: string;
  description: string;
  trigger: string;
  /** The type of every step, inside a For each step too. */
  steps: string[];
  /** Worked out from the steps by the server (PLT-177). */
  dangerous: boolean;
  tools: string[];
  /** The capability of the installation the template cannot work without; empty for none. */
  needs: string;
  choices: TemplateChoice[];
  /** The rule as it starts, with each choice still open left blank. */
  definition: Definition;
}

export interface RuleTemplates {
  /** The sections in the order the gallery draws them. */
  sections: string[];
  templates: RuleTemplate[];
}

/** Which rules a gallery starts: those of a space, or those of the instance. */
export type TemplateScope = 'space' | 'instance';

/** The list of templates of a place. The catalogue is a constant of the binary, so it is read once. */
export function ruleTemplatesQuery(scope: TemplateScope) {
  return queryOptions({
    queryKey: ['rule-templates', scope],
    queryFn: () => api.get<RuleTemplates>(`/rule-templates?scope=${scope}`),
    staleTime: Infinity,
  });
}
