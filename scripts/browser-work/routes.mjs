// SPDX-License-Identifier: Apache-2.0
// The one way a request address becomes a route: identifiers and space keys turn into placeholders and
// only the names of query parameters stay. The browser sessions (sessions.mjs) and the k6 test
// (scripts/stress/load.js) both name a route with routeOf, so their counts can be laid side by side.
// It uses nothing of Node and nothing of k6, so both can import it.

const UUID = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;
const API_PREFIX = "/api/";

/**
 * routeOf names the route of a request: `GET /api/v1/pages/{id}`, `GET /api/v1/search/quick?q`.
 * The address may be a path or a whole URL.
 */
export function routeOf(method, address) {
  const queryAt = address.indexOf("?");
  const withoutQuery = (queryAt < 0 ? address : address.slice(0, queryAt)).replace(/^[a-z]+:\/\/[^/]+/i, "");
  const query = queryAt < 0 ? "" : address.slice(queryAt + 1).split("#")[0];
  let path = withoutQuery.replace(UUID, "{id}");
  if (path.startsWith("/assets/")) path = "/assets/*";
  else if (!path.startsWith(API_PREFIX)) path = path.replace(/^\/spaces\/[^/]+/, "/spaces/{key}");
  const names = [...new Set(query.split("&").filter(Boolean).map((pair) => pair.split("=")[0]))].sort();
  return `${method} ${path}${names.length ? `?${names.join("&")}` : ""}`;
}

/** isApiRoute tells the routes of the HTTP API from those of the app's own files. */
export function isApiRoute(route) {
  return route.split(" ")[1].startsWith(API_PREFIX);
}

/**
 * routeTag turns a route into a value for a k6 tag and a threshold name, which cannot hold braces or
 * a space: `GET /api/v1/pages/{id}` becomes `GET_/api/v1/pages/ID`. report.py does the same.
 */
export function routeTag(route) {
  return route.replace(/\{id\}/g, "ID").replace(/\{key\}/g, "KEY").replace(/ /g, "_");
}
