// Package media describes original files and their uses as evidence. An
// upload can wait for a record or support several records through separate
// attachments.
package media

import (
	"mime"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/validation"
)

// Upload holds the writable fields of an original. JSON carries only the
// metadata. Supply Content separately and include its digest when comparing
// retries. PostgreSQL computes the stored size and digest from the bytes.
//
// OriginalFilename is descriptive, never a storage path. Independent uploads
// can have identical content and different sources.
type Upload struct {
	Content []byte `json:"-"`
	Metadata
}

// Metadata describes an original. Corrections leave the bytes intact.
type Metadata struct {
	ContentType      string  `json:"content_type"`
	OriginalFilename *string `json:"original_filename,omitempty"`
	Source           *string `json:"source,omitempty"`
	SourceReference  *string `json:"source_reference,omitempty"`
}

// Validate requires a non-nil original and a concrete MIME type. An empty
// file is valid. The declared type does not establish what the bytes contain.
func (u Upload) Validate() error {
	if u.Content == nil {
		return validation.Error("missing original content")
	}
	return u.Metadata.Validate()
}

// Validate accepts concrete MIME types, including parameters.
func (m Metadata) Validate() error {
	typ, _, err := mime.ParseMediaType(m.ContentType)
	if err != nil || !strings.Contains(typ, "/") || strings.Contains(typ, "*") ||
		strings.ContainsAny(m.ContentType, "\r\n") {
		return validation.Error("expected a concrete media type")
	}
	return nil
}

// HistoryAttachment describes one use of an original on a vehicle, fuel
// fill, odometer reading, registration, work record, squawk, service schedule,
// measurement set, result, event, logbook entry, tire, mounting or expense.
// Each use has its own caption.
type HistoryAttachment struct {
	MediaID           pgtype.UUID  `json:"media_id"`
	VehicleID         *pgtype.UUID `json:"vehicle_id,omitempty"`
	FuelFillID        *pgtype.UUID `json:"fuel_fill_id,omitempty"`
	OdometerReadingID *pgtype.UUID `json:"odometer_reading_id,omitempty"`
	RegistrationID    *pgtype.UUID `json:"registration_id,omitempty"`
	WorkRecordID      *pgtype.UUID `json:"work_record_id,omitempty"`
	SquawkID          *pgtype.UUID `json:"squawk_id,omitempty"`
	MeasurementID     *pgtype.UUID `json:"measurement_id,omitempty"`
	MeasurementSetID  *pgtype.UUID `json:"measurement_set_id,omitempty"`
	Caption           string       `json:"caption,omitempty"`
	ServiceScheduleID *pgtype.UUID `json:"service_schedule_id,omitempty"`
	EventID           *pgtype.UUID `json:"event_id,omitempty"`
	LogbookEntryID    *pgtype.UUID `json:"logbook_entry_id,omitempty"`
	TireID            *pgtype.UUID `json:"tire_id,omitempty"`
	TireMountingID    *pgtype.UUID `json:"tire_mounting_id,omitempty"`
	ExpenseID         *pgtype.UUID `json:"expense_id,omitempty"`
}

// Validate requires an original and exactly one history record.
func (a HistoryAttachment) Validate() error {
	return Attachment{HistoryAttachment: a}.Validate()
}

// Attachment links an upload to exactly one record. Caption describes the
// evidence in that record's context. Use MeasurementSetID for a whole report
// and MeasurementID for evidence specific to one result.
type Attachment struct {
	HistoryAttachment
	// WorkUpdateID groups files already targeting a job. Only the journal may set it.
	WorkUpdateID   *pgtype.UUID `json:"work_update_id,omitempty"`
	ServiceGuideID *pgtype.UUID `json:"service_guide_id,omitempty"`
}

// Validate checks the upload ID and target selection. PostgreSQL checks
// that both records exist and each pair has at most one active link.
func (a Attachment) Validate() error {
	if !a.MediaID.Valid {
		return validation.Error("attachment needs a media ID")
	}
	if a.WorkUpdateID != nil && (!a.WorkUpdateID.Valid || a.WorkRecordID == nil) {
		return validation.Error("a journal attachment needs a post and its job")
	}
	count := 0
	for _, id := range []*pgtype.UUID{
		a.VehicleID, a.FuelFillID, a.OdometerReadingID, a.WorkRecordID,
		a.SquawkID, a.TireID, a.TireMountingID, a.RegistrationID, a.ServiceScheduleID,
		a.MeasurementID, a.EventID, a.ExpenseID, a.ServiceGuideID, a.LogbookEntryID, a.MeasurementSetID,
	} {
		if id == nil {
			continue
		}
		if !id.Valid {
			return validation.Error("invalid attachment target ID")
		}
		count++
	}
	if count != 1 {
		return validation.Error("attachment needs exactly one target")
	}
	return nil
}
