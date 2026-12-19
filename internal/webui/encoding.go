// SPDX-License-Identifier: Apache-2.0

package webui

import (
	"strconv"
	"strings"
)

// encoding is a compressed form of an asset that the build writes beside the file: the name of
// the file with Suffix added, sent with Content-Encoding Token (web/scripts/compress-assets.ts).
type encoding struct {
	Token  string
	Suffix string
}

// encodings are the forms the build writes, best first. Brotli leads: when a browser accepts both
// at the same weight it is the smaller. The order is the tie-break of chooseEncoding.
var encodings = []encoding{
	{Token: "br", Suffix: ".br"},
	{Token: "gzip", Suffix: ".gz"},
}

// chooseEncoding picks the form of an asset that the Accept-Encoding headers of a request allow
// (RFC 9110, section 12.5.3): the one with the highest weight, and the first of encodings when
// weights are equal. A form the request names with weight 0 is refused, and a form it does not
// name gets the weight of "*", or none. ok is false when no compressed form is allowed, and the
// plain file is sent: that is also the answer to a request with no header, as before. The plain
// file is never refused, even for "identity;q=0": a server may send what it has.
func chooseEncoding(acceptEncoding []string, available []encoding) (best encoding, ok bool) {
	weights := weightsOf(acceptEncoding)
	bestWeight := 0.0
	for _, candidate := range available {
		weight, named := weights[candidate.Token]
		if !named {
			weight = weights["*"]
		}
		if weight > bestWeight {
			best, bestWeight, ok = candidate, weight, true
		}
	}
	return best, ok
}

// weightsOf reads the weights of a list of Accept-Encoding headers by lower-case coding name,
// with "x-gzip" read as gzip. A part that cannot be read is left out, which makes it unnamed.
// When a coding is named twice, the larger weight counts.
func weightsOf(headers []string) map[string]float64 {
	weights := map[string]float64{}
	for _, header := range headers {
		for _, part := range strings.Split(header, ",") {
			name, weight, ok := parseCoding(part)
			if !ok {
				continue
			}
			if name == "x-gzip" {
				name = "gzip"
			}
			if known, seen := weights[name]; !seen || weight > known {
				weights[name] = weight
			}
		}
	}
	return weights
}

// parseCoding reads one "coding;q=weight" part. The weight is 1 when none is given and is between
// 0 and 1; anything else makes the part unreadable.
func parseCoding(part string) (name string, weight float64, ok bool) {
	fields := strings.Split(part, ";")
	name = strings.ToLower(strings.TrimSpace(fields[0]))
	if name == "" {
		return "", 0, false
	}
	weight = 1
	for _, parameter := range fields[1:] {
		key, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
		if !found || !strings.EqualFold(strings.TrimSpace(key), "q") {
			continue
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || !(parsed >= 0 && parsed <= 1) { // written so that NaN is refused too
			return "", 0, false
		}
		weight = parsed
	}
	return name, weight, true
}
