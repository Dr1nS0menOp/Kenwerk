// SPDX-License-Identifier: Apache-2.0

package sites

import "testing"

// Text that often holds a secret is told apart from text that only speaks of one (SEC-384).
// The key blocks and the values are put together here, so no scanner of secrets takes this file
// for one.
func TestTextThatSeemsToHoldASecretIsFound(t *testing.T) {
	begin, end := "-----BEGIN ", "-----"
	for _, text := range []string{
		"password=correct-horse",
		"Password: Winter2026!",
		"api_key = '" + "abcd1234efgh'",
		"client-secret:\"zyxw9876\"",
		"export TOKEN=" + "abc123def456",
		begin + "PRIVATE KEY" + end + "\nMIIB\n",
		begin + "OPENSSH PRIVATE KEY" + end,
		begin + "PGP PRIVATE KEY BLOCK" + end,
	} {
		if !looksLikeSecret(text) {
			t.Errorf("not found: %q", text)
		}
	}
	for _, text := range []string{
		"Change your password in Your account.",
		"The password: see the vault",
		"A token ends within a year.",
		begin + "PUBLIC KEY" + end,
		"secretary=Anna",
	} {
		if looksLikeSecret(text) {
			t.Errorf("found in plain words: %q", text)
		}
	}
}
