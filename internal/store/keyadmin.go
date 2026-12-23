package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrRetiredOwnerKey reports that a key is the owner key of a box that rotate-owner-key gave a new
// one: the key keeps its owner_box, and with it the box's owner rights, so it stays disabled.
var ErrRetiredOwnerKey = errors.New("retired owner key")

// KeyByRef returns the key whose id is ref or, failing that, the one key whose label is ref. It is
// for the operator: a label that several keys share gets an error naming their ids. sql.ErrNoRows
// when no key matches.
func (s *Store) KeyByRef(ctx context.Context, ref string) (Key, error) {
	k, err := s.GetKey(ctx, ref)
	if !errors.Is(err, sql.ErrNoRows) {
		return k, err
	}
	var ids []string
	if err := scanRows(ctx, s.db, scanString(&ids), `SELECT id FROM keys WHERE label=? ORDER BY id`, ref); err != nil {
		return Key{}, err
	}
	switch len(ids) {
	case 0:
		return Key{}, sql.ErrNoRows
	case 1:
		return s.GetKey(ctx, ids[0])
	default:
		return Key{}, fmt.Errorf("label %s matches %d keys (%s); give the key id", ref, len(ids), strings.Join(ids, ", "))
	}
}

// EnableKey clears the disabled flag of the key KeyByRef finds for ref, and returns the key as it
// was before. A key that holds a box enables only while it is that box's owner key: a retired one
// gets ErrRetiredOwnerKey and stays as it is. The check and the write are one statement, so a
// rotation between them cannot slip past it.
func (s *Store) EnableKey(ctx context.Context, ref string) (Key, error) {
	k, err := s.KeyByRef(ctx, ref)
	if err != nil || !k.Disabled {
		return k, err
	}
	err = changed(s.db.ExecContext(ctx, `UPDATE keys SET disabled=0 WHERE id=? AND (owner_box=''
  OR EXISTS (SELECT 1 FROM boxes b WHERE b.name=keys.owner_box AND b.owner_key_id=keys.id))`, k.ID))
	if errors.Is(err, ErrStale) {
		return k, ErrRetiredOwnerKey
	}
	return k, err
}

// IsRetiredOwnerKey reports whether k holds a box whose owner key is now another one.
func (s *Store) IsRetiredOwnerKey(ctx context.Context, k Key) (bool, error) {
	if k.OwnerBox == "" {
		return false, nil
	}
	var current bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM boxes WHERE name=? AND owner_key_id=?)`, k.OwnerBox, k.ID).Scan(&current)
	return !current, err
}

// KeyBoxRows counts one key's ledger rows on one box with one status (KeyLedgerRows).
type KeyBoxRows struct {
	Box    string
	Status int
	N      int
}

// KeyCount counts one key's ledger rows over a window (TopKeys), with the key's label, owner box
// and disabled flag.
type KeyCount struct {
	KeyID, Label, OwnerBox string
	Disabled               bool
	N                      int
}

// KeyLedgerRows counts the ledger rows of the key keyID by box and status, every row included,
// sorted by box and status. It scans the usage table, which has no index on key_id.
func (s *Store) KeyLedgerRows(ctx context.Context, keyID string) ([]KeyBoxRows, error) {
	out := []KeyBoxRows{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var r KeyBoxRows
		err := rows.Scan(&r.Box, &r.Status, &r.N)
		out = append(out, r)
		return err
	}, `SELECT box, status, COUNT(*) FROM usage WHERE key_id=? GROUP BY box, status ORDER BY box, status`, keyID)
	return out, err
}

// TopKeys counts each key's ledger rows from since on, every row included, most rows first and
// then by key id. A row whose key is gone has an empty label and owner box.
func (s *Store) TopKeys(ctx context.Context, since time.Time) ([]KeyCount, error) {
	out := []KeyCount{}
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var r KeyCount
		err := rows.Scan(&r.KeyID, &r.Label, &r.OwnerBox, &r.Disabled, &r.N)
		out = append(out, r)
		return err
	}, `SELECT u.key_id, COALESCE(k.label,''), COALESCE(k.owner_box,''), COALESCE(k.disabled,0), COUNT(*) AS n
FROM usage u LEFT JOIN keys k ON k.id=u.key_id WHERE u.ts>=? GROUP BY u.key_id ORDER BY n DESC, u.key_id`, since.Unix())
	return out, err
}
