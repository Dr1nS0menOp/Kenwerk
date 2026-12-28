// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/settings"
)

func TestANewConnectionIsOffAndOfferedToNobody(t *testing.T) {
	w := newWorld(t)
	if c := w.save(w.change()); c.Enabled || !c.KeySet {
		t.Fatalf("a new connection is %+v", c)
	}
	offer, err := w.svc.OfferFor(w.ctx, w.ann)
	if err != nil || offer != (Offer{NoneIsOn: true}) {
		t.Fatalf("the offer is %+v: %v", offer, err)
	}
	if st, err := w.svc.StatusFor(w.ctx, w.ann); err != nil || st != (Status{}) {
		t.Fatalf("the status says %+v: %v", st, err)
	}
	_, err = w.ask(w.ann, "Write a plan")
	w.refused("a request while off", err, "ai_not_offered")
	w.nothingSent("a request while off")
}

func TestTheFormRefusesWhatDoesNotFit(t *testing.T) {
	w := newWorld(t)
	for name, spoil := range map[string]func(*Change){
		"another kind":         func(c *Change) { c.Kind = "other" },
		"no name":              func(c *Change) { c.Name = "  " },
		"a long name":          func(c *Change) { c.Name = strings.Repeat("a", maxNameRunes+1) },
		"a name of two lines":  func(c *Change) { c.Name = "a\nb" },
		"no model":             func(c *Change) { c.Model = "" },
		"a long model":         func(c *Change) { c.Model = strings.Repeat("a", maxModelRunes+1) },
		"no address":           func(c *Change) { c.Address = "" },
		"plain http outside":   func(c *Change) { c.InternalNetwork = false },
		"an address with user": func(c *Change) { c.Address = strings.Replace(c.Address, "http://", "http://me:you@", 1) },
		"nobody":               func(c *Change) { c.Who = "" },
		"no group":             func(c *Change) { c.Who = ChosenGroups },
		"too many groups":      func(c *Change) { c.Who, c.Groups = ChosenGroups, make([]uuid.UUID, maxGroups+1) },
		"no requests":          func(c *Change) { c.DailyLimit = 0 },
		"too many requests":    func(c *Change) { c.DailyLimit = maxDailyLimit + 1 },
		"no places":            func(c *Change) { c.AtOnce = 0 },
		"too many places":      func(c *Change) { c.AtOnce = MaxAtOnce + 1 },
	} {
		ch := w.change()
		spoil(&ch)
		if _, err := w.svc.Save(w.ctx, w.admin, ch); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
	if n := w.count("SELECT count(*) FROM ai_connections"); n != 0 {
		t.Errorf("%d connection(s) were stored", n)
	}
}

func TestTheKeyIsSealedAndShownNowhere(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	if _, err := w.ask(w.ann, "Write a plan"); err != nil {
		t.Fatal(err)
	}
	if got := w.fake.got()[0].authorization; got != "Bearer "+w.key {
		t.Fatal("the provider did not get the key")
	}
	w.showsNowhere("the key", w.key)
}

func TestAnotherServerNeverGetsTheStoredKey(t *testing.T) {
	w := newWorld(t)
	before := w.save(w.change())
	moved := kept(w.change())
	moved.Address = "https://ai.example.org/v1"
	if _, err := w.svc.Save(w.ctx, w.admin, moved); err == nil {
		t.Fatal("the stored key moved to another server")
	}
	// Another path on the same server keeps the key; another server with a key of its own is fine.
	path := kept(w.change())
	path.Address = w.fake.srv.URL + "/other"
	if after := w.save(path); !after.KeySet || after.noticeID == before.noticeID {
		t.Fatalf("another path: %+v", after)
	}
	moved.Key = settings.SecretChange{Action: settings.SecretSet, Value: randomKey()}
	if after := w.save(moved); after.Address != moved.Address {
		t.Fatalf("the move was not stored: %+v", after)
	}
}

// operatorKey has the operator set a key that belongs to the server of address.
func (w *world) operatorKey(address string) string {
	key := randomKey()
	w.o.EnvironmentKey, w.o.EnvironmentAddress, w.o.KeyLock = key, address, &settings.Lock{}
	w.svc = NewService(w.pool.Pool, w.o)
	return key
}

func TestAKeyOfTheOperatorIsLockedAndNeverMoves(t *testing.T) {
	w := newWorld(t)
	stored := w.key
	operator := w.operatorKey(w.fake.srv.URL)
	moved := w.change()
	moved.Address, moved.Key.Value = "https://ai.example.org/v1", stored
	// Without a connection before it nothing moves, and the server still has to be the operator's.
	_, err := w.svc.Save(w.ctx, w.admin, moved)
	w.refused("a first connection to another server", err, "ai_key_other_server")
	if n := w.count("SELECT count(*) FROM ai_connections"); n != 0 {
		t.Fatalf("%d connection(s) to another server were stored", n)
	}
	w.connected(kept(w.change()), w.ann)
	if _, err := w.ask(w.ann, "Write a plan"); err != nil {
		t.Fatal(err)
	}
	if got := w.fake.got()[0].authorization; got != "Bearer "+operator {
		t.Fatal("the operator's key was not used")
	}
	_, err = w.svc.Save(w.ctx, w.admin, moved)
	w.refused("a move while the operator holds the key", err, "ai_key_other_server")
	w.showsNowhere("the operator's key", operator)
}

func TestRemovingTheConnectionIsNoWayToSendTheKeyOfTheOperatorElsewhere(t *testing.T) {
	w := newWorld(t)
	operator := w.operatorKey(w.fake.srv.URL)
	w.save(kept(w.change()))
	if err := w.svc.Remove(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	other := newFake(t)
	moved := kept(w.change())
	moved.Address = other.srv.URL + "/v1"
	_, saved := w.svc.Save(w.ctx, w.admin, moved)
	// Also when the form let it pass, what counts is what the other server hears.
	_, _ = w.svc.Check(w.ctx, w.admin)
	for _, call := range other.got() {
		if strings.Contains(call.authorization, operator) {
			t.Fatal("the other server got the operator's key")
		}
	}
	w.refused("a new connection to another server", saved, "ai_key_other_server")
}

func TestAConnectionToAnotherServerNeverGetsTheKeyOfTheOperator(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.operatorKey("https://ai.example.org/v1")
	_, err := w.svc.Check(w.ctx, w.admin)
	w.refused("a check", err, "ai_key_other_server")
	_, err = w.ask(w.ann, "Write a plan")
	w.refused("a request", err, "ai_key_other_server")
	w.nothingSent("a connection to another server than the key's")
	if n := w.count("SELECT count(*) FROM ai_requests"); n != 0 {
		t.Errorf("%d request(s) were counted", n)
	}
}

func TestAStoredKeyDoesNotOutliveAMoveUnderTheKeyOfTheOperator(t *testing.T) {
	w := newWorld(t)
	w.save(w.change())
	w.operatorKey("https://ai.example.org/v1")
	moved := kept(w.change())
	moved.Address = "https://ai.example.org/v1"
	w.save(moved)
	if n := w.count("SELECT count(*) FROM ai_connections WHERE key_sealed IS NOT NULL"); n != 0 {
		t.Error("the key of the server before is still stored with the new one")
	}
}

func TestOnlyChosenGroupsMayUseTheAIWhenThatIsSet(t *testing.T) {
	w := newWorld(t)
	guest := w.person("guest@example.com", identity.TypeGuest)
	w.connected(w.change())
	for c, want := range map[identity.Caller]Offer{w.ann: {Name: "Scribe"}, guest: {}} {
		if got, err := w.svc.OfferFor(w.ctx, c); err != nil || got != want {
			t.Errorf("everyone but guests: got %+v %v, want %+v", got, err, want)
		}
	}
	group := ids.New()
	w.sql("INSERT INTO groups (id, origin_instance_id, name, source) VALUES ($1, $2, 'Writers', 'local')", group, ids.New())
	w.sql("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", group, w.bob.UserID)
	ch := kept(w.change())
	ch.Who, ch.Groups = ChosenGroups, []uuid.UUID{group}
	w.save(ch)
	for c, want := range map[identity.Caller]Offer{w.ann: {}, w.bob: {Name: "Scribe"}} {
		if got, err := w.svc.OfferFor(w.ctx, c); err != nil || got != want {
			t.Errorf("chosen groups: got %+v %v, want %+v", got, err, want)
		}
	}
	_, err := w.ask(w.ann, "Write a plan")
	w.refused("a person outside the groups", err, "ai_not_offered")
	w.nothingSent("a person outside the groups")
}

func TestACheckSaysWhatAnsweredAndNothingOfTheProvider(t *testing.T) {
	w := newWorld(t)
	if _, err := w.svc.Check(w.ctx, w.admin); err == nil {
		t.Fatal("a check without a connection worked")
	}
	w.save(w.change())
	got, err := w.svc.Check(w.ctx, w.admin)
	if err != nil || !got.Works || got.Model != "fake-model-1" {
		t.Fatalf("a working connection: %+v %v", got, err)
	}
	said := "the key " + w.key + " is wrong"
	w.fake.answers(statusOf(http.StatusUnauthorized, `{"error":{"message":"`+said+`"}}`))
	got, err = w.svc.Check(w.ctx, w.admin)
	if err != nil || got.Works || got.Code != FailKey || strings.Contains(got.Message, w.key) {
		t.Fatalf("a refused key: %+v %v", got, err)
	}
	if n := w.count("SELECT count(*) FROM ai_requests"); n != 0 {
		t.Errorf("a check counts for the limits: %d", n)
	}
	w.showsNowhere("the key", w.key)
}

func TestRemovingTheConnectionTakesItsKeyAndAcceptances(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	if err := w.svc.Remove(w.ctx, w.admin); err != nil {
		t.Fatal(err)
	}
	if n := w.count("SELECT (SELECT count(*) FROM ai_connections) + (SELECT count(*) FROM ai_acceptances)"); n != 0 {
		t.Fatalf("%d row(s) stayed", n)
	}
	_, err := w.ask(w.ann, "Write a plan")
	w.refused("a request after removal", err, "ai_not_offered")
}

func TestTheHostOfTheNoticeHoldsNoPath(t *testing.T) {
	u, err := url.Parse("https://ai.example.org:8443/v1")
	if err != nil {
		t.Fatal(err)
	}
	if got := hostOf(Connection{Address: u.String()}); got != "ai.example.org:8443" {
		t.Errorf("got %q", got)
	}
}
