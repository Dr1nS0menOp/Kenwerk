// SPDX-License-Identifier: Apache-2.0
import { PersonName } from './person';

/**
 * Who did an event of an audit log. Only a person is looked up: a part of the system, such as the
 * worker, has an id too, and no person goes with it.
 */
export function AuditActor({ type, id, name }: { type: string; id?: string; name: string }) {
  if (type === 'user' && id) return <PersonName id={id} name={name} />;
  return <>{name}</>;
}
