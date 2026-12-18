package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// TestSetBoxSwitchedOff: the steward's switch is one column on the box's row. Every read of the
// row carries it, setting it twice is the same as once, and an unknown name is ErrNoRows.
func TestSetBoxSwitchedOff(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	if err := s.InsertBox(ctx, Box{Name: "studio", TokenHash: "th", CreatedAt: time.Unix(1_800_000_000, 0)}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.GetBox(ctx, "studio"); err != nil || b.SwitchedOff {
		t.Fatalf("a new box: %+v %v, want it switched on", b, err)
	}
	if err := s.SetBoxSwitchedOff(ctx, "nobody", true); !errors.Is(err, ErrNoRows) {
		t.Fatalf("an unknown box: %v, want ErrNoRows", err)
	}
	for _, off := range []bool{true, true, false, false} {
		if err := s.SetBoxSwitchedOff(ctx, "studio", off); err != nil {
			t.Fatalf("switched off %v: %v", off, err)
		}
		b, err := s.GetBox(ctx, "studio")
		if err != nil || b.SwitchedOff != off {
			t.Fatalf("GetBox after switched off %v: %+v %v", off, b, err)
		}
		if b, err := s.BoxByTokenHash(ctx, "th"); err != nil || b.SwitchedOff != off {
			t.Fatalf("BoxByTokenHash after switched off %v: %+v %v", off, b, err)
		}
		if bs, err := s.ListBoxes(ctx); err != nil || len(bs) != 1 || bs[0].SwitchedOff != off {
			t.Fatalf("ListBoxes after switched off %v: %+v %v", off, bs, err)
		}
		if b.Disabled {
			t.Fatal("the switch disabled the box")
		}
	}
}

// TestOpenAddsSwitchedOff: a database made before boxes.switched_off, as production's is, gains
// the column when the gateway opens it, and each box reads as switched on.
func TestOpenAddsSwitchedOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ct.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		schemaBeforeAddedColumns,
		`INSERT INTO boxes (name, token_hash, created_at) VALUES ('studio', 'th', 1800000000)`,
	} {
		if _, err := old.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if b, err := s.GetBox(t.Context(), "studio"); err != nil || b.SwitchedOff {
		t.Fatalf("GetBox on the older row: %+v %v, want it switched on", b, err)
	}
	if bs, err := s.ListBoxes(t.Context()); err != nil || len(bs) != 1 || bs[0].SwitchedOff {
		t.Fatalf("ListBoxes on the older row: %+v %v, want one box switched on", bs, err)
	}
	if err := s.SetBoxSwitchedOff(t.Context(), "studio", true); err != nil {
		t.Fatalf("box-off on the older row: %v", err)
	}
}
