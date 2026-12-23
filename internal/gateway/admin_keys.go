package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// topKeysShown is how many keys top-keys lists before it counts the rest on one line.
const topKeysShown = 20

// adminKeys runs enable-key, key-info and top-keys. Each takes a key by id or by the label the
// ledger shows, as disable-key does, and refuses a label several keys share by naming their ids.
// The two reads write nothing, and they print no hash, address, note or secret: only the key's id,
// its label and counts.
func adminKeys(ctx context.Context, st *store.Store, cmd string, rest []string, out io.Writer, now time.Time) error {
	done := func(format string, a ...any) error {
		if _, err := fmt.Fprintf(out, format, a...); err != nil {
			return fmt.Errorf("%s is done, but writing its result failed: %w", cmd, err)
		}
		return nil
	}
	if cmd == "top-keys" {
		since, err := sinceDays(cmd, rest, now)
		if err != nil {
			return err
		}
		return topKeys(ctx, st, since, done)
	}
	if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
		return fmt.Errorf("%s needs one argument, the key's ID or label\n%s", cmd, AdminUsage)
	}
	ref := strings.TrimSpace(rest[0])
	var k store.Key
	var err error
	if cmd == "enable-key" {
		k, err = st.EnableKey(ctx, ref)
	} else {
		k, err = st.KeyByRef(ctx, ref)
	}
	switch {
	case errors.Is(err, store.ErrNoRows):
		return fmt.Errorf("no key with id or label %s", ref)
	case errors.Is(err, store.ErrRetiredOwnerKey):
		return fmt.Errorf("key %s (label %s) is the retired owner key of box %s: rotate-owner-key %s issues a new one",
			k.ID, k.Label, k.OwnerBox, k.OwnerBox)
	case err != nil:
		return err
	}
	if cmd == "key-info" {
		return keyInfo(ctx, st, k, done)
	}
	if !k.Disabled {
		return done("key %s (label %s) is already enabled\n", k.ID, k.Label)
	}
	if k.IsExpired(now) {
		return done("key %s (label %s) enabled; its session ended at %s, so it still answers 401\n",
			k.ID, k.Label, k.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return done("key %s (label %s) enabled\n", k.ID, k.Label)
}

// keyInfo writes key-info's record of k with done.
func keyInfo(ctx context.Context, st *store.Store, k store.Key, done func(string, ...any) error) error {
	owner := "-"
	if k.OwnerBox != "" {
		owner = k.OwnerBox
		retired, err := st.IsRetiredOwnerKey(ctx, k)
		if err != nil {
			return err
		}
		if retired {
			owner += " (retired owner key)"
		}
	}
	expires := "-"
	if k.ExpiresAt != nil {
		expires = k.ExpiresAt.UTC().Format(time.RFC3339)
	}
	vouchers, err := st.ActiveVouchers(ctx, store.VouchSubjectKey, k.ID)
	if err != nil {
		return err
	}
	vouches := "0"
	if len(vouchers) > 0 {
		vouches = fmt.Sprintf("%d counting: %s", len(vouchers), strings.Join(vouchers, ", "))
	}
	rows, err := st.KeyLedgerRows(ctx, k.ID)
	if err != nil {
		return err
	}
	total := 0
	for _, r := range rows {
		total += r.N
	}
	var b strings.Builder
	fmt.Fprintf(&b, "id         %s\nlabel      %s\nowner box  %s\ncreated    %s\nexpires    %s\ndisabled   %s\nvouches    %s\nledger     %d %s\n",
		k.ID, orDash(k.Label), owner, k.CreatedAt.UTC().Format(time.RFC3339), expires,
		map[bool]string{true: "yes", false: "no"}[k.Disabled], vouches, total, plural(total, "row", "rows"))
	if len(rows) > 0 {
		b.WriteString("BOX                       STATUS  ROWS\n")
		for _, r := range rows {
			fmt.Fprintf(&b, "%-24s  %-6d  %4d\n", r.Box, r.Status, r.N)
		}
	}
	return done("%s", b.String())
}

// topKeys writes the topKeysShown keys with the most ledger rows from since on, and a line that
// counts the rest, with done.
func topKeys(ctx context.Context, st *store.Store, since time.Time, done func(string, ...any) error) error {
	counts, err := st.TopKeys(ctx, since)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("KEY LABEL  KEY ID                OWNER BOX                 ROWS\n")
	for i, c := range counts {
		if i == topKeysShown {
			keys, n := len(counts)-i, 0
			for _, r := range counts[i:] {
				n += r.N
			}
			fmt.Fprintf(&b, "and %d more %s with %d %s\n", keys, plural(keys, "key", "keys"), n, plural(n, "row", "rows"))
			break
		}
		line := fmt.Sprintf("%-9s  %-20s  %-24s  %4d", orDash(c.Label), orDash(c.KeyID),
			orDash(c.OwnerBox), c.N)
		if c.Disabled {
			line += "  disabled"
		}
		b.WriteString(line + "\n")
	}
	return done("%s", b.String())
}

// orDash is s, or a dash for "".
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// plural is one for n of 1, and many otherwise.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
