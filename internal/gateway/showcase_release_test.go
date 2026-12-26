package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/store"
)

// TestShowcaseStaysWithItsPublisherAfterRelease: release-name keeps a box's published pages as they
// are and moves them to the key that owned the box. The next holder of the name publishes pages of
// its own, and the former owner updates the old ones once their key, now an ordinary one, is
// vouched for.
func TestShowcaseStaysWithItsPublisherAfterRelease(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	first := e.enroll("sev", testCard("sev-mac"), "Sev MacBook")
	apr := e.enroll("apr", testCard("apr-rig"), "April Rig")
	post := func(key, slug, html string) apiResp {
		fc.Advance(showcaseMinGap)
		return e.do("POST", "/api/showcase", map[string]any{"slug": slug, "title": "Icons", "code_box": "sev", "html": html},
			"Authorization", "Bearer "+key)
	}
	page := func(slug string) (showcaseMeta, string) {
		t.Helper()
		var list []showcaseMeta
		e.do("GET", "/api/showcase", nil).want(t, http.StatusOK).decode(t, &list)
		for _, m := range list {
			if m.ID == slug {
				return m, string(e.do("GET", m.PreviewURL, nil).want(t, http.StatusOK).body)
			}
		}
		t.Fatalf("no page %s in %+v", slug, list)
		return showcaseMeta{}, ""
	}
	post(first.ownerKey, "icons", "<h1>first</h1>").want(t, http.StatusOK)
	post(apr.ownerKey, "april", "<h1>april</h1>").want(t, http.StatusOK)
	before, _ := page("icons")

	e.mustAdmin("release-name", "sev")
	after, html := page("icons")
	if html != "<h1>first</h1>" || !after.UpdatedAt.Equal(before.UpdatedAt) || after.Publisher != "sev" || len(after.Nodes) != 1 {
		t.Errorf("the released box's page reads %+v %q, want it as published: %+v", after, html, before)
	}
	if after.OwnerBox != "" {
		t.Errorf("the page names %q as its owner's box, want none after the release", after.OwnerBox)
	}

	next := e.enroll("sev", testCard("someone-else"), "")
	post(next.ownerKey, "icons", "<h1>next</h1>").wantError(t, http.StatusForbidden, "another publisher")
	if _, html := page("icons"); html != "<h1>first</h1>" {
		t.Errorf("the page after the next holder's post: %q", html)
	}
	post(next.ownerKey, "icons-2", "<h1>next</h1>").want(t, http.StatusOK)
	if m, _ := page("icons-2"); m.OwnerBox != "sev" {
		t.Errorf("the next holder's own page %+v", m)
	}
	post(apr.ownerKey, "april", "<h1>april 2</h1>").want(t, http.StatusOK)

	post(first.ownerKey, "icons", "<h1>first 2</h1>").wantError(t, http.StatusForbidden, "vouched")
	k, err := e.st.KeyByHash(t.Context(), hashSecret(first.ownerKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, k.ID, "apr", fc.Now()); err != nil {
		t.Fatal(err)
	}
	post(first.ownerKey, "icons", "<h1>first 2</h1>").want(t, http.StatusOK)
	if m, html := page("icons"); !strings.Contains(html, "first 2") || m.Publisher != k.Label || m.OwnerBox != "" {
		t.Errorf("the former owner's update reads %+v %q", m, html)
	}
}
