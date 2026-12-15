package bootstrap_test

import (
	"testing"

	"github.com/obcode/tallox.go/internal/graphqltest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// The CiE offer made with a wish is adopted once its owner holds a part of the cohort — decided
// 2026-12-03 — but never before the assignments are published: CourseInstance.cie is public and the
// assignment is not, so a box that ticked itself on setAssignment would tell everybody who holds
// the cohort.

const publishAssignmentsMutation = `mutation($s: String!) {
	publishAssignments(code: $s) { assignmentsPublishedAt }
}`

// offerCiE records somebody's wish on the fixture's instance, with or without the CiE offer.
func (f assignmentAPIFixture) offerCiE(t *testing.T, who testdata.Persona, cie bool) {
	t.Helper()

	f.setPhase(t, "WISHES")
	graphqltest.New(f.handler).AsUser(who.Mail).MustQuery(t, setWishCiEMutation,
		map[string]any{"p": f.instance, "cie": cie}, &struct{}{})
	f.setPhase(t, "ASSIGNMENT")
}

// listedFor reads CourseInstance.cie as somebody, through every door.
func (f assignmentAPIFixture) listedFor(t *testing.T, who testdata.Persona, want bool, when string) {
	t.Helper()

	graphqltest.EachDoor(t, f.handler, who.Mail, who.Token,
		func(t *testing.T, c *graphqltest.Client) {
			var out englishPossibleOut
			c.MustQuery(t, englishPossibleQuery, map[string]any{"id": f.instance}, &out)
			if out.CourseInstance.Cie != want {
				t.Errorf("%s: the cohort reads cie=%v, want %v", when, out.CourseInstance.Cie, want)
			}
			// A course in English runs in English, the adopted listing too.
			if out.CourseInstance.Cie && !out.CourseInstance.TaughtInEnglish {
				t.Errorf("%s: the cohort is listed but runs in German", when)
			}
		})
}

// englishFor reads CourseInstance.taughtInEnglish as somebody, through every door.
func (f assignmentAPIFixture) englishFor(t *testing.T, who testdata.Persona, want bool, when string) {
	t.Helper()

	graphqltest.EachDoor(t, f.handler, who.Mail, who.Token,
		func(t *testing.T, c *graphqltest.Client) {
			var out englishPossibleOut
			c.MustQuery(t, englishPossibleQuery, map[string]any{"id": f.instance}, &out)
			if out.CourseInstance.TaughtInEnglish != want {
				t.Errorf("%s: the cohort reads taughtInEnglish=%v, want %v", when,
					out.CourseInstance.TaughtInEnglish, want)
			}
		})
}

func (f assignmentAPIFixture) publishAs(t *testing.T, who testdata.Persona) {
	t.Helper()

	graphqltest.New(f.handler).AsUser(who.Mail).MustQuery(t, publishAssignmentsMutation,
		map[string]any{"s": f.semester}, &struct{}{})
}

func TestACiEOfferIsAdoptedWhenTheAssignmentIsPublished(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"LECTURER"}},
		grants{testdata.Drei, []string{"LECTURER", "SUBJECT_GROUP_LEAD"}},
		grants{testdata.Fuenf, []string{"DEANS_OFFICE"}},
	)
	f.leadGroup(t, testdata.Drei, f.group)
	f.offerCiE(t, testdata.Eins, true)
	lecture := f.fill(t, testdata.Drei, f.lecture, testdata.Eins)

	// Assigned but not published: the listing would give the assignment away, so it does not move —
	// for a bystander through every door, and for the assignee too.
	f.listedFor(t, testdata.Zwei, false, "before publication")
	f.listedFor(t, testdata.Eins, false, "before publication")
	// Nor does the language, which would give the assignment away just the same.
	f.englishFor(t, testdata.Zwei, false, "before publication")

	f.publishAs(t, testdata.Fuenf)
	f.listedFor(t, testdata.Zwei, true, "after publication")
	f.englishFor(t, testdata.Zwei, true, "after publication")

	// The assignee takes it off again, and it stays off: a second lab group, a corrected note and
	// a second publication are no new person on the cohort.
	var out struct{ SetCourseInstanceCiE cieOut }
	graphqltest.New(f.handler).AsUser(testdata.Eins.Mail).MustQuery(t, setCiEMutation,
		map[string]any{"id": f.instance, "cie": false}, &out)
	f.fill(t, testdata.Drei, f.lab, testdata.Eins)
	graphqltest.New(f.handler).AsUser(testdata.Drei.Mail).MustQuery(t, setAssignmentMutation,
		map[string]any{"p": f.lecture, "who": testdata.Eins.ID().String(), "note": "corrected",
			"replacing": lecture}, &struct{}{})
	f.publishAs(t, testdata.Fuenf)
	f.listedFor(t, testdata.Zwei, false, "after the assignee took it off")
}

func TestAfterPublicationANewAssigneeBringsTheirCiEOffer(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Zwei, []string{"LECTURER"}},
		grants{testdata.Drei, []string{"LECTURER", "SUBJECT_GROUP_LEAD"}},
		grants{testdata.Fuenf, []string{"DEANS_OFFICE"}},
	)
	f.leadGroup(t, testdata.Drei, f.group)
	f.offerCiE(t, testdata.Eins, true)
	f.offerCiE(t, testdata.Zwei, false)

	// Publishing with nobody on the cohort lists nothing: an offer alone is no listing.
	f.publishAs(t, testdata.Fuenf)
	f.listedFor(t, testdata.Drei, false, "published, nobody assigned")

	// Somebody without the offer changes nothing.
	lecture := f.fill(t, testdata.Drei, f.lecture, testdata.Zwei)
	f.listedFor(t, testdata.Drei, false, "assigned to somebody who offered no CiE")

	// Handing the part to the colleague who offered it lists the cohort at once.
	graphqltest.New(f.handler).AsUser(testdata.Drei.Mail).MustQuery(t, setAssignmentMutation,
		map[string]any{"p": f.lecture, "who": testdata.Eins.ID().String(), "note": nil,
			"replacing": lecture}, &struct{}{})
	f.listedFor(t, testdata.Zwei, true, "handed to the colleague who offered it")
	f.englishFor(t, testdata.Zwei, true, "handed to the colleague who offered it")
}

func TestACiEOfferNeedsEnglishInTheModuleDescriptionToBeAdopted(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Drei, []string{"LECTURER", "SUBJECT_GROUP_LEAD"}},
		grants{testdata.Fuenf, []string{"DEANS_OFFICE"}},
	)
	f.leadGroup(t, testdata.Drei, f.group)
	f.offerCiE(t, testdata.Eins, true)
	// The catalogue changed after the wish: the offer is still on it, the rule is not met.
	f.germanOnly(t)
	f.fill(t, testdata.Drei, f.lecture, testdata.Eins)
	f.publishAs(t, testdata.Fuenf)
	f.listedFor(t, testdata.Drei, false, "German-only module")
}
