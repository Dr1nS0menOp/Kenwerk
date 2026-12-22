// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"net/url"
	"strings"
	"testing"
)

// An address of the form https:host/path has no host of its own: net/url keeps all of it as an opaque
// part. It is refused for what it is, and not left to the check of the host that happens to follow.
func TestAnAddressWithAnOpaquePartIsRefusedAsNotPlain(t *testing.T) {
	f := &fetcher{downloadHost: "files.example.com"}
	for _, location := range []string{"https:files.example.com/f", "https:files.example.com"} {
		u, err := url.Parse(location)
		if err != nil || u.Opaque == "" {
			t.Fatalf("%q is not an opaque address: %+v %v", location, u, err)
		}
		err = f.checkDownloadAddress(u)
		if err == nil || !strings.Contains(err.Error(), "not a plain https address") {
			t.Errorf("%q: got %v, want a refusal for not being a plain address", location, err)
		}
	}
}
