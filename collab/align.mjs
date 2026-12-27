// SPDX-License-Identifier: Apache-2.0
// Finds which entries of an old list are the same entries in a new one. Every rule looks only
// between the pairs that the rules before it found, so a strict rule goes first. The work grows with
// the length of the lists and not with their product: the service does nothing else meanwhile.

/** How far one entry looks for its partner under a rule that compares entries one by one. */
const LOOKAHEAD = 50;

/**
 * Pairs [old position, new position], in order and without crossings. A rule gets the two parts
 * between earlier pairs, and answers pairs of positions within them.
 */
export function align(olds, news, rules) {
  let pairs = [];
  for (const rule of rules) {
    const found = [];
    let oldFrom = 0;
    let newFrom = 0;
    for (const [oldAt, newAt] of [...pairs, [olds.length, news.length]]) {
      if (oldAt > oldFrom && newAt > newFrom) {
        const inside = rule(olds.slice(oldFrom, oldAt), news.slice(newFrom, newAt));
        for (const [o, n] of inside) found.push([oldFrom + o, newFrom + n]);
      }
      found.push([oldAt, newAt]);
      oldFrom = oldAt + 1;
      newFrom = newAt + 1;
    }
    found.pop(); // the end of both lists, which is no pair
    pairs = found;
  }
  return pairs;
}

/** A rule for entries with the same key: those at both ends, and between them those that occur once. */
export function byKey(keyOf) {
  return (olds, news) => {
    const oldKeys = olds.map(keyOf);
    const newKeys = news.map(keyOf);
    const shortest = Math.min(olds.length, news.length);
    let head = 0;
    while (head < shortest && oldKeys[head] === newKeys[head]) head++;
    let tail = 0;
    while (tail < shortest - head && oldKeys.at(-1 - tail) === newKeys.at(-1 - tail)) tail++;
    const pairs = Array.from({ length: head }, (_, at) => [at, at]);
    const between = uniquePairs(
      oldKeys.slice(head, oldKeys.length - tail),
      newKeys.slice(head, newKeys.length - tail),
    );
    for (const [o, n] of between) pairs.push([head + o, head + n]);
    for (let left = tail; left > 0; left--) pairs.push([olds.length - left, news.length - left]);
    return pairs;
  };
}

/** A rule for entries that match one by one: each new entry takes the first old one still free. */
export function byMatch(matches) {
  return (olds, news) => {
    const pairs = [];
    let from = 0;
    news.forEach((entry, n) => {
      const until = Math.min(olds.length, from + LOOKAHEAD);
      for (let o = from; o < until; o++) {
        if (!matches(olds[o], entry)) continue;
        pairs.push([o, n]);
        from = o + 1;
        return;
      }
    });
    return pairs;
  };
}

/** The place of every key that occurs once. */
function placesOfUnique(keys) {
  const places = new Map();
  keys.forEach((key, at) => places.set(key, places.has(key) ? null : at));
  return places;
}

function uniquePairs(oldKeys, newKeys) {
  const oldPlaces = placesOfUnique(oldKeys);
  const newPlaces = placesOfUnique(newKeys);
  const pairs = [];
  newKeys.forEach((key, n) => {
    const o = oldPlaces.get(key);
    if (typeof o === 'number' && newPlaces.get(key) === n) pairs.push([o, n]);
  });
  return longestRising(pairs);
}

/** The longest part of the pairs whose old positions only go up; the new positions already do. */
function longestRising(pairs) {
  const ends = []; // ends[k]: the pair with the lowest old position that ends a chain of k + 1
  const before = new Array(pairs.length);
  pairs.forEach(([o], at) => {
    let low = 0;
    let high = ends.length;
    while (low < high) {
      const middle = (low + high) >> 1;
      if (pairs[ends[middle]][0] < o) low = middle + 1;
      else high = middle;
    }
    before[at] = ends[low - 1];
    ends[low] = at;
  });
  const chain = [];
  for (let at = ends.at(-1); at !== undefined; at = before[at]) chain.push(pairs[at]);
  return chain.reverse();
}
