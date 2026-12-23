package gateway

import (
	"bytes"
	"database/sql" //nolint:depguard // the vouch rows are read through a connection of their own, as a second process does
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// mintFrom gets a key from addr, a session key when session is set.
func (e *gwEnv) mintFrom(addr string, session bool) keyResp {
	e.t.Helper()
	var k keyResp
	e.do("POST", "/api/keys", map[string]any{"accept": true, "session": session, "label": "my phone"}, "X-Forwarded-For", addr).
		want(e.t, 200).decode(e.t, &k)
	return k
}

// self calls a key holder's route with key as the bearer, from addr.
func (e *gwEnv) self(route, key, addr string, hdr ...string) apiResp {
	e.t.Helper()
	h := append([]string{"X-Forwarded-For", addr}, hdr...)
	if key != "" {
		h = append(h, "Authorization", "Bearer "+key)
	}
	return e.do("POST", "/api/keys/"+route, nil, h...)
}

// vouchRows counts the vouch rows whose subject is the key id.
func (e *gwEnv) vouchRows(keyID string) int {
	e.t.Helper()
	db, err := sql.Open("sqlite", e.dbPath)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(e.t.Context(), `SELECT COUNT(*) FROM vouches WHERE subject_type='key' AND subject_id=?`, keyID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// TestKeyHolderRevokesOwnKey: POST /api/keys/revoke with the key as the bearer ends it, and its
// next call answers 401 "key revoked" (#254). A second revoke answers the same. The answer holds
// nothing of the key, and a missing, made-up or operator-disabled key, or a key id or label in its
// place, all get one 401 "invalid key", byte for byte.
func TestKeyHolderRevokesOwnKey(t *testing.T) {
	e := newGatewayEnv(t, newFakeClock())
	e.addBox("revoke-box", "tok")
	const addr = "203.0.113.5"
	k := e.mintFrom(addr, false)
	expectError(t, e.post("revoke-box", k.Key, chatBody("m1", "q", false)), 503, "box offline")

	r := e.self("revoke", k.Key, addr).want(t, 200)
	if got := strings.TrimSpace(string(r.body)); got != `{"revoked":true}` {
		t.Fatalf("revoke answer %s, want {\"revoked\":true} alone", got)
	}
	expectError(t, e.post("revoke-box", k.Key, chatBody("m1", "q", false)), 401, "key revoked")
	if again := e.self("revoke", k.Key, addr).want(t, 200); !bytes.Equal(again.body, r.body) {
		t.Fatalf("second revoke %s, want %s", again.body, r.body)
	}
	stored, err := e.st.GetKey(t.Context(), k.KeyID)
	if err != nil || !stored.Disabled || stored.RevokedAt == nil || !stored.Revoked() {
		t.Fatalf("stored %+v %v: want disabled with revoked_at", stored, err)
	}
	first := *stored.RevokedAt

	// The pool and the apex routes that take a key give the same answer.
	r = e.do("POST", "/api/rooms", map[string]any{"title": "x"}, "Authorization", "Bearer "+k.Key)
	r.wantError(t, 401, "key revoked")

	// One answer for every key that is not a live key of this gateway.
	disabled := e.mintFrom("198.51.100.9", false)
	e.mustAdmin("disable-key", disabled.KeyID)
	madeUp := "ctk_" + strings.Repeat("a", 32)
	want := e.self("revoke", madeUp, addr).body
	for name, bearer := range map[string]string{
		"missing":  "",
		"disabled": disabled.Key,
		"key id":   k.KeyID,
		"label":    k.Label,
		"not ctk_": "cts_" + strings.Repeat("b", 52),
	} {
		got := e.self("revoke", bearer, addr)
		got.wantError(t, 401, "invalid key")
		if !bytes.Equal(got.body, want) {
			t.Errorf("%s: %s, want the made-up key's %s", name, got.body, want)
		}
	}
	expectError(t, e.post("revoke-box", disabled.Key, chatBody("m1", "q", false)), 401, "invalid key")
	expectError(t, e.post("revoke-box", madeUp, chatBody("m1", "q", false)), 401, "invalid key")
	if d, _ := e.st.GetKey(t.Context(), disabled.KeyID); d.RevokedAt != nil {
		t.Errorf("a revoke of an operator-disabled key recorded revoked_at")
	}

	// A later revoke keeps the first time.
	if s, _ := e.st.GetKey(t.Context(), k.KeyID); !s.RevokedAt.Equal(first) {
		t.Errorf("revoked_at moved from %v to %v", first, s.RevokedAt)
	}

	// Another site's page is refused before the key is read.
	other := e.mintFrom("198.51.100.10", false)
	e.self("revoke", other.Key, addr, "Origin", "https://elsewhere.example").wantError(t, 403, "cross-site")
	expectError(t, e.post("revoke-box", other.Key, chatBody("m1", "q", false)), 503, "box offline")
}

// TestFinderEndsLeakedKey: someone who finds a key, on another network, ends it with the key alone,
// and learns nothing of it from the answer. Replacing it gets the finder a fresh key that carries
// nothing of the old one: a new id and label, no note and no vouches, while the holder's key is
// refused.
func TestFinderEndsLeakedKey(t *testing.T) {
	e := newGatewayEnv(t, newFakeClock())
	e.addBox("finder-box", "tok")
	holder := e.mintFrom("203.0.113.5", false)
	e.mustAdmin("vouch", "key", holder.KeyID)
	leaked := e.mintFrom("203.0.113.5", false)
	e.mustAdmin("vouch", "key", leaked.KeyID)

	const finder = "2001:db8:99::7"
	r := e.self("revoke", holder.Key, finder).want(t, 200)
	for _, secret := range []string{holder.KeyID, holder.Label, "my phone", "steward"} {
		if bytes.Contains(r.body, []byte(secret)) {
			t.Errorf("the finder's answer %s names %q", r.body, secret)
		}
	}
	expectError(t, e.post("finder-box", holder.Key, chatBody("m1", "q", false)), 401, "key revoked")

	// Replace by a finder: the new key is an ordinary new key.
	var fresh keyResp
	e.self("replace", leaked.Key, finder).want(t, 200).decode(t, &fresh)
	if !keyRE.MatchString(fresh.Key) || fresh.Key == leaked.Key || fresh.KeyID == leaked.KeyID || fresh.Label == leaked.Label {
		t.Fatalf("replacement %+v shares something with %+v", fresh, leaked)
	}
	got, err := e.st.GetKey(t.Context(), fresh.KeyID)
	if err != nil || got.Note != "" || got.IP != finder {
		t.Fatalf("replacement row %+v %v: want no note and the finder's address", got, err)
	}
	var v struct {
		Count int `json:"count"`
	}
	e.do("GET", "/api/vouches?subject_type=key&subject_id="+fresh.Label, nil).want(t, 200).decode(t, &v)
	if v.Count != 0 {
		t.Errorf("the replacement holds %d vouches, want 0", v.Count)
	}
	if n := e.vouchRows(leaked.KeyID); n != 1 {
		t.Errorf("the old key holds %d vouch rows, want 1: its vouch stays with its id", n)
	}
	expectError(t, e.post("finder-box", leaked.Key, chatBody("m1", "q", false)), 401, "key revoked")
	e.self("replace", leaked.Key, finder).wantError(t, 401, "key revoked")
}

// TestKeyHolderReplacesOwnKey: replace returns a new key of the same kind and ends the old one,
// whose call answers 401 "key revoked" while the new key's passes. A session key's replacement is a
// session key. The mint limits apply, and a refused replace leaves the old key working. An owner key
// gets 403 and an expired session key its 401, while revoke ends either.
func TestKeyHolderReplacesOwnKey(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	e.addBox("replace-box", "tok")
	const addr = "203.0.113.5"
	old := e.mintFrom(addr, false)
	var next struct {
		keyResp
		ExpiresAt *string `json:"expires_at"`
	}
	e.self("replace", old.Key, addr).want(t, 200).decode(t, &next)
	if !keyRE.MatchString(next.Key) || next.Key == old.Key || next.ExpiresAt != nil {
		t.Fatalf("replacement %+v", next)
	}
	expectError(t, e.post("replace-box", old.Key, chatBody("m1", "q", false)), 401, "key revoked")
	expectError(t, e.post("replace-box", next.Key, chatBody("m1", "q", false)), 503, "box offline")

	sess := e.mintFrom(addr, true)
	var sessNext struct {
		keyResp
		ExpiresAt *string `json:"expires_at"`
	}
	e.self("replace", sess.Key, addr).want(t, 200).decode(t, &sessNext)
	if sessNext.ExpiresAt == nil {
		t.Fatalf("a session key's replacement %+v has no expires_at", sessNext)
	}

	// The address has made 5 keys this hour: the limit refuses the next replace, and the old key
	// stays live.
	e.mintFrom(addr, false)
	e.self("replace", sessNext.Key, addr).wantError(t, 429, "5 keys an hour")
	expectError(t, e.post("replace-box", sessNext.Key, chatBody("m1", "q", false)), 503, "box offline")
	e.mustAdmin("pause-keys", "on")
	e.self("replace", sessNext.Key, "198.51.100.1").wantError(t, 503, "paused")
	e.mustAdmin("pause-keys", "off")

	// An owner key: replace is the operator's, and revoke ends it.
	en := e.enroll("ownerbox", testCard("h"), "Owner box")
	e.self("replace", en.ownerKey, "198.51.100.2").wantError(t, 403, "rotate-owner-key")
	e.self("revoke", en.ownerKey, "198.51.100.2").want(t, 200)
	e.do("GET", "/api/vouches/mine", nil, "Authorization", "Bearer "+en.ownerKey).wantError(t, 401, "key revoked")

	// An expired session key.
	fc.Advance(sessionKeyTTL + time.Second)
	e.self("replace", sessNext.Key, "198.51.100.3").wantError(t, 401, "session ended")
	e.self("revoke", sessNext.Key, "198.51.100.3").want(t, 200)
	expectError(t, e.post("replace-box", sessNext.Key, chatBody("m1", "q", false)), 401, "key revoked")
}

// TestKeySelfRoutesRateLimit: revoke and replace share 30 requests a minute per client address;
// the 31st gets 429 with Retry-After 60, another address is served, and the window reopens after
// the minute.
func TestKeySelfRoutesRateLimit(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	madeUp := "ctk_" + strings.Repeat("c", 32)
	for i := 0; i < keySelfPerMinute; i++ {
		route := map[bool]string{true: "revoke", false: "replace"}[i%2 == 0]
		e.self(route, madeUp, "203.0.113.5").wantError(t, 401, "invalid key")
	}
	r := e.self("revoke", madeUp, "203.0.113.5")
	r.wantError(t, 429, "rate limit")
	if got := r.hdr.Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After %q, want 60", got)
	}
	e.self("revoke", madeUp, "203.0.113.6").wantError(t, 401, "invalid key")
	fc.Advance(time.Minute)
	e.self("revoke", madeUp, "203.0.113.5").wantError(t, 401, "invalid key")
}

// TestSecurityTxt: /.well-known/security.txt answers 200 in RFC 9116's fields, with an Expires
// under a year ahead, and tells a finder how to end a key.
func TestSecurityTxt(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	r := e.do("GET", "/.well-known/security.txt", nil).want(t, 200)
	if ct := r.hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type %q", ct)
	}
	body := string(r.body)
	for _, want := range []string{"Contact: mailto:sev@economyofwisdom.com", "Contact: https://github.com/economyofwisdom/communitytokens.org/security/advisories/new",
		"Policy: ", "Canonical: ", "/api/keys/revoke", "Authorization: Bearer ctk_"} {
		if !strings.Contains(body, want) {
			t.Errorf("security.txt lacks %q:\n%s", want, body)
		}
	}
	var expires time.Time
	for _, line := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(line, "Expires: "); ok {
			var err error
			if expires, err = time.Parse(time.RFC3339, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if now := fc.Now(); !expires.After(now) || expires.Sub(now) >= 365*24*time.Hour {
		t.Errorf("Expires %v, want within a year after %v", expires, now)
	}
	var probe map[string]any
	if json.Unmarshal(r.body, &probe) == nil {
		t.Error("security.txt is JSON")
	}
	_ = http.StatusOK
}
