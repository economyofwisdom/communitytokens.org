package store

import (
	"strconv"
	"testing"
	"time"
)

// TestInsertKeyWithin: a new consumer key is held to its address's count, its network's count and
// the gateway's count over the window, the most specific limit that is spent names the refusal,
// owner keys count toward none of them, and the network leaves with the address once the window
// passes (#242).
func TestInsertKeyWithin(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	now := time.Unix(1_800_000_000, 0).UTC()
	limits := KeyLimits{PerAddress: 2, PerNetwork: 3, PerGateway: 5}
	n := 0
	insert := func(ip, network string, at time.Time) (KeyLimit, time.Time) {
		t.Helper()
		n++
		got, retryAt, err := s.InsertKeyWithin(ctx, Key{ID: "k" + strconv.Itoa(n), Hash: "h" + strconv.Itoa(n), CreatedAt: at, IP: ip, Net: network}, at.Add(-KeyRateWindow), limits)
		must(t, err)
		return got, retryAt
	}
	must(t, s.InsertKey(ctx, Key{ID: "owner", Hash: "ho", OwnerBox: "sevslaptop", CreatedAt: now, IP: "203.0.113.1", Net: "203.0.113.0/24"}))

	const v4 = "203.0.113.0/24"
	for _, ip := range []string{"203.0.113.1", "203.0.113.1"} {
		if got, _ := insert(ip, v4, now); got != KeyAdmitted {
			t.Fatalf("key from %s: %v", ip, got)
		}
	}
	if got, retryAt := insert("203.0.113.1", v4, now); got != KeyLimitAddress || !retryAt.Equal(now.Add(KeyRateWindow)) {
		t.Fatalf("third key from one address: %v %v", got, retryAt)
	}
	if got, _ := insert("203.0.113.2", v4, now); got != KeyAdmitted {
		t.Fatalf("a second address in the /24: %v", got)
	}
	if got, _ := insert("203.0.113.3", v4, now); got != KeyLimitNetwork {
		t.Fatalf("the fourth key from the /24: %v", got)
	}
	const v6 = "2001:db8:1:2::/64"
	if got, _ := insert("2001:db8:1:2::1", v6, now); got != KeyAdmitted {
		t.Fatalf("an IPv6 key: %v", got)
	}
	if got, _ := insert("2001:db8:1:3::1", "2001:db8:1:3::/64", now); got != KeyAdmitted {
		t.Fatalf("another /64: %v", got)
	}
	// Five consumer keys stand, the owner key aside: the gateway's count is spent.
	later := now.Add(10 * time.Minute)
	if got, retryAt := insert("198.51.100.1", "198.51.100.0/24", later); got != KeyLimitGateway || !retryAt.Equal(now.Add(KeyRateWindow)) {
		t.Fatalf("past the ceiling: %v %v", got, retryAt)
	}

	// After the window every count is free, and the old keys' addresses and networks are blank.
	next := now.Add(KeyRateWindow)
	if got, _ := insert("203.0.113.3", v4, next); got != KeyAdmitted {
		t.Fatalf("after the window: %v", got)
	}
	for _, id := range []string{"k1", "k4", "k6"} {
		k, err := s.GetKey(ctx, id)
		must(t, err)
		if k.IP != "" || k.Net != "" {
			t.Errorf("key %s keeps %q %q past the window", id, k.IP, k.Net)
		}
	}
}
