package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/obcode/tallox.go/internal/domain"
)

// TimetableTransfers is every "transferred" mark of the semester, with the aspects that changed
// since. It does not filter: the view is behind policy.MayReadTimetable.
func (a *Assignments) TimetableTransfers(ctx context.Context, semesterID uuid.UUID,
) ([]domain.TimetableTransferRecord, error) {
	rows, err := New(a.pool).TimetableTransfersOfSemester(ctx, semesterID)
	if err != nil {
		return nil, fmt.Errorf("cannot read the timetable marks: %w", err)
	}
	out := make([]domain.TimetableTransferRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.TimetableTransferRecord{
			CourseInstanceID: row.CourseInstanceID,
			TransferredAt:    row.TransferredAt,
			TransferredBy:    stringOrEmpty(row.TransferredByName),
			ChangedKeys:      row.Changes,
		})
	}
	return out, nil
}

// TimetableReviewProgress is how many programmes have demand in the semester and how many of them
// announced their review as done.
func (a *Assignments) TimetableReviewProgress(ctx context.Context, semesterID uuid.UUID,
) (int, int, error) {
	row, err := New(a.pool).TimetableReviewProgress(ctx, semesterID)
	if err != nil {
		return 0, 0, fmt.Errorf("cannot read the review progress: %w", err)
	}
	return int(row.Programmes), int(row.Reviewed), nil
}

// MarkTimetableTransferred records the instance as transferred, as it is now. False when the
// instance is not one of the semester's.
func (a *Assignments) MarkTimetableTransferred(ctx context.Context,
	semesterID, instanceID, personID uuid.UUID,
) (bool, error) {
	_, err := New(a.pool).MarkTimetableTransferred(ctx, MarkTimetableTransferredParams{
		PersonID:         personID,
		CourseInstanceID: instanceID,
		SemesterID:       semesterID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cannot record the timetable mark: %w", err)
	}
	return true, nil
}

// ClearTimetableTransfer takes the mark back. False when the instance is not one of the
// semester's.
func (a *Assignments) ClearTimetableTransfer(ctx context.Context, semesterID, instanceID uuid.UUID,
) (bool, error) {
	found, err := New(a.pool).ClearTimetableTransfer(ctx, ClearTimetableTransferParams{
		CourseInstanceID: instanceID,
		SemesterID:       semesterID,
	})
	if err != nil {
		return false, fmt.Errorf("cannot clear the timetable mark: %w", err)
	}
	return found, nil
}
