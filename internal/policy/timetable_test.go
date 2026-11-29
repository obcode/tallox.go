package policy_test

import (
	"testing"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
	"github.com/obcode/tallox.go/internal/testdata"
)

// doorsFor is the three doors somebody holding the given roles comes through.
func doorsFor(roles ...string) map[string]principal.Actor {
	return map[string]principal.Actor{
		"interactive": testdata.Eins.Actor(principal.KindInteractive, roles...),
		"token":       testdata.Eins.Actor(principal.KindToken, roles...),
		"full reach":  testdata.Eins.FullReachActor(roles...),
	}
}

// The view: the timetabling office and the dean's office, with full reach; the mark: the
// timetabling office alone. Nobody else, through no door.
func TestWhoReadsAndMarksTheTimetable(t *testing.T) {
	t.Parallel()

	for _, role := range policy.AllRoles() {
		for door, a := range doorsFor(string(role)) {
			full := door != "token"
			wantRead := full && (role == policy.RoleTimetabler || role == policy.RoleDeansOffice)
			wantMark := full && role == policy.RoleTimetabler
			if got := policy.MayReadTimetable(a); got != wantRead {
				t.Errorf("%s via %s: MayReadTimetable = %v, want %v", role, door, got, wantRead)
			}
			if got := policy.MayMarkTimetableTransfer(a); got != wantMark {
				t.Errorf("%s via %s: MayMarkTimetableTransfer = %v, want %v", role, door, got, wantMark)
			}
		}
	}
	if policy.MayReadTimetable(principal.Actor{}) || policy.MayMarkTimetableTransfer(principal.Actor{}) {
		t.Error("an anonymous caller reaches the timetable")
	}
}

// Every assignment of every programme before publication, with full reach — and through a plain
// token only one's own, like every planning role.
func TestTheTimetablerReadsUnpublishedAssignments(t *testing.T) {
	t.Parallel()

	unpublished := policy.SemesterState{Phase: policy.PhaseReview}
	theirs := policy.Assignment{AssigneeID: testdata.Zwei.ID(), ProgrammeID: programmeTwo}

	for door, a := range doorsFor(string(policy.RoleTimetabler)) {
		want := door != "token"
		if got := policy.CanSeeAssignment(a, unpublished, theirs); got != want {
			t.Errorf("via %s: CanSeeAssignment = %v, want %v", door, got, want)
		}
		if got := policy.AssignmentVisibility(a, unpublished).Matches(theirs); got != want {
			t.Errorf("via %s: AssignmentVisibility matches = %v, want %v", door, got, want)
		}
		if got := policy.AssignmentVisibility(a, unpublished).CoversProgramme(programmeTwo); got != want {
			t.Errorf("via %s: covers a programme = %v, want %v", door, got, want)
		}
		// It plans nothing: the reach is for reading only.
		if policy.MayPlanProgramme(a, programmeTwo) || !policy.PlanningScope(a).Empty() {
			t.Errorf("via %s: the timetabling office may plan demand", door)
		}
		if !policy.AssignmentScope(a).Empty() {
			t.Errorf("via %s: the timetabling office may assign", door)
		}
	}
}

// Held alone it is an onlooker: no wishes, desired or assigned hours of others, not even
// published ones. Held beside LECTURER it is not.
func TestTheTimetablerAloneReadsNoStatements(t *testing.T) {
	t.Parallel()

	everything := policy.SemesterState{
		Phase:                   policy.PhaseReview,
		WishesPublishedAt:       publishedAt,
		AssignmentsPublishedAt:  publishedAt,
		DesiredHoursFrozenAt:    publishedAt,
		DesiredHoursPublishedAt: publishedAt,
	}
	theirs := policy.Wish{OwnerID: testdata.Zwei.ID(), ProgrammeID: programmeOne}
	hours := policy.DesiredHours{OwnerID: testdata.Zwei.ID()}

	for door, a := range doorsFor(string(policy.RoleTimetabler)) {
		if !policy.TimetablerOnly(a) || !policy.Onlooker(a) {
			t.Errorf("via %s: TIMETABLER held alone is not an onlooker", door)
		}
		if policy.CanSeeWish(a, everything, theirs) || policy.WishVisibility(a, everything).Matches(theirs) {
			t.Errorf("via %s: the timetabling office reads a wish", door)
		}
		if policy.CanSeeDesiredHours(a, everything, hours) {
			t.Errorf("via %s: the timetabling office reads desired hours", door)
		}
		if policy.MayServeOneself(a) {
			t.Errorf("via %s: the timetabling office states something of its own", door)
		}
	}
	for door, a := range doorsFor(string(policy.RoleTimetabler), string(policy.RoleLecturer)) {
		if policy.TimetablerOnly(a) || policy.Onlooker(a) {
			t.Errorf("via %s: TIMETABLER beside LECTURER is an onlooker", door)
		}
	}
}
