package bootstrap_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/graphqltest"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Withdrawing one chosen track through the API, by every door that may plan.
//
// The demand screen withdraws a single track with withdrawCourseInstance; the claims are that the
// neighbours keep their letter, that a lecture the track held for its siblings stays with them,
// and that the refusal for a staffed track says nothing about who holds it.

type trackRow struct {
	ID    string
	Track string
	Parts []struct {
		ID                 string
		Kind               string
		SharedAcrossTracks bool
	}
	BorrowedParts []struct {
		FromTrack string
		Part      struct{ Kind string }
	}
}

const tracksQuery = `query($s: String!, $p: String) {
	courseInstances(semester: $s, programme: $p) {
		id track
		parts { id kind sharedAcrossTracks }
		borrowedParts { fromTrack part { kind } }
	}
}`

func tracksOf(t *testing.T, c *graphqltest.Client, semester string) map[string]trackRow {
	t.Helper()

	var out struct{ CourseInstances []trackRow }
	c.MustQuery(t, tracksQuery, map[string]any{"s": semester, "p": storetest.FixtureProgrammeA}, &out)
	m := map[string]trackRow{}
	for _, r := range out.CourseInstances {
		m[r.Track] = r
	}
	return m
}

func letters(m map[string]trackRow) []string {
	out := make([]string, 0, len(m))
	for l := range m {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

func partOf(t *testing.T, r trackRow, kind string) string {
	t.Helper()
	for _, p := range r.Parts {
		if p.Kind == kind {
			return p.ID
		}
	}
	t.Fatalf("track %s holds no %s", r.Track, kind)
	return ""
}

func TestWithdrawingAChosenTrackThroughEveryDoor(t *testing.T) {
	t.Parallel()

	f := demandHandler(t,
		map[string][]string{testdata.Vier.Mail: {storetest.FixtureProgrammeA}},
		grants{testdata.Vier, []string{"PROGRAMME_LEAD"}})
	storetest.SeedPerson(t, f.schema, testdata.Drei, "LECTURER")
	staff := func(t *testing.T, part string) {
		t.Helper()
		if _, err := store.NewAssignments(f.schema.Pool).FillPart(t.Context(), uuid.MustParse(part),
			domain.Assignee{PersonID: testdata.Drei.ID()}, "", testdata.Drei.ID()); err != nil {
			t.Fatalf("cannot staff the part: %v", err)
		}
	}

	browser := graphqltest.New(f.handler).AsUser(testdata.Vier.Mail).On(graphqltest.Browser)
	plain := graphqltest.New(f.handler).WithToken(testdata.Vier.Token).On(graphqltest.Token)
	full := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Vier)).
		On(graphqltest.Token)

	withdraw := `mutation($id: ID!) { withdrawCourseInstance(id: $id) }`

	for _, door := range []struct {
		name     string
		c        *graphqltest.Client
		semester string
	}{
		{"browser", browser, "2027-SS"},
		{"full reach", full, "2027-WS"},
	} {
		t.Run(door.name, func(t *testing.T) {
			// Four tracks, set up in the browser: declaring is not what is under test.
			var declared struct{ DeclareCourseInstance struct{ ID string } }
			browser.MustQuery(t, declareMutation,
				declareInput(f, storetest.FixtureProgrammeA, door.semester, "A"), &declared)
			for _, l := range []string{"B", "C", "D"} {
				browser.MustQuery(t, `mutation($id: ID!, $t: String!) {
					duplicateCourseInstance(id: $id, track: $t) { id }
				}`, map[string]any{"id": declared.DeclareCourseInstance.ID, "t": l}, nil)
			}
			before := tracksOf(t, browser, door.semester)

			// A plain token reaches no planning move.
			assertRefusal(t, plain.Do(t, withdraw, map[string]any{"id": before["C"].ID}),
				"FULL_REACH_REQUIRED")

			// C out of the middle; A, B, D stay as they are.
			var out struct{ WithdrawCourseInstance string }
			door.c.MustQuery(t, withdraw, map[string]any{"id": before["C"].ID}, &out)
			if out.WithdrawCourseInstance != before["C"].ID {
				t.Errorf("withdrawing answered %q, want C's id", out.WithdrawCourseInstance)
			}
			after := tracksOf(t, door.c, door.semester)
			if got := letters(after); !slices.Equal(got, []string{"A", "B", "D"}) {
				t.Fatalf("the tracks are %v, want A, B, D — no letter moves", got)
			}
			for _, l := range []string{"A", "B", "D"} {
				if after[l].ID != before[l].ID {
					t.Errorf("track %s is a different row after withdrawing C", l)
				}
			}

			// A staffed track is refused, and the refusal names nobody.
			staff(t, partOf(t, after["B"], "LAB"))
			resp := door.c.Do(t, withdraw, map[string]any{"id": after["B"].ID})
			assertRefusal(t, resp, "INSTANCE_IN_USE")
			graphqltest.AssertNoLeak(t, strings.Join(resp.Messages(), " | "),
				append(graphqltest.DatabaseNoise(), testdata.Drei.Mail, testdata.Drei.Name)...)

			// A carries the lecture shared with B and D, held by somebody. Withdrawing A keeps
			// the lecture: B holds it now, still shared, and D borrows it from B.
			lecture := partOf(t, after["A"], "LECTURE")
			browser.MustQuery(t, `mutation($id: ID!) { shareInstancePartAcrossTracks(id: $id) { id } }`,
				map[string]any{"id": lecture}, nil)
			staff(t, lecture)
			door.c.MustQuery(t, withdraw, map[string]any{"id": after["A"].ID}, nil)

			last := tracksOf(t, door.c, door.semester)
			if got := letters(last); !slices.Equal(got, []string{"B", "D"}) {
				t.Fatalf("the tracks are %v, want B and D", got)
			}
			var kept bool
			for _, p := range last["B"].Parts {
				if p.ID == lecture && p.SharedAcrossTracks {
					kept = true
				}
			}
			if !kept {
				t.Errorf("B holds %+v, want the shared lecture A carried", last["B"].Parts)
			}
			if b := last["D"].BorrowedParts; len(b) != 1 || b[0].FromTrack != "B" {
				t.Errorf("D borrows %+v, want the lecture from B", b)
			}
		})
	}
}
