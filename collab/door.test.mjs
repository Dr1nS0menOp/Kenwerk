// SPDX-License-Identifier: Apache-2.0
// Who may pass the door of a document, and when the server may close it.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setTimeout as wait } from 'node:timers/promises';
import { createDoor } from './door.mjs';

const allow = async (_page, ticket) => ({ ticket: `${ticket}+` });

/** Follows a promise, so a test can say that it is still waiting. */
function follow(promise) {
  const followed = { done: false };
  followed.answer = promise.then((answer) => {
    followed.done = true;
    return answer;
  });
  return followed;
}

test('a browser that may not in is not on its way', async () => {
  const door = createDoor();
  assert.equal(await door.admit('page', 'socket', 'ticket', async () => null), null);
  assert.equal(door.someoneIsOnTheirWay('page'), false);
});

test('a browser that was let through is on its way until it is connected', async () => {
  const door = createDoor();
  await door.admit('page', 'one', 'ticket', allow);
  await door.admit('page', 'two', 'ticket', allow);
  door.arrived('page', 'one');
  assert.equal(door.someoneIsOnTheirWay('page'), true);
  door.arrived('page', 'two');
  assert.equal(door.someoneIsOnTheirWay('page'), false);
});

test('a browser that never came is forgotten after thirty seconds', async () => {
  let clock = 0;
  const door = createDoor(() => clock);
  await door.admit('page', 'socket', 'ticket', allow);
  clock = 29_999;
  assert.equal(door.someoneIsOnTheirWay('page'), true);
  clock = 30_000;
  assert.equal(door.someoneIsOnTheirWay('page'), false);
});

test('a browser whose socket closed is on its way to no page', async () => {
  const door = createDoor();
  await door.admit('page', 'one', 'ticket', allow);
  await door.admit('other', 'one', 'ticket', allow);
  await door.admit('other', 'two', 'ticket', allow);
  door.left('one');
  assert.equal(door.someoneIsOnTheirWay('page'), false);
  assert.equal(door.someoneIsOnTheirWay('other'), true);
});

test('a browser that closed while the API was asked, or at the door, is not let through', async () => {
  const door = createDoor();
  let isOpen = true;
  const open = await door.close('page');
  const waiting = door.admit('page', 'socket', 'ticket', allow, () => isOpen);
  await wait(5);
  isOpen = false;
  open();
  assert.equal(await waiting, null);
  assert.equal(door.someoneIsOnTheirWay('page'), false);
});

test('a load that failed turns away who waited for it, and nobody who comes later', async () => {
  const door = createDoor();
  await door.admit('page', 'one', 'ticket', allow);
  await door.admit('page', 'two', 'ticket', allow);
  door.turnedAway('page');
  // They may still start a load of their own in this step.
  assert.equal(door.someoneIsOnTheirWay('page'), true);
  await door.admit('page', 'three', 'ticket', allow);
  await wait(5);
  assert.equal(door.someoneIsOnTheirWay('page'), true);
  door.arrived('page', 'three');
  assert.equal(door.someoneIsOnTheirWay('page'), false);
});

test('a browser waits at a closed door and is asked again with its new ticket', async () => {
  const door = createDoor();
  const open = await door.close('page');
  const tickets = [];
  const waiting = follow(
    door.admit('page', 'socket', 'ticket', async (page, ticket) => {
      tickets.push(ticket);
      return allow(page, ticket);
    }),
  );
  await wait(5);
  assert.equal(waiting.done, false);
  assert.equal(door.someoneIsOnTheirWay('page'), false);
  open();
  assert.deepEqual(await waiting.answer, { ticket: 'ticket++' });
  assert.deepEqual(tickets, ['ticket', 'ticket+']);
});

test('a browser whose right ended while it waited stays out', async () => {
  const door = createDoor();
  const open = await door.close('page');
  const answers = [{ ticket: 'new' }, null];
  const waiting = follow(door.admit('page', 'socket', 'ticket', async () => answers.shift()));
  await wait(5);
  open();
  assert.equal(await waiting.answer, null);
  assert.equal(door.someoneIsOnTheirWay('page'), false);
});

test('a door that closed while the API was asked keeps the browser out', async () => {
  const door = createDoor();
  let answer;
  const waiting = follow(door.admit('page', 'socket', 'ticket', () => new Promise((resolve) => (answer = resolve))));
  const open = await door.close('page');
  answer({ ticket: 'new' });
  await wait(5);
  assert.equal(waiting.done, false);
  open();
  await wait(5);
  answer({ ticket: 'newer' });
  assert.deepEqual(await waiting.answer, { ticket: 'newer' });
});

test('the door of one page does not hold up another', async () => {
  const door = createDoor();
  await door.close('page');
  assert.deepEqual(await door.admit('other', 'socket', 'ticket', allow), { ticket: 'ticket+' });
});

test('three who close the same door go one after the other', async () => {
  const door = createDoor();
  const order = [];
  const pass = async (who) => {
    const open = await door.close('page');
    order.push(`${who} in`);
    await wait(2);
    order.push(`${who} out`);
    open();
  };
  await Promise.all([pass('a'), pass('b'), pass('c')]);
  assert.deepEqual(order, ['a in', 'a out', 'b in', 'b out', 'c in', 'c out']);
});
