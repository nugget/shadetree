package dbtest

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed testdata/claim-api-write.sql
var claim string

//go:embed testdata/replay-api-write.sql
var replay string

// CreateRecord exercises an attributed, retryable write in a test database.
// Supply an active actor, a client key, a versioned operation name and the
// validated JSON input. The insert callback writes the reserved ID and its
// related rows in the supplied transaction. Returning an error rolls back
// those writes and releases the key.
//
// Repeating an operation with the same actor, key and JSON returns the
// original ID without calling insert. Changing the operation or input for
// that actor and key returns an error.
func CreateRecord(ctx context.Context, conn *pgxpool.Pool, actor, key pgtype.UUID, operation string, input any,
	insert func(pgx.Tx, pgtype.UUID) error,
) (pgtype.UUID, error) {
	var id pgtype.UUID
	encoded, err := json.Marshal(input)
	if err != nil {
		return id, fmt.Errorf("encode input: %w", err)
	}
	digest := sha256.Sum256(append([]byte(operation+"\n"), encoded...))
	err = pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('shadetree.user_id',$1,true)", actor.String()); err != nil {
			return fmt.Errorf("set actor: %w", err)
		}
		err := tx.QueryRow(ctx, claim, key, digest[:]).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx, replay, key, digest[:]).Scan(&id); err != nil {
				return fmt.Errorf("retry: %w", err)
			}
			if !id.Valid {
				return errors.New("different input with the same key")
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim: %w", err)
		}
		return insert(tx, id)
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}
