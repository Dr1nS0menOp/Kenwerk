package app_test

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
)

// hostsOfThisMachine are the ways to write the machine itself that an administrator could allow
// under Outgoing calls, with the address an event webhook would be given for each (wave FX18, item 9).
var hostsOfThisMachine = []struct{ host, address string }{
	{"127.0.0.1", "http://127.0.0.1:8081/in"},
	{"localhost", "http://localhost:8081/in"},
	{"hooks.localhost", "http://hooks.localhost:8081/in"},
	{"0.0.0.0", "http://0.0.0.0:8081/in"},
}

func TestAnEventWebhookCannotBeMadeForThisMachineWhenPrivateAddressesAreAllowed(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	owner, _, space, _ := ruleTeam(t, e)
	for _, machine := range hostsOfThisMachine {
		owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{machine.host}})
		status, answer := owner.do("POST", "/api/v1/spaces/"+space+"/webhooks",
			map[string]any{"address": machine.address, "events": []string{"page.labelled"}})
		if status != 400 {
			t.Errorf("%s: got %d, want 400: %s", machine.address, status, answer)
		}
	}
}

func TestAnEventWebhookStillReachesAPrivateAddressOfTheNetwork(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	owner, _, space, _ := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"10.20.30.40"}})
	owner.ok("POST", "/api/v1/spaces/"+space+"/webhooks",
		map[string]any{"address": "http://10.20.30.40:8081/in", "events": []string{"page.labelled"}})
}

// An event webhook may go only to a host an administrator allowed under Outgoing calls: a host that
// is not on the list is refused, one that is, is made.
func TestAnEventWebhookForAHostNobodyAllowedIsRefused(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	owner, _, space, _ := ruleTeam(t, e)
	body := map[string]any{"address": "http://10.20.30.41:8081/in", "events": []string{"page.labelled"}}
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"10.20.30.40"}})
	if status, answer := owner.do("POST", "/api/v1/spaces/"+space+"/webhooks", body); status != 400 {
		t.Fatalf("a host that is not on the list: got %d, want 400: %s", status, answer)
	}
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"10.20.30.41"}})
	owner.ok("POST", "/api/v1/spaces/"+space+"/webhooks", body)
}

// An endpoint made before the refusal, or by hand, must not reach the machine either: the check is
// made again when the call is made.
func TestAnEventWebhookStoredForThisMachineIsNotDelivered(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	owner, _, space, page := ruleTeam(t, e)
	r := newReceiver(t)
	owner.ok("PUT", "/api/v1/admin/outgoing-hosts", map[string]any{"hosts": []string{"127.0.0.1", "10.20.30.40"}})
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/webhooks",
		map[string]any{"address": "http://10.20.30.40:8081/in", "events": []string{"page.labelled"}})
	id := made["webhook"].(map[string]any)["id"].(string)
	e.sql("UPDATE webhook_endpoints SET address = $2 WHERE id = $1", id, r.URL+"/in")

	owner.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "x"})
	e.sendHooks()

	if len(r.requests) != 0 {
		t.Fatalf("a webhook reached this machine: %d requests", len(r.requests))
	}
	deliveries := owner.ok("GET", "/api/v1/webhooks/"+id+"/deliveries", nil)["deliveries"].([]any)
	if len(deliveries) != 1 || deliveries[0].(map[string]any)["state"] == "delivered" {
		t.Fatalf("the delivery must not count as made: %v", deliveries)
	}
}
