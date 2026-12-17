package domain

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// The timetabling view (2026-11-29): every course instance of a semester with who holds which
// part, for the people who enter the timetable by hand into the examination office's system, and
// their mark "transferred" per instance.
//
// The instances and assignments themselves come from the existing courseInstances and assignments
// queries — the timetabling office reads every assignment through the ordinary filter
// (policy.UnpublishedAssignmentScope). What this service adds is the marks, whether each still
// holds, and how far the review is. Whether a mark still holds is derived on read, see migration
// 20261129120000.

// ErrTimetableForbidden is a caller who may not read the view or set the mark.
var ErrTimetableForbidden = errors.New("not permitted to read or mark the timetable")

// TimetableChange is one aspect of a course instance that has changed since it was transferred.
// The values are the keys of the view timetable_snapshot, upper-cased.
type TimetableChange string

const (
	// TimetableChangeTrack is the cohort letter (IF1 became IF1A).
	TimetableChangeTrack TimetableChange = "TRACK"
	// TimetableChangeTopic is the seminar title of the cohort.
	TimetableChangeTopic TimetableChange = "TOPIC"
	// TimetableChangeDelivery is weekly against block.
	TimetableChangeDelivery TimetableChange = "DELIVERY"
	// TimetableChangeCiE is the listing as a course in English.
	TimetableChangeCiE TimetableChange = "CIE"
	// TimetableChangeLanguage is whether the cohort is taught in English.
	TimetableChangeLanguage TimetableChange = "LANGUAGE"
	// TimetableChangeCoverage is the cohort being covered by another programme's event, or no
	// longer.
	TimetableChangeCoverage TimetableChange = "COVERAGE"
	// TimetableChangeParts is a part added, removed, divided, shared or taught elsewhere.
	TimetableChangeParts TimetableChange = "PARTS"
	// TimetableChangeHours is the teaching hours of a part.
	TimetableChangeHours TimetableChange = "HOURS"
	// TimetableChangeAssignees is who holds a part.
	TimetableChangeAssignees TimetableChange = "ASSIGNEES"
)

// timetableChangeOf turns a snapshot key into a change, reporting false for a key this binary
// does not know — a newer migration's, after a rollback. Dropped rather than guessed.
func timetableChangeOf(key string) (TimetableChange, bool) {
	switch key {
	case "track":
		return TimetableChangeTrack, true
	case "topic":
		return TimetableChangeTopic, true
	case "delivery":
		return TimetableChangeDelivery, true
	case "cie":
		return TimetableChangeCiE, true
	case "language":
		return TimetableChangeLanguage, true
	case "coverage":
		return TimetableChangeCoverage, true
	case "parts":
		return TimetableChangeParts, true
	case "hours":
		return TimetableChangeHours, true
	case "assignees":
		return TimetableChangeAssignees, true
	default:
		return "", false
	}
}

// TimetableTransferRecord is what the store answers per mark.
type TimetableTransferRecord struct {
	CourseInstanceID uuid.UUID
	TransferredAt    time.Time
	// TransferredBy is the name of whoever set the mark, or empty when that account is gone.
	TransferredBy string
	// ChangedKeys are the snapshot keys whose value differs now, sorted. Empty: the mark holds.
	ChangedKeys []string
}

// TimetableTransfer is one instance's mark "transferred to the examination office".
type TimetableTransfer struct {
	CourseInstanceID uuid.UUID
	TransferredAt    time.Time
	TransferredBy    string
	// Changes is what has changed since, empty while the mark holds.
	Changes []TimetableChange
}

// ChangedSince reports whether the instance changed after it was transferred.
func (t TimetableTransfer) ChangedSince() bool { return len(t.Changes) > 0 }

// Timetable is the semester-level half of the view.
type Timetable struct {
	SemesterCode string
	// AssignmentsPublished is whether the semester's assignments are published. Until they are, the
	// view shows a plan that has not been announced to the faculty.
	AssignmentsPublished bool
	// Programmes is how many study programmes have demand in the semester, Reviewed how many of them
	// have announced their review as done. The view is preliminary until the two are equal.
	Programmes int
	Reviewed   int
	Transfers  []TimetableTransfer
	// Notes are the timetabling office's notes, one per instance that has one.
	Notes []TimetableNote
	// AssignmentNotes are the assignments of the semester with a note, and whether the timetabling
	// office has ticked each off.
	AssignmentNotes []TimetableAssignmentNote
}

// TimetableAssignmentNote is the timetabling office's tick on the note of one assignment
// (migration 20261217210000). The note itself is the assignment's, read through the assignments
// like every other field of the row; this is only whether it is done. Done holds as long as the
// note reads as it did when it was ticked off: rewritten, it is open again.
type TimetableAssignmentNote struct {
	AssignmentID uuid.UUID
	Done         bool
}

// TimetableNote is the timetabling office's note on one course instance: a text and whether it is
// done (migration 20261129180000). Shared by everybody with the role.
type TimetableNote struct {
	CourseInstanceID uuid.UUID
	Body             string
	Done             bool
	UpdatedAt        time.Time
	// UpdatedBy is the name of whoever wrote it last, or empty when that account is gone.
	UpdatedBy string
}

// MaxTimetableNoteLength bounds a note, in characters, as the table does.
const MaxTimetableNoteLength = 2000

// ErrTimetableNoteTooLong is a note over MaxTimetableNoteLength.
var ErrTimetableNoteTooLong = errors.New("die Anmerkung ist zu lang (höchstens 2000 Zeichen)")

// ReviewsComplete reports whether every programme with demand has announced its review as done.
// A semester without demand is not complete: there is nothing to have reviewed.
func (t Timetable) ReviewsComplete() bool { return t.Programmes > 0 && t.Reviewed == t.Programmes }

// TimetableStore is what the view needs from persistence. None of it filters: the whole view is
// behind policy.MayReadTimetable.
type TimetableStore interface {
	// TimetableTransfers is every mark of the semester, with the changed keys.
	TimetableTransfers(ctx context.Context, semesterID uuid.UUID) ([]TimetableTransferRecord, error)
	// TimetableReviewProgress is how many programmes have demand and how many announced their review.
	TimetableReviewProgress(ctx context.Context, semesterID uuid.UUID) (programmes, reviewed int, err error)
	// MarkTimetableTransferred records the instance as transferred as it is now. Reports false when
	// it is not one of the semester's.
	MarkTimetableTransferred(ctx context.Context, semesterID, instanceID, personID uuid.UUID) (bool, error)
	// ClearTimetableTransfer takes the mark back. Reports false when the instance is not one of the
	// semester's; an unmarked one is not an error.
	ClearTimetableTransfer(ctx context.Context, semesterID, instanceID uuid.UUID) (bool, error)
	// TimetableNotes is every note of the semester.
	TimetableNotes(ctx context.Context, semesterID uuid.UUID) ([]TimetableNote, error)
	// SetTimetableNote writes the note of one instance. Reports false when it is not one of the
	// semester's.
	SetTimetableNote(ctx context.Context, semesterID, instanceID, personID uuid.UUID, body string,
		done bool) (bool, error)
	// DeleteTimetableNote removes it. Reports false when the instance is not one of the semester's.
	DeleteTimetableNote(ctx context.Context, semesterID, instanceID uuid.UUID) (bool, error)
	// TimetableAssignmentNotes is every assignment of the semester with a note, with its tick.
	TimetableAssignmentNotes(ctx context.Context, semesterID uuid.UUID) ([]TimetableAssignmentNote, error)
	// SetTimetableAssignmentNoteDone ticks the note of one assignment off, as it reads now, or takes
	// the tick back. Reports false when the assignment is not one of the semester's or has no note.
	SetTimetableAssignmentNoteDone(ctx context.Context, semesterID, assignmentID, personID uuid.UUID,
		done bool) (bool, error)
}

// TimetableService is the timetabling view.
type TimetableService struct {
	store     TimetableStore
	semesters SemesterReader
}

// NewTimetableService wires the view.
func NewTimetableService(s TimetableStore, semesters SemesterReader) *TimetableService {
	return &TimetableService{store: s, semesters: semesters}
}

// Get is the view's semester-level half: publication, review progress and the marks.
func (s *TimetableService) Get(ctx context.Context, actor principal.Actor, semesterCode string,
) (Timetable, error) {
	if !actor.Authenticated() {
		return Timetable{}, ErrNotAuthenticated
	}
	if !policy.MayReadTimetable(actor) {
		return Timetable{}, ErrTimetableForbidden
	}
	semester, err := s.semesters.ByCode(ctx, actor, semesterCode)
	if err != nil {
		return Timetable{}, err
	}
	out := Timetable{
		SemesterCode:         semester.Code,
		AssignmentsPublished: semester.State().AssignmentsPublished(),
		Transfers:            []TimetableTransfer{},
		Notes:                []TimetableNote{},
		AssignmentNotes:      []TimetableAssignmentNote{},
	}
	// No row: nothing was ever decided about the semester, so there is no demand and no mark.
	if !semester.Recorded() {
		return out, nil
	}
	out.Programmes, out.Reviewed, err = s.store.TimetableReviewProgress(ctx, semester.ID)
	if err != nil {
		return Timetable{}, err
	}
	records, err := s.store.TimetableTransfers(ctx, semester.ID)
	if err != nil {
		return Timetable{}, err
	}
	for _, r := range records {
		out.Transfers = append(out.Transfers, transferOf(r))
	}
	out.Notes, err = s.store.TimetableNotes(ctx, semester.ID)
	if err != nil {
		return Timetable{}, err
	}
	out.AssignmentNotes, err = s.store.TimetableAssignmentNotes(ctx, semester.ID)
	if err != nil {
		return Timetable{}, err
	}
	return out, nil
}

// SetAssignmentNoteDone ticks off the note a subject group lead wrote on an assignment, or takes
// the tick back, and answers with the tick. Written by whoever may set the mark, bound to no phase,
// like the office's own note. An assignment that is not one of the semester's and one without a
// note are refused alike: there is nothing to tick off.
func (s *TimetableService) SetAssignmentNoteDone(ctx context.Context, actor principal.Actor,
	semesterCode string, assignmentID uuid.UUID, done bool,
) (TimetableAssignmentNote, error) {
	semester, err := s.markable(ctx, actor, semesterCode)
	if errors.Is(err, ErrInstanceNotFound) {
		return TimetableAssignmentNote{}, ErrAssignmentNotFound
	}
	if err != nil {
		return TimetableAssignmentNote{}, err
	}
	found, err := s.store.SetTimetableAssignmentNoteDone(ctx, semester.ID, assignmentID, actor.ID, done)
	if err != nil {
		return TimetableAssignmentNote{}, err
	}
	if !found {
		return TimetableAssignmentNote{}, ErrAssignmentNotFound
	}
	return TimetableAssignmentNote{AssignmentID: assignmentID, Done: done}, nil
}

// SetNote writes the note of one instance and answers with it. A text that is empty after
// trimming removes the note — an empty note is no note, done or not — and answers with an empty
// one. Written by whoever may set the mark: the timetabling office's own bookkeeping, bound to no
// phase.
func (s *TimetableService) SetNote(ctx context.Context, actor principal.Actor,
	semesterCode string, instanceID uuid.UUID, body string, done bool,
) (TimetableNote, error) {
	semester, err := s.markable(ctx, actor, semesterCode)
	if err != nil {
		return TimetableNote{}, err
	}
	body = strings.TrimSpace(body)
	if utf8.RuneCountInString(body) > MaxTimetableNoteLength {
		return TimetableNote{}, ErrTimetableNoteTooLong
	}
	if body == "" {
		found, err := s.store.DeleteTimetableNote(ctx, semester.ID, instanceID)
		if err != nil {
			return TimetableNote{}, err
		}
		if !found {
			return TimetableNote{}, ErrInstanceNotFound
		}
		return TimetableNote{CourseInstanceID: instanceID}, nil
	}
	found, err := s.store.SetTimetableNote(ctx, semester.ID, instanceID, actor.ID, body, done)
	if err != nil {
		return TimetableNote{}, err
	}
	if !found {
		return TimetableNote{}, ErrInstanceNotFound
	}
	notes, err := s.store.TimetableNotes(ctx, semester.ID)
	if err != nil {
		return TimetableNote{}, err
	}
	for _, n := range notes {
		if n.CourseInstanceID == instanceID {
			return n, nil
		}
	}
	return TimetableNote{}, ErrInstanceNotFound
}

// Mark records one instance of the semester as transferred, as it is now, and answers with the
// mark. Marking again after a change is how "changed since" is acknowledged.
//
// Bound to no phase: it is the timetabling office's own bookkeeping, and the planning it follows
// stays open until the end of the semester.
func (s *TimetableService) Mark(ctx context.Context, actor principal.Actor,
	semesterCode string, instanceID uuid.UUID,
) (TimetableTransfer, error) {
	semester, err := s.markable(ctx, actor, semesterCode)
	if err != nil {
		return TimetableTransfer{}, err
	}
	found, err := s.store.MarkTimetableTransferred(ctx, semester.ID, instanceID, actor.ID)
	if err != nil {
		return TimetableTransfer{}, err
	}
	if !found {
		return TimetableTransfer{}, ErrInstanceNotFound
	}
	records, err := s.store.TimetableTransfers(ctx, semester.ID)
	if err != nil {
		return TimetableTransfer{}, err
	}
	for _, r := range records {
		if r.CourseInstanceID == instanceID {
			return transferOf(r), nil
		}
	}
	return TimetableTransfer{}, ErrInstanceNotFound
}

// Clear takes the mark back. An instance that is not marked is not an error; one that is not in
// the semester is.
func (s *TimetableService) Clear(ctx context.Context, actor principal.Actor,
	semesterCode string, instanceID uuid.UUID,
) error {
	semester, err := s.markable(ctx, actor, semesterCode)
	if err != nil {
		return err
	}
	found, err := s.store.ClearTimetableTransfer(ctx, semester.ID, instanceID)
	if err != nil {
		return err
	}
	if !found {
		return ErrInstanceNotFound
	}
	return nil
}

// markable is the common half of Mark and Clear: the rule, then the semester, which must have a
// row — without one it holds no instance.
func (s *TimetableService) markable(ctx context.Context, actor principal.Actor, semesterCode string,
) (Semester, error) {
	if !actor.Authenticated() {
		return Semester{}, ErrNotAuthenticated
	}
	if !policy.MayMarkTimetableTransfer(actor) {
		return Semester{}, ErrTimetableForbidden
	}
	semester, err := s.semesters.ByCode(ctx, actor, semesterCode)
	if err != nil {
		return Semester{}, err
	}
	if !semester.Recorded() {
		return Semester{}, ErrInstanceNotFound
	}
	return semester, nil
}

func transferOf(r TimetableTransferRecord) TimetableTransfer {
	t := TimetableTransfer{
		CourseInstanceID: r.CourseInstanceID,
		TransferredAt:    r.TransferredAt,
		TransferredBy:    r.TransferredBy,
		Changes:          []TimetableChange{},
	}
	for _, k := range r.ChangedKeys {
		if c, ok := timetableChangeOf(k); ok {
			t.Changes = append(t.Changes, c)
		}
	}
	return t
}
