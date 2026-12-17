package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/testdata"
)

// The timetabling office's mark against a real database: "changed since transfer" is a comparison
// of a stored snapshot with the view that wrote it, so the only test that means anything changes
// rows and reads the comparison back.

type timetableFixture struct {
	assignmentFixture
	timetables *domain.TimetableService
	timetabler principal.Actor
}

func newTimetableFixture(t *testing.T) timetableFixture {
	t.Helper()

	f := newAssignmentFixture(t)
	return timetableFixture{
		assignmentFixture: f,
		timetables: domain.NewTimetableService(f.assignments,
			domain.NewSemesterService(store.NewSemesters(f.schema.Pool), nil)),
		timetabler: testdata.Vier.Actor(principal.KindInteractive, string(policy.RoleTimetabler)),
	}
}

func (f timetableFixture) mark(t *testing.T, instance uuid.UUID) domain.TimetableTransfer {
	t.Helper()

	got, err := f.timetables.Mark(t.Context(), f.timetabler, f.semester.Code, instance)
	if err != nil {
		t.Fatalf("cannot mark the instance: %v", err)
	}
	return got
}

func (f timetableFixture) transfers(t *testing.T) []domain.TimetableTransfer {
	t.Helper()

	view, err := f.timetables.Get(t.Context(), f.timetabler, f.semester.Code)
	if err != nil {
		t.Fatalf("cannot read the timetable: %v", err)
	}
	return view.Transfers
}

func (f timetableFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	if _, err := f.schema.Pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("cannot change the planning: %v", err)
	}
}

func one(c domain.TimetableChange) []domain.TimetableChange { return []domain.TimetableChange{c} }

// Every kind of change the timetable cares about flips the mark to "changed since", naming the
// aspect; marking again makes it hold.
func TestATimetableMarkNotesWhatChangedSince(t *testing.T) {
	t.Parallel()

	changes := []struct {
		name   string
		want   []domain.TimetableChange
		change func(t *testing.T, f timetableFixture)
	}{
		{"somebody is put on the lab", one(domain.TimetableChangeAssignees), func(t *testing.T, f timetableFixture) {
			f.fill(t, f.lab, domain.Assignee{PersonID: testdata.Zwei.ID()})
		}},
		{"the lecture is handed to a teacher without an account", one(domain.TimetableChangeAssignees),
			func(t *testing.T, f timetableFixture) {
				f.exec(t, `DELETE FROM assignment WHERE instance_part_id = $1`, f.lecture)
				f.fill(t, f.lecture, domain.Assignee{TeacherID: f.withoutAccount})
			}},
		{"the lecture's hours are corrected", one(domain.TimetableChangeHours), func(t *testing.T, f timetableFixture) {
			f.exec(t, `UPDATE instance_part SET teaching_hours = 3 WHERE id = $1`, f.lecture)
		}},
		// A new group brings its hours along; nobody is on it yet, so who teaches is unchanged.
		{"a lab group is added", []domain.TimetableChange{domain.TimetableChangeHours, domain.TimetableChangeParts}, func(t *testing.T, f timetableFixture) {
			f.exec(t, `INSERT INTO instance_part (course_instance_id, kind, position, teaching_hours)
			           VALUES ($1, 'LAB', 5, 2)`, f.instance)
		}},
		{"it runs as a block", one(domain.TimetableChangeDelivery), func(t *testing.T, f timetableFixture) {
			f.exec(t, `UPDATE course_instance SET delivery = 'BLOCK' WHERE id = $1`, f.instance)
		}},
		{"it is listed as CiE", one(domain.TimetableChangeCiE), func(t *testing.T, f timetableFixture) {
			f.exec(t, `UPDATE course_instance SET cie = true WHERE id = $1`, f.instance)
		}},
		{"it is taught in English", one(domain.TimetableChangeLanguage), func(t *testing.T, f timetableFixture) {
			f.exec(t, `UPDATE course_instance SET taught_in_english = true WHERE id = $1`, f.instance)
		}},
		{"it becomes cohort A", one(domain.TimetableChangeTrack), func(t *testing.T, f timetableFixture) {
			f.exec(t, `UPDATE course_instance SET track = 'A' WHERE id = $1`, f.instance)
		}},
	}

	for _, tt := range changes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newTimetableFixture(t)
			f.fill(t, f.lecture, domain.Assignee{PersonID: testdata.Eins.ID()})

			marked := f.mark(t, f.instance)
			if marked.ChangedSince() || marked.TransferredAt.IsZero() {
				t.Fatalf("a fresh mark: %+v, want one that holds, with a time", marked)
			}
			if marked.TransferredBy != testdata.Vier.Name {
				t.Errorf("marked by %q, want %q", marked.TransferredBy, testdata.Vier.Name)
			}

			tt.change(t, f)

			got := f.transfers(t)
			if len(got) != 1 {
				t.Fatalf("%d marks, want one", len(got))
			}
			if !got[0].ChangedSince() || !slices.Equal(got[0].Changes, tt.want) {
				t.Fatalf("after the change: %v, want exactly %v", got[0].Changes, tt.want)
			}

			again := f.mark(t, f.instance)
			if again.ChangedSince() {
				t.Errorf("marked again it still reads changed: %v", again.Changes)
			}
		})
	}
}

// A note on the assignment, a note on the instance, a name in the register: none of it is the
// timetable, so the mark holds.
func TestATimetableMarkIgnoresWhatIsNotTheTimetable(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	f.fill(t, f.lecture, domain.Assignee{PersonID: testdata.Eins.ID()})
	f.mark(t, f.instance)

	f.exec(t, `UPDATE assignment SET note = 'nur dienstags' WHERE instance_part_id = $1`, f.lecture)
	f.exec(t, `UPDATE course_instance SET note = 'zwei Züge im Sommer' WHERE id = $1`, f.instance)
	f.exec(t, `UPDATE person SET name = 'Umbenannt' WHERE id = $1`, testdata.Eins.ID())

	if got := f.transfers(t); len(got) != 1 || got[0].ChangedSince() {
		t.Errorf("after changes outside the timetable: %+v, want a mark that holds", got)
	}
}

// Taking the mark back removes it; taking back an unmarked one is no error; an instance of another
// semester, or none, is not found either way.
func TestClearingATimetableMark(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	f.mark(t, f.instance)

	for range 2 {
		if err := f.timetables.Clear(t.Context(), f.timetabler, f.semester.Code, f.instance); err != nil {
			t.Fatalf("clearing: %v", err)
		}
	}
	if got := f.transfers(t); len(got) != 0 {
		t.Errorf("after clearing: %d marks, want none", len(got))
	}

	for _, other := range []struct {
		name     string
		semester string
		instance uuid.UUID
	}{
		{"a semester without the instance", "2028-SS", f.instance},
		{"an unknown instance", f.semester.Code, uuid.New()},
	} {
		if _, err := f.timetables.Mark(t.Context(), f.timetabler, other.semester, other.instance); !errors.Is(err, domain.ErrInstanceNotFound) {
			t.Errorf("marking %s: %v, want ErrInstanceNotFound", other.name, err)
		}
		if err := f.timetables.Clear(t.Context(), f.timetabler, other.semester, other.instance); !errors.Is(err, domain.ErrInstanceNotFound) {
			t.Errorf("clearing %s: %v, want ErrInstanceNotFound", other.name, err)
		}
	}
}

// A withdrawn instance takes its mark with it.
func TestAWithdrawnInstanceTakesItsMark(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	f.mark(t, f.instance)
	f.exec(t, `DELETE FROM course_instance WHERE id = $1`, f.instance)

	if got := f.transfers(t); len(got) != 0 {
		t.Errorf("after withdrawing: %d marks, want none", len(got))
	}
}

// The view is preliminary until every programme with demand has announced its review as done.
func TestTheTimetableCountsTheReviews(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	view, err := f.timetables.Get(t.Context(), f.timetabler, f.semester.Code)
	if err != nil {
		t.Fatalf("cannot read the timetable: %v", err)
	}
	if view.Programmes != 1 || view.Reviewed != 0 || view.ReviewsComplete() {
		t.Fatalf("before the review: %d of %d, complete %v; want 0 of 1, not complete",
			view.Reviewed, view.Programmes, view.ReviewsComplete())
	}
	if view.AssignmentsPublished {
		t.Error("the fixture's assignments read as published")
	}

	// A programme without demand does not count, whatever it announced.
	f.exec(t, `INSERT INTO review_completion (semester_id, programme_id) VALUES ($1, $2), ($1, $3)`,
		f.semester.ID, f.programme, f.otherProgramme)
	view, err = f.timetables.Get(t.Context(), f.timetabler, f.semester.Code)
	if err != nil {
		t.Fatalf("cannot read the timetable: %v", err)
	}
	if view.Programmes != 1 || view.Reviewed != 1 || !view.ReviewsComplete() {
		t.Errorf("after the review: %d of %d, complete %v; want 1 of 1, complete",
			view.Reviewed, view.Programmes, view.ReviewsComplete())
	}

	// A semester nobody has decided anything about: nothing, and not complete.
	empty, err := f.timetables.Get(t.Context(), f.timetabler, "2028-SS")
	if err != nil || empty.Programmes != 0 || empty.ReviewsComplete() || len(empty.Transfers) != 0 {
		t.Errorf("an untouched semester: %+v, %v", empty, err)
	}
}

// Who may: the service asks the policy before anything else.
func TestTheTimetableAsksThePolicy(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	dean := testdata.Vier.Actor(principal.KindInteractive, string(policy.RoleDeansOffice))
	lecturer := testdata.Vier.Actor(principal.KindInteractive, string(policy.RoleLecturer))
	token := testdata.Vier.Actor(principal.KindToken, string(policy.RoleTimetabler))

	if _, err := f.timetables.Get(t.Context(), dean, f.semester.Code); err != nil {
		t.Errorf("the dean's office cannot read the timetable: %v", err)
	}
	if _, err := f.timetables.Mark(t.Context(), dean, f.semester.Code, f.instance); !errors.Is(err, domain.ErrTimetableForbidden) {
		t.Errorf("the dean's office marks: %v, want ErrTimetableForbidden", err)
	}
	for name, a := range map[string]principal.Actor{"a lecturer": lecturer, "a plain token": token} {
		if _, err := f.timetables.Get(t.Context(), a, f.semester.Code); !errors.Is(err, domain.ErrTimetableForbidden) {
			t.Errorf("%s reads the timetable: %v", name, err)
		}
		if _, err := f.timetables.Mark(t.Context(), a, f.semester.Code, f.instance); !errors.Is(err, domain.ErrTimetableForbidden) {
			t.Errorf("%s marks: %v", name, err)
		}
		if err := f.timetables.Clear(t.Context(), a, f.semester.Code, f.instance); !errors.Is(err, domain.ErrTimetableForbidden) {
			t.Errorf("%s clears: %v", name, err)
		}
	}
}

func (f timetableFixture) assignmentNotes(t *testing.T) []domain.TimetableAssignmentNote {
	t.Helper()

	view, err := f.timetables.Get(t.Context(), f.timetabler, f.semester.Code)
	if err != nil {
		t.Fatalf("cannot read the timetable: %v", err)
	}
	return view.AssignmentNotes
}

func (f timetableFixture) assignmentOf(t *testing.T, part uuid.UUID) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := f.schema.Pool.QueryRow(t.Context(),
		`SELECT id FROM assignment WHERE instance_part_id = $1`, part).Scan(&id); err != nil {
		t.Fatalf("cannot find the assignment: %v", err)
	}
	return id
}

// The tick on an assignment's note holds while the note reads as it did: rewritten, it is open
// again; emptied, there is no note to list; an assignment without a note is not listed at all.
func TestTheTimetablerTicksOffAssignmentNotes(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	f.fill(t, f.lecture, domain.Assignee{PersonID: testdata.Eins.ID()})
	f.fill(t, f.lab, domain.Assignee{PersonID: testdata.Zwei.ID()})
	lecture := f.assignmentOf(t, f.lecture)

	if got := f.assignmentNotes(t); len(got) != 0 {
		t.Fatalf("without notes: %+v, want none", got)
	}
	// Nothing to tick off yet.
	if _, err := f.timetables.SetAssignmentNoteDone(t.Context(), f.timetabler, f.semester.Code, lecture, true); !errors.Is(err, domain.ErrAssignmentNotFound) {
		t.Errorf("ticking off an empty note: %v, want ErrAssignmentNotFound", err)
	}

	f.exec(t, `UPDATE assignment SET note = 'nur die Vorlesung' WHERE id = $1`, lecture)
	want := func(done bool) {
		t.Helper()
		got := f.assignmentNotes(t)
		if len(got) != 1 || got[0].AssignmentID != lecture || got[0].Done != done {
			t.Fatalf("the notes: %+v, want the lecture's, done %v", got, done)
		}
	}
	want(false)

	tick, err := f.timetables.SetAssignmentNoteDone(t.Context(), f.timetabler, f.semester.Code, lecture, true)
	if err != nil || !tick.Done || tick.AssignmentID != lecture {
		t.Fatalf("ticking off: %+v, %v", tick, err)
	}
	want(true)

	// Rewritten by the subject group lead, it is open again; ticked again, done.
	f.exec(t, `UPDATE assignment SET note = 'nur die Vorlesung, dienstags' WHERE id = $1`, lecture)
	want(false)
	if _, err := f.timetables.SetAssignmentNoteDone(t.Context(), f.timetabler, f.semester.Code, lecture, true); err != nil {
		t.Fatalf("ticking off again: %v", err)
	}
	want(true)

	// Taken back, twice: no error.
	for range 2 {
		if _, err := f.timetables.SetAssignmentNoteDone(t.Context(), f.timetabler, f.semester.Code, lecture, false); err != nil {
			t.Fatalf("taking the tick back: %v", err)
		}
	}
	want(false)

	// Another semester, an unknown assignment: not found.
	for name, c := range map[string]struct {
		semester string
		id       uuid.UUID
	}{
		"another semester":      {"2028-SS", lecture},
		"an unknown assignment": {f.semester.Code, uuid.New()},
	} {
		for _, done := range []bool{true, false} {
			if _, err := f.timetables.SetAssignmentNoteDone(t.Context(), f.timetabler, c.semester, c.id, done); !errors.Is(err, domain.ErrAssignmentNotFound) {
				t.Errorf("%s, done %v: %v, want ErrAssignmentNotFound", name, done, err)
			}
		}
	}

	// Emptied, the note is gone from the list; the assignment removed takes its tick along.
	if _, err := f.timetables.SetAssignmentNoteDone(t.Context(), f.timetabler, f.semester.Code, lecture, true); err != nil {
		t.Fatalf("ticking off: %v", err)
	}
	f.exec(t, `UPDATE assignment SET note = '  ' WHERE id = $1`, lecture)
	if got := f.assignmentNotes(t); len(got) != 0 {
		t.Errorf("after emptying the note: %+v, want none", got)
	}
	f.exec(t, `DELETE FROM assignment WHERE id = $1`, lecture)
	var left int
	if err := f.schema.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM timetable_assignment_note_done`).Scan(&left); err != nil || left != 0 {
		t.Errorf("after removing the assignment: %d ticks left, %v", left, err)
	}
}

// Only the timetabling office ticks off; the dean's office reads, a plain token does neither.
func TestOnlyTheTimetablerTicksOffAssignmentNotes(t *testing.T) {
	t.Parallel()

	f := newTimetableFixture(t)
	f.fill(t, f.lecture, domain.Assignee{PersonID: testdata.Eins.ID()})
	lecture := f.assignmentOf(t, f.lecture)
	f.exec(t, `UPDATE assignment SET note = 'nur die Vorlesung' WHERE id = $1`, lecture)

	dean := testdata.Vier.Actor(principal.KindInteractive, string(policy.RoleDeansOffice))
	lecturer := testdata.Vier.Actor(principal.KindInteractive, string(policy.RoleLecturer))
	token := testdata.Vier.Actor(principal.KindToken, string(policy.RoleTimetabler))

	view, err := f.timetables.Get(t.Context(), dean, f.semester.Code)
	if err != nil || len(view.AssignmentNotes) != 1 {
		t.Errorf("the dean's office reads %+v, %v; want the one note", view.AssignmentNotes, err)
	}
	for name, a := range map[string]principal.Actor{"the dean's office": dean, "a lecturer": lecturer, "a plain token": token} {
		if _, err := f.timetables.SetAssignmentNoteDone(t.Context(), a, f.semester.Code, lecture, true); !errors.Is(err, domain.ErrTimetableForbidden) {
			t.Errorf("%s ticks off: %v, want ErrTimetableForbidden", name, err)
		}
	}
}
