package store

import (
	"context"
	"database/sql"
)

// Decode is one served call's decode: the completion tokens the engine reported and the
// milliseconds from the call's first token to its end.
type Decode struct {
	CompletionTokens int
	DecodeMS         int
}

// decodeRows keeps the usage rows that carry a decode: a served (2xx) call outside the tests with
// the engine's completion count and a first-token time, which only a streamed answer has, and
// time after that first token. The partial index usage_decodes holds these rows alone, so a
// model's newest decodes are found without reading its other calls.
const decodeRows = `status BETWEEN 200 AND 299 AND test=0 AND completion_tokens IS NOT NULL ` +
	`AND ttft_ms IS NOT NULL AND duration_ms>ttft_ms`

// migrateDecodeIndex makes usage_decodes. It runs in Open's transaction, after addedColumns.
func migrateDecodeIndex(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS usage_decodes ON usage(box, model, ts) WHERE `+decodeRows)
	return err
}

// sqlModelDecodes reads one box and model's newest decodes through usage_decodes. Rows from
// before the box was created count for nothing, so a released name's history stays off the card
// of the box that takes the name next.
const sqlModelDecodes = `SELECT completion_tokens, duration_ms-ttft_ms FROM usage INDEXED BY usage_decodes
WHERE box=? AND model=? AND ` + decodeRows + ` AND ts>=(SELECT created_at FROM boxes WHERE name=?)
ORDER BY ts DESC, rowid DESC LIMIT ?`

// ModelDecodes returns the decodes of model's newest n served calls on box that carry one, newest
// first. It reads at most n entries of usage_decodes and their rows, however long the ledger.
func (s *Store) ModelDecodes(ctx context.Context, box, model string, n int) ([]Decode, error) {
	var out []Decode
	err := scanRows(ctx, s.db, func(rows *sql.Rows) error {
		var d Decode
		if err := rows.Scan(&d.CompletionTokens, &d.DecodeMS); err != nil {
			return err
		}
		out = append(out, d)
		return nil
	}, sqlModelDecodes, box, model, box, n)
	return out, err
}
