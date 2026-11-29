package policy

import "github.com/obcode/tallox.go/internal/principal"

// The timetabling office (2026-11-29): the people who turn the finished planning into a timetable
// and enter it, by hand, into the examination office's system. Nothing is pushed there; Tallox
// shows them every course instance with its parts and who holds them, and they tick off what they
// have transferred.
//
// What the role means in rules:
//
//   - It reads every assignment of every programme, before publication as well, but only with
//     full reach — a browser session or a full-reach token, like every planning role. The view
//     says when the assignments are not yet published (UnpublishedAssignmentScope).
//   - It marks a course instance as transferred, and clears the mark. Nobody else does: the dean's
//     office reads the view and the marks, and sets none (decided with the role).
//   - Held alone it is an Onlooker: no wishes, no desired or assigned hours of others, not even
//     published ones, and no statements of its own.
//
// Permanent, like the leads: the timetable is made every semester by the same people.

// TimetablerOnly reports whether the actor holds TIMETABLER and nothing else.
func TimetablerOnly(a principal.Actor) bool {
	roles := RolesOf(a)
	return a.Authenticated() && roles.Has(RoleTimetabler) && len(roles) == 1
}

// MayReadTimetable reports whether the actor may read the timetabling view: the course instances
// with their assignments and the transfer marks. The timetabling office and the dean's office,
// with full reach — the view carries assignments that are not yet published.
func MayReadTimetable(a principal.Actor) bool {
	return a.Authenticated() && a.ActsWithFullReach() &&
		RolesOf(a).Any(RoleTimetabler, RoleDeansOffice)
}

// MayMarkTimetableTransfer reports whether the actor may set or clear the mark "transferred to the
// examination office's system". The timetabling office alone, with full reach: the mark is its
// own bookkeeping, and its refusals answer which instances exist in a semester, which the view
// does too.
func MayMarkTimetableTransfer(a principal.Actor) bool {
	return a.Authenticated() && a.ActsWithFullReach() && RolesOf(a).Has(RoleTimetabler)
}

// TimetableReason is the refusal for somebody who may not read the view or set the mark.
const TimetableReason = "Die Stundenplanung sehen nur die Stundenplanung und das Dekanat; " +
	"den Haken „ins ZPA übernommen“ setzt nur die Stundenplanung."

// TimetablerReason is the refusal the timetabling office meets on a write path other than its
// mark.
const TimetablerReason = "Mit der Rolle Stundenplanung liest Du die Planung und hakst ab, was ins " +
	"ZPA übernommen ist; eintragen lässt sich hier sonst nichts."
