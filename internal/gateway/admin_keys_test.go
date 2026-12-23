package gateway

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// dumpTables is toolEnv.dumpTables for any gateway env: every row of every table, as text.
func (e *gwEnv) dumpTables() string {
	e.t.Helper()
	return (&toolEnv{gwEnv: e}).dumpTables()
}

// TestAdminEnableKey: admin enable-key, by id or by the label the ledger shows, clears a key's
// disabled flag, and the serving gateway answers the key's next call with 200. It refuses an
// unknown key, a label two keys share (naming both ids) and an owner key that rotate-owner-key
// retired, each changing no row. The owner key of a released box enables as a consumer key.
func TestAdminEnableKey(t *testing.T) {
	e := newGatewayEnv(t, nil)
	if !strings.Contains(AdminUsage, "\n  enable-key ID ") {
		t.Errorf("AdminUsage lacks enable-key:\n%s", AdminUsage)
	}
	card := testCard("sevs-mbp")
	en := e.enroll("sevslaptop", card, "")
	a := e.connectCard("sevslaptop", en.token, true, &card)
	var k keyResp
	e.do("POST", "/api/keys", map[string]any{"accept": true}).want(t, 200).decode(t, &k)
	served := func(when string) {
		t.Helper()
		res := e.postAsync("sevslaptop", k.Key, chatBody("qwen4:35b-a3b", "q", true))
		a.answer(a.nextReq().ID, "ok")
		if r := recv(t, res); r.status != 200 {
			t.Fatalf("%s: got %d %s, want 200", when, r.status, r.body)
		}
	}
	served("before disable-key")
	e.mustAdmin("disable-key", k.KeyID)
	expectError(t, e.post("sevslaptop", k.Key, chatBody("qwen4:35b-a3b", "q", true)), 401, "invalid key")

	if out := e.mustAdmin("enable-key", k.KeyID); out != fmt.Sprintf("key %s (label %s) enabled\n", k.KeyID, k.Label) {
		t.Errorf("enable-key printed %q", out)
	}
	served("after enable-key by id")
	if out := e.mustAdmin("enable-key", k.Label); out != fmt.Sprintf("key %s (label %s) is already enabled\n", k.KeyID, k.Label) {
		t.Errorf("enable-key on an enabled key printed %q", out)
	}
	e.mustAdmin("disable-key", k.Label)
	e.mustAdmin("enable-key", k.Label)
	served("after enable-key by label")

	for _, sk := range []store.Key{
		{ID: "key_dup_one", Label: "dup999", Hash: hashSecret("ctk_dup999one"), CreatedAt: time.Now().UTC(), Disabled: true},
		{ID: "key_dup_two", Label: "dup999", Hash: hashSecret("ctk_dup999two"), CreatedAt: time.Now().UTC(), Disabled: true},
	} {
		if err := e.st.InsertKey(t.Context(), sk); err != nil {
			t.Fatal(err)
		}
	}
	oldOwner, err := e.st.KeyByHash(t.Context(), hashSecret(en.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("rotate-owner-key", "sevslaptop")
	before := e.dumpTables()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"enable-key", "dup999"}, "label dup999 matches 2 keys (key_dup_one, key_dup_two); give the key id"},
		{[]string{"enable-key", "nosuch"}, "no key with id or label nosuch"},
		{[]string{"enable-key", oldOwner.ID}, "is the retired owner key of box sevslaptop: rotate-owner-key sevslaptop issues a new one"},
		{[]string{"enable-key", oldOwner.Label}, "is the retired owner key of box sevslaptop"},
		{[]string{"enable-key"}, "enable-key needs one argument"},
		{[]string{"enable-key", "a", "b"}, "enable-key needs one argument"},
	} {
		out, err := e.admin(tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out != "" {
			t.Errorf("admin %q: %v, printed %q; want a refusal saying %q", tc.args, err, out, tc.want)
		}
	}
	if after := e.dumpTables(); after != before {
		t.Errorf("a refused enable-key changed the database:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// The current owner key disables and enables like any other.
	newOwner, err := e.st.GetKey(t.Context(), mustBox(t, e, "sevslaptop").OwnerKeyID)
	if err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("disable-key", newOwner.ID)
	if out := e.mustAdmin("enable-key", newOwner.ID); !strings.HasSuffix(out, " enabled\n") {
		t.Errorf("enable-key on the current owner key printed %q", out)
	}

	// A released box's owner key holds no box, so it enables as a consumer key.
	gone := e.enroll("gonebox", testCard("gone-host"), "")
	goneKey, err := e.st.KeyByHash(t.Context(), hashSecret(gone.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	e.mustAdmin("disable-key", goneKey.ID)
	e.mustAdmin("release-name", "gonebox")
	e.mustAdmin("enable-key", goneKey.ID)
	if got, err := e.st.GetKey(t.Context(), goneKey.ID); err != nil || got.Disabled || got.OwnerBox != "" {
		t.Errorf("the released box's key after enable-key: %+v %v, want enabled with no owner box", got, err)
	}

	// A session key that has ended enables, and the output says it still answers 401.
	ended := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := e.st.InsertKey(t.Context(), store.Key{ID: "key_session", Label: "se5678", Hash: hashSecret("ctk_se5678"),
		CreatedAt: ended.Add(-time.Hour), ExpiresAt: &ended, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if out, want := e.mustAdmin("enable-key", "key_session"),
		"key key_session (label se5678) enabled; its session ended at 2026-12-01T12:00:00Z, so it still answers 401\n"; out != want {
		t.Errorf("enable-key on an ended session key printed %q, want %q", out, want)
	}
}

func mustBox(t *testing.T, e *gwEnv, name string) store.Box {
	t.Helper()
	b, err := e.st.GetBox(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestAdminKeyInfo: admin key-info prints one key's record: id, label, owner box (a retired owner
// key marked), creation and expiry times, the disabled flag, the vouches that count, and its ledger
// rows by box and status. It prints no hash, address, note or secret, refuses an unknown key and a
// shared label, and changes no table.
func TestAdminKeyInfo(t *testing.T) {
	fc := clockAt(time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC))
	e := newGatewayEnv(t, fc)
	if !strings.Contains(AdminUsage, "\n  key-info ID ") {
		t.Errorf("AdminUsage lacks key-info:\n%s", AdminUsage)
	}
	aliceEn := e.enroll("alice", testCard("alice-host"), "")
	e.enroll("bob", testCard("bob-host"), "")
	const secret = "ctk_in1234secretsecretsecretsecret"
	created := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	for _, k := range []store.Key{
		{ID: "key_info1", Label: "in1234", Hash: hashSecret(secret), CreatedAt: created, IP: "203.0.113.5", Note: "my phone"},
		{ID: "key_other", Label: "ot5678", Hash: hashSecret("ctk_ot5678"), CreatedAt: created},
		{ID: "key_dup_one", Label: "dup999", Hash: hashSecret("ctk_dup999one"), CreatedAt: created},
		{ID: "key_dup_two", Label: "dup999", Hash: hashSecret("ctk_dup999two"), CreatedAt: created},
	} {
		if err := e.st.InsertKey(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	e.mustAdmin("vouch", "key", "in1234", "alice")
	e.mustAdmin("vouch", "key", "in1234")
	for range 3 {
		e.insertUsage("alice", "key_info1", 200, intp(10), intp(20))
	}
	e.insertUsage("alice", "key_info1", 500, nil, nil)
	e.insertUsage("bob", "key_info1", 200, intp(10), intp(20))
	e.insertUsage("bob", "key_info1", 200, intp(10), intp(20))
	e.insertUsage("bob", "key_other", 200, intp(10), intp(20))

	before := e.dumpTables()
	out := e.mustAdmin("key-info", "in1234")
	want := `id         key_info1
label      in1234
owner box  -
created    2026-12-14T18:00:00Z
expires    -
disabled   no
vouches    2 counting: alice, steward
ledger     6 rows
BOX                       STATUS  ROWS
alice                     200        3
alice                     500        1
bob                       200        2
`
	if out != want {
		t.Errorf("key-info printed:\n%s\nwant:\n%s", out, want)
	}
	if again := e.mustAdmin("key-info", "key_info1"); again != out {
		t.Errorf("key-info by id printed:\n%s\nwant the same as by label:\n%s", again, out)
	}
	for _, hidden := range []string{hashSecret(secret), secret, "203.0.113.5", "my phone"} {
		if strings.Contains(out, hidden) {
			t.Errorf("key-info printed %q", hidden)
		}
	}

	// An owner key names its box, and after rotate-owner-key it is marked retired.
	owner, err := e.st.KeyByHash(t.Context(), hashSecret(aliceEn.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	if out := e.mustAdmin("key-info", owner.ID); !strings.Contains(out, "\nowner box  alice\n") ||
		!strings.Contains(out, "\ndisabled   no\n") || !strings.Contains(out, "\nledger     0 rows\n") ||
		strings.Contains(out, "BOX ") {
		t.Errorf("key-info on alice's owner key printed:\n%s", out)
	}
	if after := e.dumpTables(); after != before {
		t.Errorf("key-info changed the database:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	e.mustAdmin("rotate-owner-key", "alice")
	if out := e.mustAdmin("key-info", owner.ID); !strings.Contains(out, "\nowner box  alice (retired owner key)\n") ||
		!strings.Contains(out, "\ndisabled   yes\n") {
		t.Errorf("key-info on alice's retired owner key printed:\n%s", out)
	}
	// alice's owner key changed, so her vouch still counts: it rides on the box's current owner key.
	if out := e.mustAdmin("key-info", "key_info1"); !strings.Contains(out, "\nvouches    2 counting: alice, steward\n") {
		t.Errorf("key-info after the rotation printed:\n%s", out)
	}

	before = e.dumpTables()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"key-info", "dup999"}, "label dup999 matches 2 keys (key_dup_one, key_dup_two); give the key id"},
		{[]string{"key-info", "nosuch"}, "no key with id or label nosuch"},
		{[]string{"key-info"}, "key-info needs one argument"},
	} {
		out, err := e.admin(tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out != "" {
			t.Errorf("admin %q: %v, printed %q; want a refusal saying %q", tc.args, err, out, tc.want)
		}
	}
	if after := e.dumpTables(); after != before {
		t.Errorf("a refused key-info changed the database")
	}
}

// TestAdminTopKeys: admin top-keys [DAYS] ranks keys by their ledger rows over DAYS UTC days, today
// included (7 by default), most rows first: label, id, owner box and rows, a disabled key marked.
// It prints the 20 busiest and a count of the rest, refuses a DAYS that is not a whole number of 1
// or more, and changes no table.
func TestAdminTopKeys(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	fc := clockAt(t0)
	e := newGatewayEnv(t, fc)
	if !strings.Contains(AdminUsage, "\n  top-keys [DAYS] ") {
		t.Errorf("AdminUsage lacks top-keys:\n%s", AdminUsage)
	}
	aliceEn := e.enroll("alice", testCard("alice-host"), "")
	owner, err := e.st.KeyByHash(t.Context(), hashSecret(aliceEn.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []store.Key{
		{ID: "key_a", Label: "aaaaaa", Hash: hashSecret("ctk_aaaaaa"), CreatedAt: t0},
		{ID: "key_b", Label: "bbbbbb", Hash: hashSecret("ctk_bbbbbb"), CreatedAt: t0},
	} {
		if err := e.st.InsertKey(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(at time.Time, box, keyID string, n int) {
		fc.set(at)
		for range n {
			e.insertUsage(box, keyID, 200, intp(1), intp(1))
		}
	}
	rows(t0, "alice", "key_a", 5)
	rows(t0.Add(-time.Hour), "alice", "key_b", 3)
	rows(t0.AddDate(0, 0, -8), "alice", "key_b", 10)
	rows(t0.AddDate(0, 0, -2), "alice", owner.ID, 4)
	fc.set(t0)
	e.mustAdmin("disable-key", owner.ID)

	head := "KEY LABEL  KEY ID                OWNER BOX                 ROWS\n"
	line := func(label, id, box string, n int, disabled bool) string {
		s := fmt.Sprintf("%-9s  %-20s  %-24s  %4d", label, id, box, n)
		if disabled {
			s += "  disabled"
		}
		return s + "\n"
	}
	before := e.dumpTables()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, head + line("aaaaaa", "key_a", "-", 5, false) + line(owner.Label, owner.ID, "alice", 4, true) +
			line("bbbbbb", "key_b", "-", 3, false)},
		{[]string{"1"}, head + line("aaaaaa", "key_a", "-", 5, false) + line("bbbbbb", "key_b", "-", 3, false)},
		{[]string{"30"}, head + line("bbbbbb", "key_b", "-", 13, false) + line("aaaaaa", "key_a", "-", 5, false) +
			line(owner.Label, owner.ID, "alice", 4, true)},
	} {
		if out := e.mustAdmin(append([]string{"top-keys"}, tc.args...)...); out != tc.want {
			t.Errorf("top-keys %q printed:\n%s\nwant:\n%s", tc.args, out, tc.want)
		}
	}
	for _, bad := range [][]string{{"0"}, {"-1"}, {"week"}, {"1", "2"}} {
		out, err := e.admin(append([]string{"top-keys"}, bad...)...)
		if err == nil || out != "" {
			t.Errorf("top-keys %q: %v, printed %q; want a refusal", bad, err, out)
		}
	}
	if after := e.dumpTables(); after != before {
		t.Errorf("top-keys changed the database:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// Past 20 keys, the rest are counted on one line.
	for i := range 22 {
		id := fmt.Sprintf("key_many%02d", i)
		if err := e.st.InsertKey(t.Context(), store.Key{ID: id, Label: fmt.Sprintf("ma%04d", i), Hash: hashSecret("ctk_" + id), CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
		rows(t0, "alice", id, 1)
	}
	out := e.mustAdmin("top-keys", "1")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 22 || lines[0] != strings.TrimSuffix(head, "\n") ||
		lines[21] != "and 4 more keys with 4 rows" {
		t.Errorf("top-keys 1 over 24 keys printed %d lines:\n%s", len(lines), out)
	}
}
