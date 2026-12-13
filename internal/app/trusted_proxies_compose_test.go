// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/netip"
	"regexp"
	"strings"
	"testing"
)

// composeDefault reads the default of a ${NAME:-default} setting of compose.yaml, with the
// defaults nested in it filled in, so a test sees the value an installation without .env gets.
func composeDefault(t *testing.T, value string) string {
	t.Helper()
	innermost := regexp.MustCompile(`\$\{[A-Z_]+:-([^${}]*)\}`)
	for innermost.MatchString(value) {
		value = innermost.ReplaceAllString(value, "$1")
	}
	if strings.Contains(value, "$") {
		t.Fatalf("a setting that is not ${NAME:-default}: %q", value)
	}
	return value
}

// pinnedSubnetOfTheAppsNetwork is the subnet that compose.yaml gives the network that the app
// shares with the database and the backup service, and the one the proxy of the machine reaches
// it from.
func pinnedSubnetOfTheAppsNetwork(t *testing.T, f composeFile) netip.Prefix {
	t.Helper()
	network, ok := f.Networks["default"]
	if !ok || len(network.IPAM.Config) != 1 {
		t.Fatalf("the default network of compose.yaml has no single pinned subnet: %+v", network)
	}
	raw := composeDefault(t, network.IPAM.Config[0].Subnet)
	prefix, err := netip.ParsePrefix(raw)
	if err != nil {
		t.Fatalf("the subnet of the default network is not a CIDR range: %q", raw)
	}
	return prefix
}

// X-Forwarded-For is believed from the machine itself and from the app's own network, and from
// no wider range: a helper on a network of its own, or any other container on the machine,
// must not be able to name the address of a request (wave FX17, SEC-012).
func TestTheDefaultTrustedProxiesAreTheLoopbackAndTheAppsOwnNetworkOnly(t *testing.T) {
	f := readCompose(t)
	own := pinnedSubnetOfTheAppsNetwork(t, f)
	setting := f.Services["kenwerk"].Environment["KENWERK_TRUSTED_PROXIES"]
	if setting == "" {
		t.Fatal("compose.yaml gives the app no KENWERK_TRUSTED_PROXIES")
	}
	trusted := composeDefault(t, setting)
	var sawOwn bool
	for _, entry := range strings.Split(trusted, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(entry))
		if err != nil {
			t.Fatalf("the default %q holds %q, which is not a CIDR range", trusted, entry)
		}
		switch {
		case prefix.Addr().IsLoopback():
		case prefix == own:
			sawOwn = true
		default:
			t.Errorf("the default trusts %s, which is neither this machine nor the network %s of the app", prefix, own)
		}
	}
	if !sawOwn {
		t.Errorf("the default %q does not trust the network of the app, %s, so a proxy of this machine is not believed", trusted, own)
	}
}

// The app's network has an address range of its own that Docker never hands to another
// network, so no helper network lies inside what is trusted; the helpers' networks take theirs
// from Docker's pool, which starts at 172.17.0.0 and 192.168.0.0 (wave FX17).
func TestTheAppsNetworkIsPinnedOutsideWhatDockerGivesTheHelpers(t *testing.T) {
	f := readCompose(t)
	own := pinnedSubnetOfTheAppsNetwork(t, f)
	for _, pool := range []string{"172.17.0.0/16", "172.18.0.0/15", "172.20.0.0/14", "172.24.0.0/13", "192.168.0.0/16", "10.0.0.0/8"} {
		if netip.MustParsePrefix(pool).Overlaps(own) {
			t.Errorf("the subnet %s of the app's network lies inside %s, which Docker or a local network hands out", own, pool)
		}
	}
	if own.Bits() < 24 {
		t.Errorf("the subnet %s of the app's network is wider than a /24", own)
	}
	for name, network := range f.Networks {
		if name != "default" && len(network.IPAM.Config) > 0 {
			t.Errorf("the network %s pins a subnet, so it could lie inside the one that is trusted", name)
		}
	}
}

// The gateway of the app's network is trusted with the rest of it, and whatever reaches the
// published port through Docker's own proxy or NAT arrives from that gateway. So the port may
// be published on this machine only, by default: with KENWERK_BIND=0.0.0.0 the operator must set
// KENWERK_TRUSTED_PROXIES as well, which install.md and .env.example say (wave FX17).
func TestThePortIsPublishedOnThisMachineOnlyWhileTheAppsNetworkIsTrusted(t *testing.T) {
	f := readCompose(t)
	ports := f.Services["kenwerk"].Ports
	if len(ports) == 0 {
		t.Fatal("the app publishes no port, so the test would prove nothing")
	}
	for _, port := range ports {
		host, _, _ := strings.Cut(composeDefault(t, port), ":")
		address, err := netip.ParseAddr(host)
		if err != nil || !address.IsLoopback() {
			t.Errorf("the port %q is published beyond this machine by default, while the network of the app is trusted", port)
		}
	}
}

// Only the app's network (and so the machine's proxy) is trusted, so the app must be on it:
// the published port reaches the app from that network's gateway.
func TestTheAppIsOnTheNetworkItTrusts(t *testing.T) {
	f := readCompose(t)
	app := f.Services["kenwerk"]
	var onDefault bool
	for _, name := range app.Networks {
		onDefault = onDefault || name == "default"
	}
	if !onDefault {
		t.Errorf("the app is on %v, not on the default network whose subnet is trusted", app.Networks)
	}
}
