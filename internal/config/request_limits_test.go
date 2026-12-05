// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

func TestTheLimitsOnRequestsHaveTheirDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.RequestLimits.SessionPerMinute != DefaultSessionRequestsPerMinute || c.RequestLimits.HeavyPerMinute != DefaultHeavyRequestsPerMinute {
		t.Fatalf("limits %+v, want %d and %d", c.RequestLimits, DefaultSessionRequestsPerMinute, DefaultHeavyRequestsPerMinute)
	}
}

func TestAnOperatorSetsTheLimitsOnRequests(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x",
		"KENWERK_SESSION_REQUESTS_PER_MINUTE": "6000", "KENWERK_HEAVY_REQUESTS_PER_MINUTE": "600"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.RequestLimits.SessionPerMinute != 6000 || c.RequestLimits.HeavyPerMinute != 600 {
		t.Fatalf("limits %+v, want 6000 and 600", c.RequestLimits)
	}
}

// A limit of zero or less would refuse every request, so it is a mistake that stops the start.
func TestALimitOnRequestsBelowOneRefusesTheStart(t *testing.T) {
	for _, key := range []string{"KENWERK_SESSION_REQUESTS_PER_MINUTE", "KENWERK_HEAVY_REQUESTS_PER_MINUTE"} {
		_, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", key: "0"}))
		if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(key, "KENWERK_")) {
			t.Errorf("%s=0: %v, want a refusal that names it", key, err)
		}
	}
}
