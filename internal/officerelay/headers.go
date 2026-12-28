// SPDX-License-Identifier: Apache-2.0

package officerelay

import (
	"net/http"
	"strings"
)

// passedOn are the headers of the engine's answer that a browser needs. Any other one stays behind,
// such as Set-Cookie and X-Frame-Options.
var passedOn = []string{"Cache-Control", "Content-Disposition", "Content-Encoding", "Content-Language", "Content-Length", "Content-Type",
	"ETag", "Expires", "Last-Modified", "Vary"}

// writeHeaders writes the headers of an answer of the engine for the browser.
func writeHeaders(to, from http.Header, publicOrigin string) {
	for _, name := range passedOn {
		if values := from.Values(name); len(values) > 0 {
			to[http.CanonicalHeaderKey(name)] = values
		}
	}
	for _, policy := range policies(from.Values("Content-Security-Policy")) {
		to.Add("Content-Security-Policy", policy)
	}
	// A browser holds a page to every policy it gets, so this one also counts beside the engine's own.
	to.Add("Content-Security-Policy", "frame-ancestors "+publicOrigin)
	to.Set("X-Content-Type-Options", "nosniff")
	to.Set("Referrer-Policy", "same-origin")
	to.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
}

// policies are the content policies of the engine without what they say about who may frame the
// page: the engine knows its own host only, which would shut Kenwerk's page out. A header can hold
// more than one policy, and each stays one of its own, or a stricter one would be lost.
func policies(headers []string) []string {
	var kept []string
	for _, header := range headers {
		for policy := range strings.SplitSeq(header, ",") {
			var directives []string
			for directive := range strings.SplitSeq(policy, ";") {
				directive = strings.TrimSpace(directive)
				name, _, _ := strings.Cut(directive, " ")
				if directive != "" && !strings.EqualFold(name, "frame-ancestors") {
					directives = append(directives, directive)
				}
			}
			if len(directives) > 0 {
				kept = append(kept, strings.Join(directives, "; "))
			}
		}
	}
	return kept
}
