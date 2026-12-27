// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
)

func TestATextThatIsNoPageAfterItsDecisionsIsRefused(t *testing.T) {
	text := document.Node{Type: "doc", Content: []document.Node{{Type: "paragraph", Content: []document.Node{{Type: "nothing_we_know"}}}}}
	_, err := Decisions{}.Apply(text)
	if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindRefusedText {
		t.Fatalf("got %v", err)
	}
}
