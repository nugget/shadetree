package database

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed queries/claim-api-write.sql
var claim string

//go:embed queries/replay-api-write.sql
var replay string

// ErrKeyConflict means an actor has used this key with different input
// or a different operation. The original receipt is unchanged.
var ErrKeyConflict = errors.New("different input with the same key")

// Write runs change in a single transaction attributed to actor. Authenticate
// and authorize the account before calling Write. The actor is local to the
// transaction. Return an error from change to roll back all its writes.
// [Diagnose] identifies the failed stage. Wrapped errors retain their causes.
func Write(ctx context.Context, db *pgxpool.Pool, actor pgtype.UUID, change func(pgx.Tx) error) error {
	if !actor.Valid {
		return errors.New("write requires an actor")
	}
	stage := "begin"
	started := time.Now()
	err := pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		stage, started = "set_actor", time.Now()
		if _, err := tx.Exec(ctx, "SELECT set_config('shadetree.user_id',$1,true)", actor.String()); err != nil {
			return atStage(Redact(err), stage, started)
		}
		stage, started = "change", time.Now()
		if err := change(tx); err != nil {
			return atStage(err, stage, started)
		}
		stage, started = "commit", time.Now()
		return nil
	})
	return atStage(err, stage, started)
}

// CreateRecord runs a retryable create through [Write]. Supply an authenticated
// and authorized actor, a client key, a versioned operation name and the
// validated JSON input. The insert callback writes the reserved ID and its
// related rows in the supplied transaction. Returning an error rolls back
// those writes and releases the key.
//
// Repeating an operation with the same actor, key and JSON returns the
// original ID without calling insert. Changing the operation or input for
// that actor and key returns [ErrKeyConflict]. Include any target ID or
// file digest in the input and keep credentials out of it.
func CreateRecord(ctx context.Context, conn *pgxpool.Pool, actor, key pgtype.UUID, operation string, input any,
	insert func(pgx.Tx, pgtype.UUID) error,
) (pgtype.UUID, error) {
	return CreateRecordWithLock(ctx, conn, actor, key, operation, input, nil, insert)
}

// CreateRecordWithLock runs [CreateRecord] with an optional lock step in
// the same transaction. A non-nil lock runs before claiming or replaying
// the receipt, which can itself lock the actor through its foreign key.
// A lock error aborts the write without using the request key.
func CreateRecordWithLock(ctx context.Context, conn *pgxpool.Pool, actor, key pgtype.UUID, operation string, input any,
	lock func(pgx.Tx) error, insert func(pgx.Tx, pgtype.UUID) error,
) (pgtype.UUID, error) {
	var id pgtype.UUID
	if !key.Valid || key.Bytes == [16]byte{} || operation == "" {
		return id, errors.New("create requires an operation and a nonzero key")
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return id, fmt.Errorf("encode input: %w", err)
	}
	digest := sha256.Sum256(append([]byte(operation+"\n"), encoded...))
	err = Write(ctx, conn, actor, func(tx pgx.Tx) error {
		if lock != nil {
			started := time.Now()
			if err := lock(tx); err != nil {
				return atStage(err, "lock", started)
			}
		}
		started := time.Now()
		err := tx.QueryRow(ctx, claim, key, digest[:]).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			started = time.Now()
			if err := tx.QueryRow(ctx, replay, key, digest[:]).Scan(&id); err != nil {
				return atStage(err, "replay", started)
			}
			if !id.Valid {
				return ErrKeyConflict
			}
			return nil
		}
		if err != nil {
			return atStage(err, "claim", started)
		}
		started = time.Now()
		return atStage(insert(tx, id), "insert", started)
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}
