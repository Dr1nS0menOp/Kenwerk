// SPDX-License-Identifier: Apache-2.0

/** What Administration shows of the example space (spec 104). */
export interface ExampleState {
  automatic: boolean;
  locked: { setting: string; source: string } | null;
  decided: boolean;
  space: { id: string; key: string; name: string } | null;
  made_at: string | null;
  by_itself: boolean;
  removed_at: string | null;
  people: number;
}

/** The actions of the section that fit the state, and only those. */
export interface ExampleActions {
  add: boolean;
  remove: boolean;
}

/**
 * Add makes the space, which needs its key free, so it is offered while no space exists. Remove
 * deletes what exists: the space, or the example people a space deleted by hand left behind.
 */
export function exampleActions(state: Pick<ExampleState, 'space' | 'people'>): ExampleActions {
  return { add: state.space === null, remove: state.space !== null || state.people > 0 };
}
