package gateway

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestKeyCeilingAndSubnetLimit: past the per-address limit, POST /api/keys holds new consumer keys
// to a count per network and a count across the whole gateway, each over the hour (#242). An IPv6 /64
// is one address (ADR 0102), so the limit by address refuses first there. Each 429 names the limit that refused it and when to retry, another network still
// gets a key, admin key-subnet-rate and key-ceiling apply with no restart, and both reopen after the
// hour.
func TestKeyCeilingAndSubnetLimit(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	fc := clockAt(t0)
	e := newGatewayEnv(t, fc)
	mint := func(addr string) apiResp {
		return e.do("POST", "/api/keys", map[string]any{"accept": true}, "X-Forwarded-For", addr)
	}
	// fill mints the default 5 keys from each of n addresses made by addr(i).
	fill := func(n int, addr func(int) string) {
		t.Helper()
		for i := 0; i < n; i++ {
			for j := 0; j < defaultKeyRate; j++ {
				mint(addr(i)).want(t, 200)
			}
		}
	}

	// IPv4: four addresses of 203.0.113.0/24 spend the network's 20, and a fifth address there is
	// refused, while 203.0.114.0/24 still gets a key.
	fill(4, func(i int) string { return "203.0.113." + strconv.Itoa(i+1) })
	r := mint("203.0.113.200")
	r.wantError(t, http.StatusTooManyRequests, "key limit reached: 20 keys an hour from one /24 network")
	if got := r.hdr.Get("Retry-After"); got != "3600" {
		t.Errorf("subnet Retry-After = %q, want 3600", got)
	}
	var body struct {
		RetryAt string `json:"retry_at"`
	}
	r.decode(t, &body)
	if want := t0.Add(time.Hour).Format(time.RFC3339); body.RetryAt != want {
		t.Errorf("subnet retry_at = %q, want %q", body.RetryAt, want)
	}
	mint("203.0.114.1").want(t, 200)

	// IPv6: five addresses of 2001:db8:1:2::/64 spend the 5 of one address; another address in that
	// /64 is refused, and 2001:db8:1:3::/64 gets a key.
	for i := range defaultKeyRate {
		mint("2001:db8:1:2::"+strconv.Itoa(i+1)).want(t, 200)
	}
	mint("2001:db8:1:2:ffff:ffff:ffff:fffe").wantError(t, http.StatusTooManyRequests, "5 keys an hour from one address")
	mint("2001:db8:1:3::1").want(t, 200)

	// A shared venue: key-subnet-rate raises the network limit live.
	if out := e.mustAdmin("key-subnet-rate", "21"); !strings.Contains(out, "21 keys an hour from one /24 network") {
		t.Fatalf("key-subnet-rate output %q", out)
	}
	mint("203.0.113.200").want(t, 200)
	mint("203.0.113.201").wantError(t, http.StatusTooManyRequests, "21 keys an hour from one /24 network")
	for _, bad := range []string{"0", "-1", "many", ""} {
		if _, err := e.admin("key-subnet-rate", bad); err == nil {
			t.Errorf("key-subnet-rate %q accepted", bad)
		}
	}

	// The network limit never sits below key-rate, so a venue behind one address opens with
	// key-rate alone, as docs/operations.md says.
	e.mustAdmin("key-rate", "30")
	for i := 0; i < 30; i++ {
		mint("198.51.100.200").want(t, 200)
	}
	mint("198.51.100.200").wantError(t, http.StatusTooManyRequests, "30 keys an hour from one address")
	e.mustAdmin("key-rate", "5")

	// The gateway-wide ceiling: 58 keys so far this hour. At a ceiling of 60, two more networks
	// get a key and the next network is refused.
	if out := e.mustAdmin("key-ceiling", "60"); !strings.Contains(out, "60 new consumer keys an hour across the gateway") {
		t.Fatalf("key-ceiling output %q", out)
	}
	mint("192.0.2.1").want(t, 200)
	mint("198.18.0.1").want(t, 200)
	fc.Advance(30 * time.Minute)
	r = mint("198.18.1.1")
	r.wantError(t, http.StatusTooManyRequests, "key limit reached: 60 new keys an hour across the gateway")
	if got := r.hdr.Get("Retry-After"); got != "1800" {
		t.Errorf("ceiling Retry-After = %q, want 1800: the oldest key of the hour leaves it at 19:00", got)
	}
	for _, bad := range []string{"0", "-3", "lots", ""} {
		if _, err := e.admin("key-ceiling", bad); err == nil {
			t.Errorf("key-ceiling %q accepted", bad)
		}
	}
	if v, _ := e.st.Setting(t.Context(), settingKeyCeiling); v != "60" {
		t.Fatalf("a refused key-ceiling changed the setting to %q", v)
	}

	// Both limits reopen after the hour.
	fc.set(t0.Add(time.Hour + 30*time.Minute))
	mint("198.18.1.1").want(t, 200)
	mint("203.0.113.202").want(t, 200)
	mint("2001:db8:1:2:ffff:ffff:ffff:fffe").want(t, 200)
}

// TestKeyNetwork: an IPv4 address counts by its /24 and an IPv6 address by its /64, written as one address
// or as the network clientNetwork gives. An IPv4 address written as IPv6 counts as IPv4, and a value that is no address has no network.
func TestKeyNetwork(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"203.0.113.9":                      "203.0.113.0/24",
		"203.0.113.255":                    "203.0.113.0/24",
		"::ffff:203.0.113.9":               "203.0.113.0/24",
		"2001:db8:1:2::1":                  "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff:ffff:ffff": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":                  "2001:db8:1:3::/64",
		"2001:db8:1:2::/64":                "2001:db8:1:2::/64",
		"":                                 "",
		"pipe":                             "",
	} {
		if got := keyNetwork(in); got != want {
			t.Errorf("keyNetwork(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestAdminUsageNamesKeyLimits: the admin usage names the per-network limit and the ceiling, with
// their defaults.
func TestAdminUsageNamesKeyLimits(t *testing.T) {
	t.Parallel()
	for _, want := range []string{
		"key-subnet-rate N", "/24 IPv4 network (default " + strconv.Itoa(defaultKeySubnetRate) + ")",
		"key-ceiling N", "across the gateway (default " + strconv.Itoa(defaultKeyCeiling) + ")",
	} {
		if !strings.Contains(AdminUsage, want) {
			t.Errorf("AdminUsage lacks %q", want)
		}
	}
}
