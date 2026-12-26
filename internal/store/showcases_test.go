package store

import (
	"errors"
	"testing"
	"time"
)

// TestReleaseMovesShowcases: ReleaseBox gives the box's pages to its owner key, or to an owner no
// caller has when the box had no key, and leaves every other page and column as it was.
func TestReleaseMovesShowcases(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	for _, b := range []Box{{Name: "sev", OwnerKeyID: "k1"}, {Name: "keyless"}, {Name: "studio", OwnerKeyID: "k2"}} {
		b.CreatedAt = at
		must(t, s.InsertBox(ctx, b))
	}
	want := map[string]Showcase{}
	for _, box := range []string{"sev", "keyless", "studio"} {
		sc := Showcase{ID: box + "-page", OwnerID: "box:" + box, OwnerBox: box, Publisher: box, Title: "T", Summary: "S",
			CodeBox: "sev", NodesJSON: `[{"box":"sev"}]`, ItemCount: 3, UpdatedAt: at, HTML: "<h1>" + box + "</h1>"}
		must(t, s.UpsertShowcase(ctx, sc))
		want[sc.ID] = sc
	}
	must(t, s.ReleaseBox(ctx, "sev"))
	must(t, s.ReleaseBox(ctx, "keyless"))
	for id, owner := range map[string]string{"sev-page": "key:k1", "keyless-page": "released:keyless"} {
		sc := want[id]
		sc.OwnerID, sc.OwnerBox = owner, ""
		want[id] = sc
	}
	for id, sc := range want {
		if got, err := s.GetShowcase(ctx, id); err != nil || got != sc {
			t.Errorf("%s after the releases:\n%+v %v\nwant\n%+v", id, got, err, sc)
		}
	}
	next := want["sev-page"]
	next.OwnerID, next.OwnerBox = "box:sev", "sev"
	if err := s.UpsertShowcase(ctx, next); !errors.Is(err, ErrShowcaseOwner) {
		t.Errorf("the next holder's update: %v, want ErrShowcaseOwner", err)
	}
}
