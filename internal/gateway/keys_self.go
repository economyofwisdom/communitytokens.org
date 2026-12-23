package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// A key holder's own routes (#254, ADR 0045): POST /api/keys/revoke ends the key that
// Authorization: Bearer names, and POST /api/keys/replace ends it and returns a new key. Holding
// the key is the proof, so whoever finds a leaked key can end it too. Neither route takes a key id
// or a label, since the label is public in the ledger, and neither answer says anything of the old
// key: its id, label, note, vouches and calls stay out.
const (
	keySelfPerMinute = 30                   // revoke and replace requests per client address per rolling minute
	securityTxtTTL   = 180 * 24 * time.Hour // how far ahead security.txt's Expires lies (RFC 9116 asks for under a year)
)

// keySelfKey checks a request to a key holder's route and returns its key: a request from
// another site's page gets 403, one past keySelfPerMinute from its address 429, and a missing,
// made-up or operator-disabled key 401 "invalid key", one answer for all three. A key its holder
// revoked comes back with ok set, for the caller to answer.
func (g *Gateway) keySelfKey(w http.ResponseWriter, r *http.Request) (store.Key, bool) {
	if o := r.Header.Get("Origin"); o != "" && o != g.baseURL() {
		writeError(w, http.StatusForbidden, "cross-site requests are refused")
		return store.Key{}, false
	}
	if !g.keySelfIP.allow(clientIP(r), g.now(), keySelfPerMinute, 0) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return store.Key{}, false
	}
	raw, ok := bearer(r)
	if !ok || !strings.HasPrefix(raw, prefixKey) {
		writeError(w, http.StatusUnauthorized, "invalid key")
		return store.Key{}, false
	}
	k, err := g.st.KeyByHash(context.WithoutCancel(r.Context()), hashSecret(raw))
	switch {
	case errors.Is(err, store.ErrNoRows), err == nil && k.Disabled && !k.Revoked():
		writeError(w, http.StatusUnauthorized, "invalid key")
		return store.Key{}, false
	case err != nil:
		internalError(w, "key self-service", err)
		return store.Key{}, false
	}
	return k, true
}

// revokeOwnKey ends the key that Authorization names: consumer, session or owner key. It answers
// {"revoked":true}, again for a key revoked before, and the key's next call gets 401 "key revoked".
// An expired session key can be revoked as well.
func (g *Gateway) revokeOwnKey(w http.ResponseWriter, r *http.Request) {
	k, ok := g.keySelfKey(w, r)
	if !ok {
		return
	}
	if !k.Revoked() {
		if err := g.st.RevokeKey(context.WithoutCancel(r.Context()), k.ID, g.now()); err != nil {
			internalError(w, "key revoke", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

// replaceOwnKey mints a new consumer key under the key limits, of the same kind (a session key
// for a session key), and then revokes the key that Authorization names. The new key carries
// nothing of the old: a new id and label, no note and no vouches. An owner key gets 403, since
// owner key rotation stays with the operator (#117), and a revoked or expired key gets its 401.
func (g *Gateway) replaceOwnKey(w http.ResponseWriter, r *http.Request) {
	k, ok := g.keySelfKey(w, r)
	if !ok {
		return
	}
	switch {
	case k.Revoked():
		writeError(w, http.StatusUnauthorized, errMsgKeyRevoked)
		return
	case k.IsExpired(g.now()):
		writeError(w, http.StatusUnauthorized, errMsgSessionEnded)
		return
	case k.OwnerBox != "":
		writeError(w, http.StatusForbidden, "an owner key is replaced by the operator with admin rotate-owner-key")
		return
	}
	resp, ok := g.mintKey(w, r, k.ExpiresAt != nil, "")
	if !ok {
		return // the refusal is written, and the old key still works
	}
	if err := g.st.RevokeKey(context.WithoutCancel(r.Context()), k.ID, g.now()); err != nil {
		internalError(w, "key replace", err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// securityTxt is /.well-known/security.txt (RFC 9116): the contacts SECURITY.md names, and how
// whoever finds a key ends it.
func (g *Gateway) securityTxt(w http.ResponseWriter, _ *http.Request) {
	base := g.baseURL()
	expires := g.now().UTC().Add(securityTxtTTL).Truncate(24 * time.Hour).Format(time.RFC3339)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "max-age=86400")
	_, _ = w.Write([]byte("Contact: https://github.com/economyofwisdom/communitytokens.org/security/advisories/new\n" +
		"Contact: mailto:sev@economyofwisdom.com\n" +
		"Expires: " + expires + "\n" +
		"Policy: https://github.com/economyofwisdom/communitytokens.org/blob/main/SECURITY.md\n" +
		"Preferred-Languages: en\n" +
		"Canonical: " + base + "/.well-known/security.txt\n" +
		"\n" +
		"# Found a key that starts with ctk_? End it, with no need to say whose it is:\n" +
		"# curl -X POST -H \"Authorization: Bearer ctk_the_key_you_found\" " + base + "/api/keys/revoke\n" +
		"# The answer is {\"revoked\":true}, and every call with the key is refused from then on.\n"))
}
