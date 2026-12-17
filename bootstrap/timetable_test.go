package bootstrap_test

import (
	"strings"
	"testing"

	"github.com/obcode/tallox.go/internal/graphqltest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// TIMETABLER and the timetabling view through the assembled handler: every door, because the
// realistic failure is a rule that holds in the browser and is forgotten on the token path.

const timetableQuery = `query($s: String!) {
	timetable(semester: $s) {
		semester assignmentsPublished programmes reviewed reviewsComplete
		transfers { courseInstanceId transferredBy changedSince changes }
	}
}`

const markMutation = `mutation($s: String!, $i: ID!) {
	markTimetableTransferred(semester: $s, courseInstance: $i) {
		courseInstanceId transferredBy changedSince changes
	}
}`

const clearMutation = `mutation($s: String!, $i: ID!) {
	clearTimetableTransfer(semester: $s, courseInstance: $i)
}`

const timetableAssignmentsQuery = `query($s: String!) {
	assignments(semester: $s) { id assignee { personId } }
}`

type timetableView struct {
	Timetable struct {
		Semester             string
		AssignmentsPublished bool
		Programmes           int
		Reviewed             int
		ReviewsComplete      bool
		Transfers            []struct {
			CourseInstanceID string
			TransferredBy    *string
			ChangedSince     bool
			Changes          []string
		}
	}
}

// assignLecture puts Eins on the lecture, unpublished.
func (f wishFixture) assignLecture(t *testing.T) {
	t.Helper()

	if _, err := f.schema.Pool.Exec(t.Context(),
		`INSERT INTO assignment (instance_part_id, person_id) VALUES ($1, $2)`,
		f.lecture, testdata.Eins.ID()); err != nil {
		t.Fatalf("cannot assign the lecture: %v", err)
	}
}

// The timetabling office reads every unpublished assignment with full reach, and through a plain
// token only its own — none.
func TestTheTimetablerReadsUnpublishedAssignmentsWithFullReach(t *testing.T) {
	t.Parallel()

	f := wishHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"TIMETABLER"}},
	)
	f.assignLecture(t)

	count := func(t *testing.T, c *graphqltest.Client) int {
		var out struct{ Assignments []struct{ ID string } }
		c.MustQuery(t, timetableAssignmentsQuery, map[string]any{"s": f.semester}, &out)
		return len(out.Assignments)
	}
	for name, tc := range map[string]struct {
		c    *graphqltest.Client
		want int
	}{
		"browser":     {graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser), 1},
		"plain token": {graphqltest.New(f.handler).WithToken(testdata.Zwei.Token), 0},
		"full reach":  {graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Zwei)), 1},
	} {
		if got := count(t, tc.c); got != tc.want {
			t.Errorf("via %s: the timetabling office reads %d unpublished assignments, want %d",
				name, got, tc.want)
		}
	}
}

// The view and the mark: the timetabling office reads and marks with full reach; the dean's office
// reads and does not mark; a lecturer does neither; a plain token meets FULL_REACH_REQUIRED.
func TestTheTimetableThroughEveryDoor(t *testing.T) {
	t.Parallel()

	f := wishHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"TIMETABLER"}},
		grants{testdata.Drei, []string{"DEANS_OFFICE"}},
	)
	f.assignLecture(t)
	vars := map[string]any{"s": f.semester, "i": f.instance}

	full := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Zwei))
	browser := graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser)
	for name, c := range map[string]*graphqltest.Client{"browser": browser, "full reach": full} {
		t.Run(name, func(t *testing.T) {
			var marked struct {
				MarkTimetableTransferred *struct {
					CourseInstanceID string
					TransferredBy    *string
					ChangedSince     bool
				}
			}
			c.MustQuery(t, markMutation, vars, &marked)
			m := marked.MarkTimetableTransferred
			if m == nil || m.CourseInstanceID != f.instance || m.ChangedSince ||
				m.TransferredBy == nil || *m.TransferredBy != testdata.Zwei.Name {
				t.Fatalf("marking answered %+v", m)
			}

			var view timetableView
			c.MustQuery(t, timetableQuery, map[string]any{"s": f.semester}, &view)
			tt := view.Timetable
			if tt.AssignmentsPublished || tt.Programmes != 1 || tt.Reviewed != 0 || tt.ReviewsComplete {
				t.Errorf("the view: %+v, want unpublished, 0 of 1 reviewed", tt)
			}
			if len(tt.Transfers) != 1 || tt.Transfers[0].CourseInstanceID != f.instance {
				t.Errorf("the view's marks: %+v, want the one instance", tt.Transfers)
			}

			var cleared struct{ ClearTimetableTransfer string }
			c.MustQuery(t, clearMutation, vars, &cleared)
			if cleared.ClearTimetableTransfer != f.instance {
				t.Errorf("clearing answered %q, want the instance", cleared.ClearTimetableTransfer)
			}
			c.MustQuery(t, timetableQuery, map[string]any{"s": f.semester}, &view)
			if len(view.Timetable.Transfers) != 0 {
				t.Errorf("after clearing: %+v, want no mark", view.Timetable.Transfers)
			}
			unknown := map[string]any{"s": f.semester, "i": "00000000-0000-0000-0000-000000000001"}
			assertRefusal(t, c.Do(t, markMutation, unknown), "INSTANCE_NOT_FOUND")
			assertRefusal(t, c.Do(t, clearMutation, unknown), "INSTANCE_NOT_FOUND")
		})
	}

	t.Run("plain token", func(t *testing.T) {
		c := graphqltest.New(f.handler).WithToken(testdata.Zwei.Token)
		assertRefusal(t, c.Do(t, timetableQuery, map[string]any{"s": f.semester}), "FULL_REACH_REQUIRED")
		assertRefusal(t, c.Do(t, markMutation, vars), "FULL_REACH_REQUIRED")
		assertRefusal(t, c.Do(t, clearMutation, vars), "FULL_REACH_REQUIRED")
	})

	t.Run("dean's office", func(t *testing.T) {
		c := graphqltest.New(f.handler).AsUser(testdata.Drei.Mail).On(graphqltest.Browser)
		var view timetableView
		c.MustQuery(t, timetableQuery, map[string]any{"s": f.semester}, &view)
		assertRefusal(t, c.Do(t, markMutation, vars), "FORBIDDEN")
		assertRefusal(t, c.Do(t, clearMutation, vars), "FORBIDDEN")
	})

	// A lecturer is refused by the policy, in the browser where the directive lets it through.
	t.Run("lecturer", func(t *testing.T) {
		c := graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).On(graphqltest.Browser)
		assertRefusal(t, c.Do(t, timetableQuery, map[string]any{"s": f.semester}), "FORBIDDEN")
		assertRefusal(t, c.Do(t, markMutation, vars), "FORBIDDEN")
	})
}

// Held alone the role reads no wish, not even a published one, and states nothing of its own.
func TestTheTimetablerAloneReadsNoWishesAndWritesNothingElse(t *testing.T) {
	t.Parallel()

	f := wishHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"TIMETABLER"}},
	)
	f.register(t, testdata.Eins)
	f.publish(t)

	full := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Zwei))
	graphqltest.EachDoor(t, f.handler, testdata.Zwei.Mail, testdata.Zwei.Token, func(t *testing.T, c *graphqltest.Client) {
		if got := seen(t, c, f.semester); len(got) != 0 {
			t.Errorf("the timetabling office reads published wishes: %v", got)
		}
	})
	if got := seen(t, full, f.semester); len(got) != 0 {
		t.Errorf("via full reach the timetabling office reads published wishes: %v", got)
	}
	for name, c := range map[string]*graphqltest.Client{
		"browser":    graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser),
		"full reach": full,
	} {
		t.Run(name, func(t *testing.T) {
			mustRefuseWith(t, c, `mutation($g: [ID!]!) { setMySubjectGroups(subjectGroupIds: $g) { id } }`,
				map[string]any{"g": []string{f.group.String()}}, "TIMETABLER_READS_ONLY")
		})
	}
}

// An administrator gives themselves TIMETABLER only with an expiry: it reads every unpublished
// assignment. For anybody else it is permanent.
func TestTimetablerIsASelfGrantThatExpires(t *testing.T) {
	t.Parallel()

	c := graphqltest.New(adminHandler(t)).AsUser(testdata.Sechs.Mail)
	mustRefuseWith(t, c, setRolesMutation,
		map[string]any{"id": testdata.Sechs.ID().String(), "roles": []string{"ADMIN", "LECTURER", "TIMETABLER"}},
		"SELF_GRANT_MUST_EXPIRE")

	var got struct{ SetPersonRoles struct{ Roles []string } }
	c.MustQuery(t, setRolesMutation,
		map[string]any{"id": testdata.Zwei.ID().String(), "roles": []string{"TIMETABLER"}}, &got)
	if len(got.SetPersonRoles.Roles) != 1 || got.SetPersonRoles.Roles[0] != "TIMETABLER" {
		t.Errorf("granting TIMETABLER without an expiry: %v", got.SetPersonRoles.Roles)
	}
}

const noteMutation = `mutation($s: String!, $i: ID!, $b: String!, $d: Boolean!) {
	setTimetableNote(semester: $s, courseInstance: $i, body: $b, done: $d) {
		courseInstanceId body done updatedBy
	}
}`

const notesQuery = `query($s: String!) {
	timetable(semester: $s) { notes { courseInstanceId body done updatedBy } }
}`

type noteRow struct {
	CourseInstanceID string
	Body             string
	Done             bool
	UpdatedBy        *string
}

// The timetabling office's notes: written by the office with full reach, read by the dean's office
// as well, refused to a plain token and to everybody else.
func TestTimetableNotesThroughEveryDoor(t *testing.T) {
	t.Parallel()

	f := wishHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"TIMETABLER"}},
		grants{testdata.Drei, []string{"DEANS_OFFICE"}},
	)
	write := func(body string, done bool) map[string]any {
		return map[string]any{"s": f.semester, "i": f.instance, "b": body, "d": done}
	}
	notes := func(t *testing.T, c *graphqltest.Client) []noteRow {
		t.Helper()
		var out struct{ Timetable struct{ Notes []noteRow } }
		c.MustQuery(t, notesQuery, map[string]any{"s": f.semester}, &out)
		return out.Timetable.Notes
	}

	full := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Zwei))
	browser := graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser)
	for name, c := range map[string]*graphqltest.Client{"browser": browser, "full reach": full} {
		t.Run(name, func(t *testing.T) {
			var out struct{ SetTimetableNote noteRow }
			c.MustQuery(t, noteMutation, write("  Raum klären  ", false), &out)
			n := out.SetTimetableNote
			if n.CourseInstanceID != f.instance || n.Body != "Raum klären" || n.Done ||
				n.UpdatedBy == nil || *n.UpdatedBy != testdata.Zwei.Name {
				t.Fatalf("writing answered %+v", n)
			}
			c.MustQuery(t, noteMutation, write("Raum klären", true), &out)
			if got := notes(t, c); len(got) != 1 || !got[0].Done {
				t.Fatalf("after ticking it off: %+v", got)
			}

			c.MustQuery(t, noteMutation, write("   ", false), &out)
			if out.SetTimetableNote.Body != "" {
				t.Errorf("removing answered %+v, want an empty note", out.SetTimetableNote)
			}
			if got := notes(t, c); len(got) != 0 {
				t.Errorf("after removing: %+v, want no note", got)
			}

			unknown := map[string]any{"s": f.semester, "i": "00000000-0000-0000-0000-000000000001",
				"b": "x", "d": false}
			assertRefusal(t, c.Do(t, noteMutation, unknown), "INSTANCE_NOT_FOUND")
			assertRefusal(t, c.Do(t, noteMutation, write(strings.Repeat("x", 2001), false)), "NOTE_TOO_LONG")
		})
	}

	browser.MustQuery(t, noteMutation, write("Blocktermine offen", false), &struct{}{})

	t.Run("plain token", func(t *testing.T) {
		c := graphqltest.New(f.handler).WithToken(testdata.Zwei.Token)
		assertRefusal(t, c.Do(t, notesQuery, map[string]any{"s": f.semester}), "FULL_REACH_REQUIRED")
		assertRefusal(t, c.Do(t, noteMutation, write("x", false)), "FULL_REACH_REQUIRED")
	})

	t.Run("dean's office", func(t *testing.T) {
		c := graphqltest.New(f.handler).AsUser(testdata.Drei.Mail).On(graphqltest.Browser)
		if got := notes(t, c); len(got) != 1 || got[0].Body != "Blocktermine offen" {
			t.Errorf("the dean's office reads %+v, want the one note", got)
		}
		assertRefusal(t, c.Do(t, noteMutation, write("x", false)), "FORBIDDEN")
	})

	t.Run("lecturer", func(t *testing.T) {
		c := graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).On(graphqltest.Browser)
		assertRefusal(t, c.Do(t, notesQuery, map[string]any{"s": f.semester}), "FORBIDDEN")
		assertRefusal(t, c.Do(t, noteMutation, write("x", false)), "FORBIDDEN")
	})
}

// Only who reads the timetabling view may be told when it changes. The timetabling office, an
// onlooker for everything else, may subscribe to this one kind — with full reach, like the view.
func TestOnlyTheTimetableReadersSubscribeToItsChanges(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"TIMETABLER"}},
		grants{testdata.Drei, []string{"DEANS_OFFICE"}},
	)
	in := map[string]any{"in": map[string]any{"kind": "TIMETABLE_CHANGED"}}

	for name, c := range map[string]*graphqltest.Client{
		"timetabler in the browser":  graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser),
		"timetabler with full reach": graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Zwei)),
		"dean's office":              graphqltest.New(f.handler).AsUser(testdata.Drei.Mail).On(graphqltest.Browser),
	} {
		var out struct{ SubscribeNotification struct{ Kind string } }
		c.MustQuery(t, subscribeMutation, in, &out)
		if out.SubscribeNotification.Kind != "TIMETABLE_CHANGED" {
			t.Errorf("%s: subscribing answered %+v", name, out.SubscribeNotification)
		}
	}

	for name, c := range map[string]*graphqltest.Client{
		"timetabler with a plain token": graphqltest.New(f.handler).WithToken(testdata.Zwei.Token),
		"lecturer":                      graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).On(graphqltest.Browser),
	} {
		t.Run(name, func(t *testing.T) {
			assertRefusal(t, c.Do(t, subscribeMutation, in), "FORBIDDEN")
		})
	}

	// Everything else stays closed to the timetabling office held alone.
	zwei := graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser)
	assertRefusal(t, zwei.Do(t, subscribeMutation,
		map[string]any{"in": map[string]any{"kind": "PHASE_ADVANCED"}}), "ONLOOKER_SUBSCRIBES")

	// Its recommended set is exactly that one subscription.
	var rec struct {
		SubscribeRecommendedNotifications []struct{ Kind string }
	}
	zwei.MustQuery(t, `mutation { subscribeRecommendedNotifications { kind } }`, nil, &rec)
	if len(rec.SubscribeRecommendedNotifications) != 1 ||
		rec.SubscribeRecommendedNotifications[0].Kind != "TIMETABLE_CHANGED" {
		t.Errorf("the timetabling office was recommended %+v", rec.SubscribeRecommendedNotifications)
	}
}

const assignmentNoteDoneMutation = `mutation($s: String!, $a: ID!, $d: Boolean!) {
	setTimetableAssignmentNoteDone(semester: $s, assignment: $a, done: $d) { assignmentId done }
}`

const assignmentNotesQuery = `query($s: String!) {
	timetable(semester: $s) { assignmentNotes { assignmentId done } }
	assignments(semester: $s) { id note }
}`

type assignmentNoteRow struct {
	AssignmentID string
	Done         bool
}

// The notes on assignments in the timetabling view: the office reads the note through the
// assignments and ticks it off with full reach; the dean's office reads the ticks; a plain token and
// a lecturer neither. A wish's note never shows up there, also once the wishes are published.
func TestTimetableAssignmentNotesThroughEveryDoor(t *testing.T) {
	t.Parallel()

	f := wishHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"TIMETABLER"}},
		grants{testdata.Drei, []string{"DEANS_OFFICE"}},
	)
	// Eins wishes for the instance with a note, and the wishes are published.
	graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).MustQuery(t, setWishMutation,
		map[string]any{"p": f.instance, "prio": "HAPPY_TO", "note": "Wunschnotiz geheim"}, &struct{}{})
	f.publish(t)
	f.assignLecture(t)

	var assignment string
	if err := f.schema.Pool.QueryRow(t.Context(),
		`UPDATE assignment SET note = 'nur dienstags' WHERE instance_part_id = $1 RETURNING id::text`,
		f.lecture).Scan(&assignment); err != nil {
		t.Fatalf("cannot write the assignment note: %v", err)
	}
	read := func(t *testing.T, c *graphqltest.Client) ([]assignmentNoteRow, string) {
		t.Helper()
		var out struct {
			Timetable   struct{ AssignmentNotes []assignmentNoteRow }
			Assignments []struct{ ID, Note string }
		}
		resp := c.Do(t, assignmentNotesQuery, map[string]any{"s": f.semester})
		if strings.Contains(resp.Body, "Wunschnotiz") {
			t.Errorf("a wish's note reached the timetabling view:\n%s", resp.Body)
		}
		c.MustQuery(t, assignmentNotesQuery, map[string]any{"s": f.semester}, &out)
		note := ""
		for _, a := range out.Assignments {
			if a.ID == assignment {
				note = a.Note
			}
		}
		return out.Timetable.AssignmentNotes, note
	}
	tick := func(done bool) map[string]any {
		return map[string]any{"s": f.semester, "a": assignment, "d": done}
	}

	full := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Zwei))
	browser := graphqltest.New(f.handler).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser)
	for name, c := range map[string]*graphqltest.Client{"browser": browser, "full reach": full} {
		t.Run(name, func(t *testing.T) {
			notes, note := read(t, c)
			if len(notes) != 1 || notes[0].AssignmentID != assignment || notes[0].Done || note != "nur dienstags" {
				t.Fatalf("before ticking off: %+v, note %q", notes, note)
			}
			var out struct{ SetTimetableAssignmentNoteDone assignmentNoteRow }
			c.MustQuery(t, assignmentNoteDoneMutation, tick(true), &out)
			if !out.SetTimetableAssignmentNoteDone.Done || out.SetTimetableAssignmentNoteDone.AssignmentID != assignment {
				t.Fatalf("ticking off answered %+v", out.SetTimetableAssignmentNoteDone)
			}
			if notes, _ := read(t, c); len(notes) != 1 || !notes[0].Done {
				t.Fatalf("after ticking off: %+v", notes)
			}
			c.MustQuery(t, assignmentNoteDoneMutation, tick(false), &out)
			if notes, _ := read(t, c); len(notes) != 1 || notes[0].Done {
				t.Fatalf("after taking it back: %+v", notes)
			}
			unknown := map[string]any{"s": f.semester, "a": "00000000-0000-0000-0000-000000000001", "d": true}
			assertRefusal(t, c.Do(t, assignmentNoteDoneMutation, unknown), "ASSIGNMENT_NOT_FOUND")
			assertRefusal(t, c.Do(t, assignmentNoteDoneMutation,
				map[string]any{"s": f.semester, "a": "kein-uuid", "d": true}), "ASSIGNMENT_NOT_FOUND")
		})
	}

	browser.MustQuery(t, assignmentNoteDoneMutation, tick(true), &struct{}{})

	t.Run("plain token", func(t *testing.T) {
		c := graphqltest.New(f.handler).WithToken(testdata.Zwei.Token)
		assertRefusal(t, c.Do(t, `query($s: String!) { timetable(semester: $s) { assignmentNotes { done } } }`,
			map[string]any{"s": f.semester}), "FULL_REACH_REQUIRED")
		assertRefusal(t, c.Do(t, assignmentNoteDoneMutation, tick(false)), "FULL_REACH_REQUIRED")
	})

	t.Run("dean's office", func(t *testing.T) {
		c := graphqltest.New(f.handler).AsUser(testdata.Drei.Mail).On(graphqltest.Browser)
		if notes, _ := read(t, c); len(notes) != 1 || !notes[0].Done {
			t.Errorf("the dean's office reads %+v, want the one ticked note", notes)
		}
		assertRefusal(t, c.Do(t, assignmentNoteDoneMutation, tick(false)), "FORBIDDEN")
	})

	t.Run("lecturer", func(t *testing.T) {
		c := graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).On(graphqltest.Browser)
		assertRefusal(t, c.Do(t, assignmentNoteDoneMutation, tick(false)), "FORBIDDEN")
	})
}
