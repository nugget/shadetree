package work

import (
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Update holds the editable text of one journal post on a fixed job.
// The server records the author and filing time. Posting never changes
// the job's technicians, completion date or service history.
type Update struct {
	WorkRecordID pgtype.UUID `json:"work_record_id"`
	Notes        string      `json:"notes,omitempty"`
}

// Post groups an [Update] with previously uploaded originals. The files
// attach to the job in the same transaction. Correcting the text must
// preserve the visible media IDs returned by the individual read.
type Post struct {
	Update
	MediaIDs []pgtype.UUID `json:"media_ids,omitempty"`
}

// Validate requires a job and either nonblank text or distinct file IDs.
// The store checks visibility and rejects duplicate links on the job.
func (p Post) Validate() error {
	if !p.WorkRecordID.Valid {
		return validation.Error("work_record_id is required")
	}
	if strings.TrimSpace(p.Notes) == "" && len(p.MediaIDs) == 0 {
		return validation.Error("add notes or a file")
	}
	if !unique(p.MediaIDs, func(id pgtype.UUID) pgtype.UUID { return id }) {
		return validation.Error("supply each media ID once")
	}
	return nil
}
