// SPDX-License-Identifier: Apache-2.0

package automation

import "testing"

// The run log refuses a trigger or a step that does not exist, as the list of rules does, so
// a mistyped filter is told apart from a rule that never ran.
func TestARunQueryRefusesATriggerOrStepThatDoesNotExist(t *testing.T) {
	for name, q := range map[string]RunQuery{
		"a trigger it lacks":  {Trigger: "page.exploded"},
		"a step it lacks":     {Action: "format_disk"},
		"a status it lacks":   {Status: "nonsense"},
		"a negative number":   {Number: -1},
		"a good trigger, bad": {Trigger: "manual", Action: "format_disk"},
	} {
		if err := q.validate(); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestARunQueryTakesEveryKnownTriggerAndStep(t *testing.T) {
	for _, q := range []RunQuery{
		{}, {Trigger: TriggerSchedule}, {Trigger: TriggerManual}, {Trigger: TriggerIncoming}, {Trigger: "page.commented"},
		{Action: "archive"}, {Action: ActForEach}, {Action: "webhook", Trigger: "space.created", Status: RunDone},
	} {
		if err := q.validate(); err != nil {
			t.Errorf("%+v was refused: %v", q, err)
		}
	}
}
