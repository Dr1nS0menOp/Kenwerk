// SPDX-License-Identifier: Apache-2.0

package notify

import "testing"

func TestAPageNobodyCanOpenIsNamedByItsSpaceAndCounted(t *testing.T) {
	one := Item{Type: TypeRestrictionOrphaned, PageTitle: "Finance", Data: map[string]any{"pages": float64(1)}}
	if got, want := sentence(one), "A restricted page in the space of Finance has nobody left who can open it"; got != want {
		t.Errorf("one page: %q, want %q", got, want)
	}
	many := Item{Type: TypeRestrictionOrphaned, PageTitle: "Finance", Data: map[string]any{"pages": float64(3)}}
	if got, want := sentence(many), "3 restricted pages in the space of Finance have nobody left who can open them"; got != want {
		t.Errorf("three pages: %q, want %q", got, want)
	}
	unknown := Item{Type: TypeRestrictionOrphaned, PageTitle: "Finance", Data: map[string]any{}}
	if got := sentence(unknown); got != sentence(one) {
		t.Errorf("a row without a number reads as one page: %q", got)
	}
}

func TestAPageNobodyCanOpenLinksToTheContentOfItsSpace(t *testing.T) {
	s := &Service{options: Options{PublicOrigin: "https://wiki.example"}}
	row := Item{Type: TypeRestrictionOrphaned, SpaceKey: "FIN", Address: "/spaces/FIN/pages/home"}
	if got, want := s.link(row), "https://wiki.example/spaces/FIN/content"; got != want {
		t.Errorf("link: %q, want %q", got, want)
	}
	row.SpaceKey = ""
	if got, want := s.link(row), "https://wiki.example/spaces/FIN/pages/home"; got != want {
		t.Errorf("without a key the row keeps its page: %q, want %q", got, want)
	}
	other := Item{Type: TypePairEnded, SpaceKey: "FIN", Address: "/spaces/FIN/pages/home"}
	if got, want := s.link(other), "https://wiki.example/spaces/FIN/pages/home"; got != want {
		t.Errorf("another type keeps its page: %q, want %q", got, want)
	}
}
