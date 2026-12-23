package web

import (
	"strings"
	"testing"
)

// TestPagesOfferRevoke: the messenger offers Revoke key beside Forget key on the site, which sends
// the key to POST /api/keys/revoke and then forgets it as Forget does, stored session included; a
// revoked key's 401 says so. The landing page's key panel offers Revoke key and Replace key, each
// with the key as the bearer and neither in an address (#254, ADR 0045).
func TestPagesOfferRevoke(t *testing.T) {
	html, js := readChat(t, "messenger.html"), readChat(t, "messenger.js")
	if !strings.Contains(html, `<button id="key-revoke" class="btn btn-sm" type="button" hidden`) {
		t.Error("messenger.html lacks the hidden Revoke key button")
	}
	revoke := chatFunc(t, js, "revokeKey")
	for _, want := range []string{`getJSON("/api/keys/revoke", {}, key)`, `forgetKey(`, `dataset.armed`} {
		if !strings.Contains(revoke, want) {
			t.Errorf("revokeKey lacks %q", want)
		}
	}
	if !strings.Contains(chatFunc(t, js, "showKey"), `ui.keyRevoke.hidden = !ON_SITE || key === ""`) {
		t.Error("showKey does not hide Revoke key off the site or without a key")
	}
	if !strings.Contains(chatFunc(t, js, "refusedKeyNote"), `"key revoked"`) {
		t.Error("refusedKeyNote does not name a revoked key")
	}

	page, app := read(t, "index.html"), read(t, "app.js")
	for _, want := range []string{`id="key-revoke"`, `id="key-replace"`, `id="key-self-message"`, `Whoever finds a key can revoke it too.`} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	for _, want := range []string{
		`call("POST", "/api/keys/revoke", { headers: { Authorization: "Bearer " + consumerKey } })`,
		`call("POST", "/api/keys/replace", { headers: { Authorization: "Bearer " + consumerKey } })`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if strings.Contains(app, `/api/keys/revoke?`) || strings.Contains(app, `/api/keys/replace?`) {
		t.Error("app.js puts something in the key routes' address")
	}
}
