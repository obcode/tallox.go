package bootstrap_test

import (
	"slices"
	"testing"

	"github.com/obcode/tallox.go/internal/graphqltest"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// A pool — coverage by every cohort of the holding programme — through every door.
//
// Asking and agreeing are the coverage handshake with one more argument, so they carry its
// @fullReach: the browser and a full-reach token may, a plain token may not. Reading is the demand,
// readable through both doors.

const poolCoverageQuery = `query($s: String!) {
	courseInstances(semester: $s) {
		id track teachingHours
		programme { code }
		parts { kind }
		borrowedParts { fromTrack }
		coveredBy { acceptedAt allTracks tracks instance { id track programme { code } } }
		covers { acceptedAt allTracks tracks instance { id programme { code } } }
	}
}`

type poolCoverageRow struct {
	ID            string
	Track         string
	TeachingHours float64
	Programme     struct{ Code string }
	Parts         []struct{ Kind string }
	BorrowedParts []struct{ FromTrack string }
	CoveredBy     *struct {
		AcceptedAt *string
		AllTracks  bool
		Tracks     []string
		Instance   struct {
			ID        string
			Track     string
			Programme struct{ Code string }
		}
	}
	Covers []struct {
		AcceptedAt *string
		AllTracks  bool
		Tracks     []string
		Instance   struct {
			ID        string
			Programme struct{ Code string }
		}
	}
}

func TestAPoolThroughEveryDoor(t *testing.T) {
	t.Parallel()

	f := demandHandler(t,
		map[string][]string{
			testdata.Vier.Mail: {storetest.FixtureProgrammeA},
			testdata.Eins.Mail: {storetest.FixtureProgrammeB},
		},
		grants{testdata.Vier, []string{"LECTURER", "PROGRAMME_LEAD"}},
		grants{testdata.Eins, []string{"LECTURER", "PROGRAMME_LEAD"}})

	hostLead := graphqltest.New(f.handler).AsUser(testdata.Vier.Mail).On(graphqltest.Browser)
	guestBrowser := graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).On(graphqltest.Browser)
	guestPlain := graphqltest.New(f.handler).WithToken(testdata.Eins.Token).On(graphqltest.Token)
	guestFull := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Eins)).
		On(graphqltest.Token)

	var declared struct {
		DeclareCourseInstance struct{ ID string }
	}
	hostLead.MustQuery(t, declareMutation, declareInput(f, storetest.FixtureProgrammeA, "2027-SS", "A"), &declared)
	anchorID := declared.DeclareCourseInstance.ID
	hostLead.MustQuery(t, declareMutation, declareInput(f, storetest.FixtureProgrammeA, "2027-SS", "B"), &declared)
	secondID := declared.DeclareCourseInstance.ID
	guestBrowser.MustQuery(t, declareMutation, declareInput(f, storetest.FixtureProgrammeB, "2027-SS", ""), &declared)
	guestID := declared.DeclareCourseInstance.ID

	// The guest arrived held with the first cohort; planned apart, so the pool is asked for anew.
	guestBrowser.MustQuery(t, `mutation($id: ID!) { releaseInstanceCoverage(id: $id) { id } }`,
		map[string]any{"id": guestID}, &struct{ ReleaseInstanceCoverage struct{ ID string } }{})

	const request = `mutation($id: ID!, $by: ID!) {
		requestInstanceCoverage(id: $id, coveredBy: $by, allTracks: true) {
			parts { kind }
			coveredBy { acceptedAt allTracks tracks }
		}
	}`
	const accept = `mutation($id: ID!) { acceptInstanceCoverage(id: $id) { id } }`
	ask := map[string]any{"id": guestID, "by": anchorID}

	// A plain token may not ask, and is refused before anything is looked at.
	assertRefusal(t, guestPlain.Do(t, request, ask), "FULL_REACH_REQUIRED")

	// A full-reach token may, exactly as the browser would.
	var asked struct {
		RequestInstanceCoverage struct {
			Parts     []struct{ Kind string }
			CoveredBy struct {
				AcceptedAt *string
				AllTracks  bool
				Tracks     []string
			}
		}
	}
	guestFull.MustQuery(t, request, ask, &asked)
	got := asked.RequestInstanceCoverage
	if !got.CoveredBy.AllTracks || got.CoveredBy.AcceptedAt != nil {
		t.Errorf("the request reads pool=%v accepted=%v, want a pending pool",
			got.CoveredBy.AllTracks, got.CoveredBy.AcceptedAt)
	}
	if !slices.Equal(got.CoveredBy.Tracks, []string{"A", "B"}) {
		t.Errorf("the requested pool spans %v, want [A B]", got.CoveredBy.Tracks)
	}
	if len(got.Parts) != 2 {
		t.Errorf("asking removed parts (%d left); nothing changes before the agreement", len(got.Parts))
	}

	// The asking side may not agree for the holder, through either door that may act at all, and
	// the refusal says nothing about the database.
	for _, c := range []*graphqltest.Client{guestBrowser, guestFull} {
		resp := c.Do(t, accept, map[string]any{"id": guestID})
		assertRefusal(t, resp, "NOT_YOUR_PROGRAMME")
		for _, message := range resp.Messages() {
			graphqltest.AssertNoLeak(t, message,
				append(graphqltest.DatabaseNoise(), "course_instance", "covers_all_tracks", "constraint")...)
		}
	}
	assertRefusal(t, graphqltest.New(f.handler).WithToken(testdata.Vier.Token).On(graphqltest.Token).
		Do(t, accept, map[string]any{"id": guestID}), "FULL_REACH_REQUIRED")

	hostLead.MustQuery(t, accept, map[string]any{"id": guestID}, &struct{ AcceptInstanceCoverage struct{ ID string } }{})

	// Read through both doors, and through the full-reach token: the guest is a pool across both
	// cohorts, and each cohort of the holder says it holds it.
	check := func(t *testing.T, c *graphqltest.Client, wantTracks []string, wantAnchor string) {
		t.Helper()
		var out struct{ CourseInstances []poolCoverageRow }
		c.MustQuery(t, poolCoverageQuery, map[string]any{"s": "2027-SS"}, &out)

		hosts := 0
		for _, i := range out.CourseInstances {
			switch i.Programme.Code {
			case storetest.FixtureProgrammeB:
				if i.CoveredBy == nil || !i.CoveredBy.AllTracks || i.CoveredBy.AcceptedAt == nil {
					t.Fatalf("the guest does not read as an agreed pool: %+v", i.CoveredBy)
				}
				if !slices.Equal(i.CoveredBy.Tracks, wantTracks) {
					t.Errorf("the pool spans %v, want %v", i.CoveredBy.Tracks, wantTracks)
				}
				if i.CoveredBy.Instance.ID != wantAnchor {
					t.Errorf("the pool is anchored at %s", i.CoveredBy.Instance.Track)
				}
				if i.TeachingHours != 0 || len(i.Parts) != 0 {
					t.Errorf("the pool guest costs %v hours with %d parts, want nothing", i.TeachingHours, len(i.Parts))
				}
				if len(i.BorrowedParts) != 2*len(wantTracks) {
					t.Errorf("the pool guest attends %d parts, want those of %d cohorts", len(i.BorrowedParts), len(wantTracks))
				}
			case storetest.FixtureProgrammeA:
				hosts++
				if len(i.Covers) != 1 || !i.Covers[0].AllTracks || i.Covers[0].Instance.ID != guestID {
					t.Errorf("cohort %s does not list the pool: %+v", i.Track, i.Covers)
				} else if !slices.Equal(i.Covers[0].Tracks, wantTracks) {
					t.Errorf("cohort %s lists the pool spanning %v", i.Track, i.Covers[0].Tracks)
				}
			}
		}
		if hosts != len(wantTracks) {
			t.Errorf("read %d cohorts of the holder, want %d", hosts, len(wantTracks))
		}
	}
	graphqltest.EachDoor(t, f.handler, testdata.Eins.Mail, testdata.Eins.Token,
		func(t *testing.T, c *graphqltest.Client) { check(t, c, []string{"A", "B"}, anchorID) })
	t.Run("full reach", func(t *testing.T) { check(t, guestFull, []string{"A", "B"}, anchorID) })

	// Withdrawing the anchor keeps the pool: it moves to the remaining cohort.
	var withdrawn struct{ WithdrawCourseInstance string }
	hostLead.MustQuery(t, `mutation($id: ID!) { withdrawCourseInstance(id: $id) }`,
		map[string]any{"id": anchorID}, &withdrawn)
	graphqltest.EachDoor(t, f.handler, testdata.Eins.Mail, testdata.Eins.Token,
		func(t *testing.T, c *graphqltest.Client) { check(t, c, []string{"B"}, secondID) })
}
