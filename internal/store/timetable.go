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

// TimetableNotes is every note of the semester. It does not filter: the view is behind
// policy.MayReadTimetable.
func (a *Assignments) TimetableNotes(ctx context.Context, semesterID uuid.UUID,
) ([]domain.TimetableNote, error) {
	rows, err := New(a.pool).TimetableNotesOfSemester(ctx, semesterID)
	if err != nil {
		return nil, fmt.Errorf("cannot read the timetable notes: %w", err)
	}
	out := make([]domain.TimetableNote, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.TimetableNote{
			CourseInstanceID: row.CourseInstanceID,
			Body:             row.Body,
			Done:             row.Done,
			UpdatedAt:        row.UpdatedAt,
			UpdatedBy:        stringOrEmpty(row.UpdatedByName),
		})
	}
	return out, nil
}

// SetTimetableNote writes the note of one instance. False when the instance is not one of the
// semester's.
func (a *Assignments) SetTimetableNote(ctx context.Context,
	semesterID, instanceID, personID uuid.UUID, body string, done bool,
) (bool, error) {
	_, err := New(a.pool).SetTimetableNote(ctx, SetTimetableNoteParams{
		Body:             body,
		Done:             done,
		PersonID:         personID,
		CourseInstanceID: instanceID,
		SemesterID:       semesterID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cannot write the timetable note: %w", err)
	}
	return true, nil
}

// DeleteTimetableNote removes the note of one instance. False when the instance is not one of the
// semester's; one without a note is not an error.
func (a *Assignments) DeleteTimetableNote(ctx context.Context, semesterID, instanceID uuid.UUID,
) (bool, error) {
	found, err := New(a.pool).DeleteTimetableNote(ctx, DeleteTimetableNoteParams{
		CourseInstanceID: instanceID,
		SemesterID:       semesterID,
	})
	if err != nil {
		return false, fmt.Errorf("cannot remove the timetable note: %w", err)
	}
	return found, nil
}

// TimetableAssignmentNotes is every assignment of the semester with a note, and whether the
// timetabling office has ticked that note off as it reads now. It does not filter: the view is
// behind policy.MayReadTimetable.
func (a *Assignments) TimetableAssignmentNotes(ctx context.Context, semesterID uuid.UUID,
) ([]domain.TimetableAssignmentNote, error) {
	rows, err := New(a.pool).TimetableAssignmentNotesOfSemester(ctx, semesterID)
	if err != nil {
		return nil, fmt.Errorf("cannot read the assignment notes: %w", err)
	}
	out := make([]domain.TimetableAssignmentNote, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.TimetableAssignmentNote{AssignmentID: row.AssignmentID, Done: row.Done})
	}
	return out, nil
}

// SetTimetableAssignmentNoteDone ticks off the note of one assignment as it reads now, or takes
// the tick back. False when the assignment is not one of the semester's or has no note.
func (a *Assignments) SetTimetableAssignmentNoteDone(ctx context.Context,
	semesterID, assignmentID, personID uuid.UUID, done bool,
) (bool, error) {
	q := New(a.pool)
	if !done {
		found, err := q.ClearTimetableAssignmentNoteDone(ctx, ClearTimetableAssignmentNoteDoneParams{
			AssignmentID: assignmentID,
			SemesterID:   semesterID,
		})
		if err != nil {
			return false, fmt.Errorf("cannot clear the assignment note tick: %w", err)
		}
		return found, nil
	}
	_, err := q.SetTimetableAssignmentNoteDone(ctx, SetTimetableAssignmentNoteDoneParams{
		PersonID:     personID,
		AssignmentID: assignmentID,
		SemesterID:   semesterID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cannot tick off the assignment note: %w", err)
	}
	return true, nil
}
