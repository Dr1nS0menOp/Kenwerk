// SPDX-License-Identifier: Apache-2.0
// Keeps browsers out of a shared document while the server loads or replaces it (spec 105, D105).

/**
 * How long a browser that was let through counts as on its way at most. It is normally connected at
 * once, and `left` and `turnedAway` tell of one that never will be.
 */
const ON_ITS_WAY_MS = 30_000;

export function createDoor(now = () => Date.now()) {
  /** Per document whose door is closed: a promise that ends when it opens. */
  const closed = new Map();
  /** Per document: the sockets let through and not connected yet, with when that was. */
  const onTheirWay = new Map();

  /**
   * Asks `authorize` whether a browser may in, and lets it through once the door is open. Rights can
   * end while it waits, so it is asked again after every wait. Answers what `authorize` answered, or
   * null for a browser that left meanwhile.
   */
  async function admit(documentName, socketId, ticket, authorize, isOpen = () => true) {
    let current = ticket;
    for (;;) {
      const answer = await authorize(documentName, current);
      if (!answer || !isOpen(socketId)) return null;
      const opened = closed.get(documentName);
      if (!opened) {
        // In the same step as the look at the door, so nobody closes it in between unseen.
        if (!onTheirWay.has(documentName)) onTheirWay.set(documentName, new Map());
        onTheirWay.get(documentName).set(socketId, now());
        return answer;
      }
      await opened;
      current = answer.ticket;
    }
  }

  /** A browser is connected, or gone. */
  function arrived(documentName, socketId) {
    const sockets = onTheirWay.get(documentName);
    sockets?.delete(socketId);
    if (sockets?.size === 0) onTheirWay.delete(documentName);
  }

  /** A socket closed, whatever documents its browser was on its way to. */
  function left(socketId) {
    for (const documentName of [...onTheirWay.keys()]) arrived(documentName, socketId);
  }

  /**
   * The load of a document failed for every browser that waited for it. They are taken off a moment
   * later: one that was let through just now starts a load of its own first, which can be seen too.
   */
  function turnedAway(documentName) {
    const waiting = [...(onTheirWay.get(documentName)?.keys() ?? [])];
    setImmediate(() => waiting.forEach((socketId) => arrived(documentName, socketId)));
  }

  function someoneIsOnTheirWay(documentName) {
    for (const [socketId, since] of [...(onTheirWay.get(documentName) ?? [])]) {
      if (now() - since >= ON_ITS_WAY_MS) arrived(documentName, socketId);
    }
    return onTheirWay.has(documentName);
  }

  /** Closes the door, after whoever closed it before opened it. Answers the function that opens it. */
  async function close(documentName) {
    while (closed.has(documentName)) await closed.get(documentName);
    let open;
    closed.set(
      documentName,
      new Promise((resolve) => {
        open = () => {
          closed.delete(documentName);
          resolve();
        };
      }),
    );
    return open;
  }

  return { admit, arrived, left, turnedAway, close, someoneIsOnTheirWay };
}
