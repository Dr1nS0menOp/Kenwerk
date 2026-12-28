// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"errors"
	"testing"
)

func TestABuildIsNotRepeatedForEver(t *testing.T) {
	times := 0
	verdict, err := tryBuild(maxBuildTries, func() (fitness, error) {
		times++
		return pagesClosed, nil
	})
	if err != nil || verdict != pagesClosed || times != maxBuildTries {
		t.Fatalf("%d times, %s, %v", times, verdict, err)
	}
}

func TestABuildIsRepeatedOnlyWhenPagesClosed(t *testing.T) {
	broken := errors.New("broken")
	for _, c := range []struct {
		verdict fitness
		err     error
	}{{fits, nil}, {overtaken, nil}, {noSite, nil}, {siteGone, nil}, {"", broken}} {
		times := 0
		verdict, err := tryBuild(maxBuildTries, func() (fitness, error) {
			times++
			return c.verdict, c.err
		})
		if times != 1 || verdict != c.verdict || !errors.Is(err, c.err) {
			t.Errorf("%q: %d times, %q, %v", c.verdict, times, verdict, err)
		}
	}
}
