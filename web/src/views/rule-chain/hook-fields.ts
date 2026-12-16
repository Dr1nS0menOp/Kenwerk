// SPDX-License-Identifier: Apache-2.0
// The fields of the body of a signed call that later steps may write (spec 121, AU9, PLT-181).
// Pure, so each rule is tested; the server's check judges the names and paths.
import { MAX_BODY_FIELDS, type BodyField } from '../rule-definition';

/** The placeholder a step writes to take the value of a field. */
export function placeholderOf(field: BodyField): string {
  return `{hook.${field.name}}`;
}

/** The fields with an empty row after them, while the rule takes another. */
export function withNewField(fields: BodyField[]): BodyField[] {
  return fields.length < MAX_BODY_FIELDS ? [...fields, { name: '', path: '' }] : fields;
}

/** The fields with one replaced, the others in their places. */
export function withField(fields: BodyField[], at: number, next: BodyField): BodyField[] {
  return fields.map((field, i) => (i === at ? next : field));
}

/** The fields without one; an empty list is no fields at all, which the server leaves out. */
export function withoutField(fields: BodyField[], at: number): BodyField[] | undefined {
  const rest = fields.filter((_, i) => i !== at);
  return rest.length > 0 ? rest : undefined;
}
