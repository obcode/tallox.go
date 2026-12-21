package policy

import (
	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/principal"
)

// ModuleMergeReason is what somebody who may not merge a local course into a ZPA module is told.
const ModuleMergeReason = "Zusammenführen können nur die Leitungen, die an beiden Modulen planen " +
	"(Studiengangsleitung des Heimatstudiengangs oder Fachgruppenleitung), und das Dekanat."

// MayMergeLocalModule is the rule for merging a course the faculty entered itself into the ZPA
// module it turned out to be.
//
// Whoever may state the split of *both* rows — the lead of the home programme or of the subject
// group, or the dean's office — and only with full reach. Both, because a merge does more than
// tidy the catalogue: the instances, competences and reservations of the local course move to the
// ZPA module, and with them the question which subject group lead reads them before publication.
// Being allowed to plan the local course is not a licence to hand its rows to another group, and
// being allowed at the ZPA module is not a licence to take rows from somebody else's course.
// Full reach for the reason every planning write has it (MayActWithFullReach): the merge moves rows
// a plain token may not read.
//
// No phase condition, like the rest of the catalogue: a module hangs off no semester.
func MayMergeLocalModule(a principal.Actor,
	localGroup, localHome, targetGroup, targetHome uuid.UUID,
) bool {
	return MayActWithFullReach(a) &&
		MayWriteModuleSplit(a, localGroup, localHome) &&
		MayWriteModuleSplit(a, targetGroup, targetHome)
}
