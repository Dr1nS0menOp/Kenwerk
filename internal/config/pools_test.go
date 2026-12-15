// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

func TestTheBackgroundPoolsHaveTheSizesOfSpec122(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (BackgroundPools{Order: 2, Events: 6, Work: 11}); c.BackgroundPools != want {
		t.Fatalf("pools %+v, want %+v", c.BackgroundPools, want)
	}
}

func TestAnOperatorSizesTheBackgroundPools(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x",
		"KENWERK_DB_POOL_ORDER": "3", "KENWERK_DB_POOL_EVENTS": "8", "KENWERK_DB_POOL_WORK": "14"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (BackgroundPools{Order: 3, Events: 8, Work: 14}); c.BackgroundPools != want {
		t.Fatalf("pools %+v, want %+v", c.BackgroundPools, want)
	}
}

func TestABackgroundPoolLeftAtZeroGetsItsDefault(t *testing.T) {
	got := BackgroundPools{Events: 4}.OrDefaults()
	if want := (BackgroundPools{Order: DefaultOrderPool, Events: 4, Work: DefaultWorkPool}); got != want {
		t.Fatalf("pools %+v, want %+v", got, want)
	}
}

// A pool of no connections would stop its work for good, so it is a mistake that stops the start.
func TestABackgroundPoolBelowOneRefusesTheStart(t *testing.T) {
	for _, key := range []string{"KENWERK_DB_POOL_ORDER", "KENWERK_DB_POOL_EVENTS", "KENWERK_DB_POOL_WORK"} {
		_, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", key: "0"}))
		if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(key, "KENWERK_")) {
			t.Errorf("%s=0: %v, want a refusal that names it", key, err)
		}
	}
}
