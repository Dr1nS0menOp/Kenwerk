// SPDX-License-Identifier: Apache-2.0

package httpapi

// RouteScope is the granular scope of a route pattern in this release's route table, "" for a
// route without one. The catalogue of MCP's tools takes the scopes of each tool from it (spec
// 129, D60), also in kenwerk mcp, which runs no router.
func RouteScope(pattern string) string { return routeScopes[pattern] }
