package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/mail"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/testdata"
)

// The timetabling office's notes and its mail "changed since transfer", against a real database:
// the detection compares the view with the mark in SQL, and who is told is decided by the role in
// the fan-out query.

type timetableMailFixture struct {
	timetableFixture
	n      *store.Notifications
	sender *recordingSender
}

func newTimetableMailFixture(t *testing.T) timetableMailFixture {
	t.Helper()

	f := timetableMailFixture{
		timetableFixture: newTimetableFixture(t),
		sender:           &recordingSender{},
	}
	f.n = store.NewNotifications(f.schema.Pool)
	f.exec(t, `INSERT INTO person_role (person_id, role) VALUES ($1, 'TIMETABLER')`, testdata.Vier.ID())
	return f
}

func (f timetableMailFixture) tick(t *testing.T, at time.Time) []domain.OutgoingMail {
	t.Helper()

	d := domain.NewDispatcher(f.n, mail.NewRenderer("https://tallox.example.org"), f.sender,
		func() time.Time { return at })
	if err := d.Tick(t.Context()); err != nil {
		t.Fatalf("cannot tick: %v", err)
	}
	return f.sender.take()
}

func (f timetableMailFixture) subscribe(t *testing.T, who testdata.Persona) {
	t.Helper()

	// Through the store, past the service's rule: the fan-out has to hold on its own.
	if _, err := f.n.Subscribe(t.Context(), domain.NewNotificationSubscription{
		PersonID: who.ID(), Kind: domain.NotifyTimetableChanged, Delivery: domain.DeliverImmediately,
	}); err != nil {
		t.Fatalf("cannot subscribe %s: %v", who.Name, err)
	}
}

// A change after the mark is told once it has stood for the settle time, to who holds the role
// now, naming the aspect and never the person; once, until the mark is set again.
func TestATransferredInstanceThatChangesIsToldToTheTimetablers(t *testing.T) {
	t.Parallel()

	f := newTimetableMailFixture(t)
	f.subscribe(t, testdata.Vier) // TIMETABLER
	f.subscribe(t, testdata.Eins) // LECTURER only: never told
	f.subscribe(t, testdata.Zwei) // TIMETABLER until just now
	f.exec(t, `INSERT INTO person_role (person_id, role) VALUES ($1, 'TIMETABLER')`, testdata.Zwei.ID())
	f.exec(t, `DELETE FROM person_role WHERE person_id = $1 AND role = 'TIMETABLER'`, testdata.Zwei.ID())

	f.fill(t, f.lecture, domain.Assignee{PersonID: testdata.Eins.ID()})
	f.mark(t, f.instance)
	if sent := f.tick(t, later()); len(sent) != 0 {
		t.Fatalf("a mark that holds sent %d mails", len(sent))
	}

	f.fill(t, f.lab, domain.Assignee{PersonID: testdata.Drei.ID()})
	if sent := f.tick(t, time.Now()); len(sent) != 0 {
		t.Fatalf("a change younger than the settle time sent %d mails", len(sent))
	}
	sent := f.tick(t, later())
	if got := recipients(sent); !slices.Equal(got, []string{testdata.Vier.Mail}) {
		t.Fatalf("recipients %v, want only the timetabling office", got)
	}
	m := sent[0]
	if !strings.Contains(m.Subject, "ZPA") || !strings.Contains(m.Text, "Lehrende") {
		t.Errorf("the mail does not say what changed: %q\n%s", m.Subject, m.Text)
	}
	for _, p := range []testdata.Persona{testdata.Eins, testdata.Drei} {
		if strings.Contains(m.Text, p.Name) || strings.Contains(m.HTML, p.Name) {
			t.Errorf("the mail names %s", p.Name)
		}
	}

	if again := f.tick(t, later().Add(domain.NotificationSettle)); len(again) != 0 {
		t.Fatalf("the same change was told %d more times", len(again))
	}

	// Entered again, then changed again: news again.
	f.mark(t, f.instance)
	f.exec(t, `UPDATE instance_part SET teaching_hours = 3 WHERE id = $1`, f.lecture)
	f.tick(t, time.Now())
	if got := recipients(f.tick(t, later())); !slices.Equal(got, []string{testdata.Vier.Mail}) {
		t.Errorf("after marking again and another change: recipients %v, want the timetabling office", got)
	}
}

// A change undone within the settle time was never there; a change to an unmarked instance is not
// the timetable's business.
func TestATimetableChangeUndoneInTimeSendsNothing(t *testing.T) {
	t.Parallel()

	f := newTimetableMailFixture(t)
	f.subscribe(t, testdata.Vier)
	f.mark(t, f.instance)

	f.exec(t, `UPDATE course_instance SET delivery = 'BLOCK' WHERE id = $1`, f.instance)
	f.tick(t, time.Now())
	f.exec(t, `UPDATE course_instance SET delivery = 'WEEKLY' WHERE id = $1`, f.instance)
	if sent := f.tick(t, later()); len(sent) != 0 {
		t.Fatalf("a change undone in time sent %d mails", len(sent))
	}
	// Made again later, it waits out its own settle time rather than the stale sighting's.
	f.exec(t, `UPDATE course_instance SET delivery = 'BLOCK' WHERE id = $1`, f.instance)
	if sent := f.tick(t, later()); len(sent) != 0 {
		t.Fatalf("a change seen for the first time sent %d mails", len(sent))
	}

	if err := f.timetables.Clear(t.Context(), f.timetabler, f.semester.Code, f.instance); err != nil {
		t.Fatalf("cannot clear: %v", err)
	}
	f.exec(t, `UPDATE instance_part SET teaching_hours = 3 WHERE id = $1`, f.lecture)
	f.tick(t, time.Now())
	if sent := f.tick(t, later().Add(domain.NotificationSettle)); len(sent) != 0 {
		t.Fatalf("a change to an unmarked instance sent %d mails", len(sent))
	}
}

// The note: one per instance, written and read back, removed when emptied, gone with the instance.
func TestATimetableNote(t *testing.T) {
	t.Parallel()

	f := newTimetableMailFixture(t)
	notes := func() []domain.TimetableNote {
		t.Helper()
		view, err := f.timetables.Get(t.Context(), f.timetabler, f.semester.Code)
		if err != nil {
			t.Fatalf("cannot read the timetable: %v", err)
		}
		return view.Notes
	}

	got, err := f.timetables.SetNote(t.Context(), f.timetabler, f.semester.Code, f.instance, "Raum klären", false)
	if err != nil || got.Body != "Raum klären" || got.Done || got.UpdatedBy != testdata.Vier.Name {
		t.Fatalf("writing: %+v, %v", got, err)
	}
	if _, err := f.timetables.SetNote(t.Context(), f.timetabler, f.semester.Code, f.instance, "Raum klären", true); err != nil {
		t.Fatalf("ticking off: %v", err)
	}
	if n := notes(); len(n) != 1 || !n[0].Done {
		t.Fatalf("after ticking off: %+v", n)
	}

	if _, err := f.timetables.SetNote(t.Context(), f.timetabler, "2028-SS", f.instance, "x", false); err == nil {
		t.Error("a note on an instance of another semester was accepted")
	}
	if _, err := f.timetables.SetNote(t.Context(), f.timetabler, f.semester.Code, uuid.New(), "x", false); err == nil {
		t.Error("a note on an unknown instance was accepted")
	}

	// The note is not the timetable: writing it leaves the mark holding.
	f.mark(t, f.instance)
	if _, err := f.timetables.SetNote(t.Context(), f.timetabler, f.semester.Code, f.instance, "neu", false); err != nil {
		t.Fatalf("rewriting: %v", err)
	}
	if tr := f.transfers(t); len(tr) != 1 || tr[0].ChangedSince() {
		t.Errorf("a note changed the mark: %+v", tr)
	}

	if _, err := f.timetables.SetNote(t.Context(), f.timetabler, f.semester.Code, f.instance, " ", true); err != nil {
		t.Fatalf("emptying: %v", err)
	}
	if n := notes(); len(n) != 0 {
		t.Errorf("after emptying: %+v, want no note", n)
	}

	if _, err := f.timetables.SetNote(t.Context(), f.timetabler, f.semester.Code, f.instance, "weg damit", false); err != nil {
		t.Fatalf("writing again: %v", err)
	}
	f.exec(t, `DELETE FROM course_instance WHERE id = $1`, f.instance)
	if n := notes(); len(n) != 0 {
		t.Errorf("after withdrawing the instance: %+v, want no note", n)
	}
}
