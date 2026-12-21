package domain

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

var (
	// ErrNotYourModuleMerge is a merge by somebody who does not plan both rows. What the caller
	// reads is policy.ModuleMergeReason, chosen in the mapping like the split's refusal.
	ErrNotYourModuleMerge = errors.New("dieses Modul führt jemand anderes zusammen")
	// ErrModuleMerged is a local course that has already been merged into a ZPA module.
	ErrModuleMerged = errors.New(
		"diese Lehrveranstaltung ist schon mit einem Modul aus dem ZPA zusammengeführt")
	// ErrMergeTargetInvalid is a target that is not an active module from the ZPA.
	ErrMergeTargetInvalid = errors.New(
		"zusammengeführt wird nur mit einem aktiven Modul aus dem ZPA")
)

// ModuleMerge is the answer of a merge, or of its preview.
type ModuleMerge struct {
	// DryRun is true when nothing was written on purpose.
	DryRun bool
	// Merged is true when the merge was written: not a dry run, and no collision.
	Merged bool
	// Moved are the instances that move — after a merge, as they are now, under the ZPA module.
	Moved []CourseInstance
	// Collisions are the cohorts that stand in the way. Any of them means nothing was written.
	Collisions []ModuleMergeCollision
}

// ModuleMergeCollision is a cohort of the local course that the ZPA module already has: same
// semester, programme and track, or a covered cohort on both sides.
type ModuleMergeCollision struct {
	Local    CourseInstance
	Existing CourseInstance
}

// MergeLocalModule merges a course the faculty entered itself into the ZPA module it turned out
// to be.
//
// # What moves
//
// The instances, with their parts and so with their wishes and assignments — ids stay as they
// are, so the ZPA's export only sees the module change. Competences, reservations, wish limits,
// subscriptions and the history of announcements move as well. Where both rows have an entry for
// the same thing, the ZPA module's stays: its split (whole or not at all), its subject group, a
// competence of the same person; of two reservations of the same person the ZPA module's row stays
// with the higher of the two priorities. The ZPA module's own attributes (PBLV, semester span) are
// not touched. The local course is taken out of the lists and points at the ZPA module.
//
// # When not
//
// If the ZPA module already has a cohort the local course has too, in the same semester and
// programme, nothing is written and the answer names the pairs: putting two assignments together
// is somebody's decision, not a merge's. All semesters move, FINAL ones too — it is the same
// course, and the inactive local row would otherwise keep history nobody finds.
//
// # Who
//
// policy.MayMergeLocalModule: whoever may state the split of both rows, with full reach. The
// rows are read first because the rule is about them; modules are no secret, so an id that names
// no local course answers ErrModuleNotFound to anybody. The answer carries instances only, which
// every account reads — nothing about competences or reservations, not even how many moved.
func (s *DemandService) MergeLocalModule(ctx context.Context, actor principal.Actor,
	localID, targetID uuid.UUID, dryRun bool,
) (ModuleMerge, error) {
	if err := mayRead(actor); err != nil {
		return ModuleMerge{}, err
	}

	local, err := s.catalogue.ModuleByID(ctx, localID)
	if err != nil {
		return ModuleMerge{}, err
	}
	if local == nil || local.Source != ModuleSourceLocal {
		return ModuleMerge{}, ErrModuleNotFound
	}
	target, err := s.catalogue.ModuleByID(ctx, targetID)
	if err != nil {
		return ModuleMerge{}, err
	}
	if target == nil {
		return ModuleMerge{}, ErrMergeTargetInvalid
	}

	if !policy.MayMergeLocalModule(actor,
		subjectGroupOf(*local), local.HomeProgramme.ID,
		subjectGroupOf(*target), target.HomeProgramme.ID) {
		return ModuleMerge{}, ErrNotYourModuleMerge
	}

	if target.Source != ModuleSourceZPA || !target.Active || target.RetiredAt != nil {
		return ModuleMerge{}, ErrMergeTargetInvalid
	}
	merged, err := s.store.ModuleMergedInto(ctx, localID)
	if err != nil {
		return ModuleMerge{}, err
	}
	if merged != nil {
		return ModuleMerge{}, ErrModuleMerged
	}
	return s.store.MergeLocalModule(ctx, localID, targetID, actor.ID, dryRun)
}

// ModuleMergedInto is the ZPA module a merged local course went to, or nil. Modules are no secret:
// whoever reads the catalogue reads this.
func (s *DemandService) ModuleMergedInto(ctx context.Context, actor principal.Actor,
	moduleID uuid.UUID,
) (*uuid.UUID, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	return s.store.ModuleMergedInto(ctx, moduleID)
}

func subjectGroupOf(m Module) uuid.UUID {
	if m.SubjectGroup == nil {
		return uuid.Nil
	}
	return m.SubjectGroup.ID
}
