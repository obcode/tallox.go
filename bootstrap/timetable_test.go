package bootstrap_test

import (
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
