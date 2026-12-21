package graph

import (
	"errors"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/graph/model"
	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// What the demand resolvers translate with. Separate from demand.resolvers.go because gqlgen
// rewrites that file from the schema on every generate.

// teachingLoadModel computes the totals here rather than in field resolvers, for the reason
// courseInstanceModel gives: they are sums over a slice that is already loaded.
func teachingLoadModel(l domain.TeachingLoad) *model.ProgrammeTeachingLoad {
	out := &model.ProgrammeTeachingLoad{
		Programme:             programmeModel(l.Programme),
		TeachingHours:         l.TeachingHours(),
		OwnHours:              l.OwnHours(),
		InstanceCount:         l.Instances(),
		FwpInstanceCount:      l.FwpInstances(),
		FwpHours:              l.FwpHours(),
		PartsWithoutHours:     l.PartsWithoutHours(),
		ExternalHours:         l.ExternalHours(),
		ContractLecturerHours: l.ContractLecturerHours,
		Shares:                make([]*model.TeachingLoadShare, 0, len(l.Shares)),
		YearlyQuota:           l.YearlyQuota,
		SemesterQuota:         l.SemesterQuota(),
		Balance:               l.Balance(),
	}
	for _, s := range l.Shares {
		out.Shares = append(out.Shares, &model.TeachingLoadShare{
			HomeProgramme:     programmeModel(s.HomeProgramme),
			TeachingHours:     s.TeachingHours,
			InstanceCount:     s.Instances,
			FwpInstanceCount:  s.FwpInstances,
			FwpHours:          s.FwpHours,
			PartsWithoutHours: s.PartsWithoutHours,
			ExternalHours:     s.ExternalHours,
		})
	}
	return out
}

// programmeQuotaModel reshapes a quota for the wire.
func programmeQuotaModel(q domain.ProgrammeQuota) *model.ProgrammeQuota {
	return &model.ProgrammeQuota{
		Programme:     programmeModel(q.Programme),
		StudyYear:     q.StudyYear,
		TeachingHours: q.TeachingHours,
		SetAt:         q.SetAt,
	}
}

// topicModel is the topic as the schema states it: null for no topic, never the empty string.
func topicModel(topic string) *string {
	if topic == "" {
		return nil
	}
	return &topic
}

// courseInstanceModel reshapes an instance for the wire.
func courseInstanceModel(i domain.CourseInstance) *model.CourseInstance {
	out := &model.CourseInstance{
		ID:                i.ID.String(),
		Semester:          i.SemesterCode,
		Programme:         programmeModel(i.Programme),
		Module:            moduleModel(i.Module),
		Track:             i.Track,
		ProgrammeSemester: i.ProgrammeSemester,
		Note:              i.Note,
		Delivery:          i.Delivery,
		TaughtInEnglish:   i.TaughtInEnglish(),

		TaughtInEnglishOverridden: i.EnglishOverride != nil,
		Cie:                       i.CiE,
		Topic:                     topicModel(i.Topic),
		// Computed here rather than in a field resolver: it is a sum over a slice that is
		// already loaded, and a resolver would suggest it costs something to ask for.
		TeachingHours:         i.TeachingHours(),
		Parts:                 make([]*model.InstancePart, 0, len(i.Parts)),
		BorrowedParts:         make([]*model.BorrowedPart, 0, len(i.BorrowedParts)),
		CoveredBy:             coverageModel(i.CoveredBy),
		Covers:                make([]*model.InstanceCoverage, 0, len(i.Covers)),
		AlsoPlannedSeparately: make([]*model.CourseInstance, 0, len(i.AlsoPlannedSeparately)),
		CreatedAt:             i.CreatedAt,
		UpdatedAt:             i.UpdatedAt,
	}
	for _, p := range i.Parts {
		out.Parts = append(out.Parts, instancePartModel(p))
	}
	for _, b := range i.BorrowedParts {
		borrowed := &model.BorrowedPart{
			Part:      instancePartModel(b.Part),
			FromTrack: b.FromTrack,
		}
		if b.FromProgramme != "" {
			borrowed.FromProgramme = &model.Programme{Code: b.FromProgramme}
		}
		out.BorrowedParts = append(out.BorrowedParts, borrowed)
	}
	for _, c := range i.Covers {
		out.Covers = append(out.Covers, coverageModel(&c))
	}
	for _, o := range i.AlsoPlannedSeparately {
		// Built here rather than through courseInstanceModel, and for the same reason
		// coverageModel builds its own: that call would map this one's coverage and separate
		// offerings in turn, and the depth would be bounded by luck rather than by construction.
		out.AlsoPlannedSeparately = append(out.AlsoPlannedSeparately, &model.CourseInstance{
			ID:                o.ID.String(),
			Semester:          i.SemesterCode,
			Programme:         programmeModel(o.Programme),
			Module:            moduleModel(i.Module),
			Track:             o.Track,
			ProgrammeSemester: o.ProgrammeSemester,
			Parts:             make([]*model.InstancePart, 0),
			BorrowedParts:     make([]*model.BorrowedPart, 0),
			Covers:            make([]*model.InstanceCoverage, 0),

			AlsoPlannedSeparately: make([]*model.CourseInstance, 0),
		})
	}
	return out
}

// coverageModel reshapes one side of a coverage link.
//
// The instance inside it is built directly rather than through courseInstanceModel, and that is
// the recursion guard: courseInstanceModel would map its CoveredBy and Covers in turn. Depth is
// bounded by the schema — an instance that is covered may not also cover — but bounding it here
// too means the shape does not depend on remembering that.
func coverageModel(c *domain.InstanceCoverage) *model.InstanceCoverage {
	if c == nil {
		return nil
	}
	return &model.InstanceCoverage{
		Instance: &model.CourseInstance{
			ID:                c.Instance.ID.String(),
			Semester:          c.Instance.SemesterCode,
			Programme:         programmeModel(c.Instance.Programme),
			Module:            moduleModel(c.Instance.Module),
			Track:             c.Instance.Track,
			ProgrammeSemester: c.Instance.ProgrammeSemester,
			TeachingHours:     c.Instance.TeachingHours(),
			Parts:             make([]*model.InstancePart, 0),
			BorrowedParts:     make([]*model.BorrowedPart, 0),
			Covers:            make([]*model.InstanceCoverage, 0),
			CreatedAt:         c.Instance.CreatedAt,
			UpdatedAt:         c.Instance.UpdatedAt,
		},
		RequestedAt: c.RequestedAt,
		AcceptedAt:  c.AcceptedAt,
		AllTracks:   c.AllTracks,
		Tracks:      tracksModel(c),
	}
}

// tracksModel is never null: an ordinary link spans its one cohort even where the store had no
// reason to say so.
func tracksModel(c *domain.InstanceCoverage) []string {
	if len(c.Tracks) > 0 {
		return c.Tracks
	}
	if c.AllTracks {
		return []string{}
	}
	return []string{c.Instance.Track}
}

func instancePartModel(p domain.InstancePart) *model.InstancePart {
	return &model.InstancePart{
		ID:                 p.ID.String(),
		Kind:               p.Kind,
		Position:           p.Position,
		TeachingHours:      p.TeachingHours,
		SharedAcrossTracks: p.SharedAcrossTracks,
		DividedFrom:        partIDOrNil(p.DividedFrom),
		TaughtBy:           optional(p.TaughtBy),
	}
}

// partIDOrNil is the undivided part a piece was cut from, or nil for an undivided part.
func partIDOrNil(id uuid.UUID) *string {
	if id == uuid.Nil {
		return nil
	}
	s := id.String()
	return &s
}

func copyReportModel(r domain.CopyReport) *model.CopyDemandReport {
	out := &model.CopyDemandReport{
		From:                r.From,
		To:                  r.To,
		Programme:           programmeModel(r.Programme),
		Created:             r.Counts.Created,
		Skipped:             r.Counts.Skipped,
		NotPlanned:          r.Counts.NotPlanned,
		Inactive:            r.Counts.Inactive,
		PartsCreated:        r.Counts.PartsCreated,
		CoverageRequested:   r.Counts.CoverageRequested,
		CoverageNotPossible: r.Counts.CoverageNotPossible,
		Instances:           make([]*model.CourseInstance, 0, len(r.Instances)),
	}
	for _, i := range r.Instances {
		out.Instances = append(out.Instances, courseInstanceModel(i))
	}
	return out
}

// demandPlanModel reshapes the report of a plan.
func demandPlanModel(p domain.DemandPlan) *model.DemandPlanReport {
	out := &model.DemandPlanReport{
		DryRun:        p.DryRun,
		Created:       demandChanges(p.Created),
		Withdrawn:     demandChanges(p.Withdrawn),
		Changed:       demandChanges(p.Changed),
		Coupled:       demandChanges(p.Coupled),
		Promoted:      demandChanges(p.Promoted),
		Refused:       make([]*model.DemandRefusal, 0, len(p.Refused)),
		Instances:     make([]*model.CourseInstance, 0, len(p.Instances)),
		TeachingHours: p.TeachingHours,
	}
	for _, r := range p.Refused {
		out.Refused = append(out.Refused, &model.DemandRefusal{
			ModuleID:   r.ModuleID.String(),
			ModuleName: r.ModuleName,
			Track:      r.Track,
			Code:       r.Code,
			Message:    r.Reason,
			Cause:      instanceUseModel(r.Cause),
		})
	}
	for _, i := range p.Instances {
		out.Instances = append(out.Instances, courseInstanceModel(i))
	}
	return out
}

func splitApplicationModel(a domain.SplitApplication) *model.ModuleSplitApplication {
	out := &model.ModuleSplitApplication{
		DryRun:    a.DryRun,
		Changed:   make([]*model.ModuleSplitChange, 0, len(a.Changed)),
		Refused:   make([]*model.ModuleSplitRefusal, 0, len(a.Refused)),
		Unchanged: a.Unchanged,
	}
	for _, c := range a.Changed {
		out.Changed = append(out.Changed, &model.ModuleSplitChange{
			Instance:            courseInstanceModel(c.Instance),
			TeachingHoursBefore: c.HoursBefore,
			TeachingHoursAfter:  c.HoursAfter,
		})
	}
	for _, r := range a.Refused {
		out.Refused = append(out.Refused, &model.ModuleSplitRefusal{
			Instance: courseInstanceModel(r.Instance),
			Kind:     r.Kind,
			Code:     r.Code,
			Message:  r.Reason,
		})
	}
	return out
}

func demandChanges(changes []domain.DemandChange) []*model.DemandChange {
	out := make([]*model.DemandChange, 0, len(changes))
	for _, c := range changes {
		out = append(out, &model.DemandChange{
			ModuleID:     c.ModuleID.String(),
			ModuleName:   c.ModuleName,
			Track:        c.Track,
			TrackBefore:  c.TrackBefore,
			GroupsBefore: c.GroupsBefore,
			GroupsAfter:  c.GroupsAfter,
			Programme:    optionalProgrammeModel(c.Programme),
		})
	}
	return out
}

// optionalProgrammeModel maps the programme a change happened in, where it is not the one being
// planned. Nil for everything a save does inside its own programme, which is almost all of it.
func optionalProgrammeModel(p *domain.Programme) *model.Programme {
	if p == nil {
		return nil
	}
	return programmeModel(*p)
}

// demandUserFacing turns a service refusal into an error the interface can branch on.
//
// The code is the contract; the German sentence is the part that gets reworded after a support
// question, and matching prose across a repository boundary breaks the first time somebody
// improves a message.
//
// Two of these carry a decision rather than a translation:
//
//   - A refused write is one of three codes, not one, because the repair differs: an unassigned
//     programme lead needs an administrator, the lead of another programme needs the right
//     programme, and a closed phase needs the phase moved. A single FORBIDDEN would send all
//     three to ask the wrong person.
//   - INSTANCE_IN_USE from a single withdrawal says nothing about what is using the instance.
//     A plan's refusals do since 2026-11-20 (DemandRefusal.cause, wishes or an assignment, never
//     a count or a name): everybody who gets one may write the programme's demand and so read its
//     wishes and assignments — bootstrap.TestInstanceInUseTellsNobodySomethingNew — and a lead
//     who cannot tell which of the two is in the way cannot do anything about either.
//   - PART_ASSIGNED does name what hangs off a *part*, because only one thing ever does. It is
//     reachable only by somebody who may write this programme's demand, and they may read its
//     assignments; bootstrap.TestPartAssignedTellsNobodySomethingNew asserts that rather than
//     assuming it.
func demandUserFacing(actor principal.Actor, err error) error {
	switch {
	case err == nil:
		return nil

	case errors.Is(err, domain.ErrCatalogueForbidden), errors.Is(err, domain.ErrForbidden):
		return refusal("FORBIDDEN", domain.ErrCatalogueForbidden.Error())

	case errors.Is(err, domain.ErrNotYourProgramme):
		if policy.HoldsProgrammeLeadWithoutScope(actor) {
			return refusal("PROGRAMME_SCOPE_MISSING", policy.ProgrammeScopeMissingReason)
		}
		return refusal("NOT_YOUR_PROGRAMME", policy.PlanningReason)

	case errors.Is(err, domain.ErrPhaseClosed):
		return refusal("DEMAND_PHASE_CLOSED", policy.PhaseClosedReason)

	case errors.Is(err, domain.ErrEnglishNotOffered):
		return refusal("ENGLISH_NOT_OFFERED", err.Error())
	case errors.Is(err, domain.ErrCiENeedsEnglish):
		return refusal("CIE_NEEDS_ENGLISH", err.Error())
	case errors.Is(err, domain.ErrModuleNotDecomposed):
		return refusal("MODULE_NOT_DECOMPOSED", err.Error())
	case errors.Is(err, domain.ErrModuleNotPlanned):
		return refusal("MODULE_NOT_PLANNED", err.Error())
	case errors.Is(err, domain.ErrModuleInactive):
		return refusal("MODULE_INACTIVE", err.Error())
	case errors.Is(err, domain.ErrTrackTaken):
		return refusal("TRACK_TAKEN", err.Error())
	case errors.Is(err, domain.ErrInstanceInUse):
		return refusal("INSTANCE_IN_USE", err.Error())
	case errors.Is(err, domain.ErrPartAssigned):
		return refusal("PART_ASSIGNED", err.Error())
	case errors.Is(err, domain.ErrInstanceNotFound):
		return refusal("INSTANCE_NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrPartNotFound):
		return refusal("PART_NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrTrackInvalid):
		return refusal("TRACK_INVALID", err.Error())
	case errors.Is(err, domain.ErrProgrammeSemesterInvalid):
		return refusal("PROGRAMME_SEMESTER_INVALID", err.Error())
	case errors.Is(err, domain.ErrNoteTooLong):
		return refusal("NOTE_TOO_LONG", err.Error())
	case errors.Is(err, domain.ErrPartInvalid):
		return refusal("PART_INVALID", err.Error())
	case errors.Is(err, domain.ErrTooManyParts):
		return refusal("TOO_MANY_PARTS", err.Error())
	case errors.Is(err, domain.ErrTooManyTracks):
		return refusal("TOO_MANY_TRACKS", err.Error())
	case errors.Is(err, domain.ErrTooManyGroups):
		return refusal("TOO_MANY_GROUPS", err.Error())
	case errors.Is(err, domain.ErrDuplicateEntry):
		return refusal("DUPLICATE_ENTRY", err.Error())
	case errors.Is(err, domain.ErrNoSiblingTracks):
		return refusal("NO_SIBLING_TRACKS", err.Error())
	case errors.Is(err, domain.ErrNotSharedAcrossTracks):
		return refusal("NOT_SHARED_ACROSS_TRACKS", err.Error())
	case errors.Is(err, domain.ErrPartDivided):
		return refusal("PART_DIVIDED", err.Error())

	// The coverage refusals. Each names its own repair, which is why they are separate codes
	// rather than one COVERAGE_REFUSED: somebody told "that is not allowed" asks for a permission
	// they already hold, and the four impossible-target cases have four different fixes.
	case errors.Is(err, domain.ErrCoverageNotRequested):
		return refusal("COVERAGE_NOT_REQUESTED", err.Error())
	case errors.Is(err, domain.ErrCoverageAlreadySet):
		return refusal("COVERAGE_ALREADY_SET", err.Error())
	case errors.Is(err, domain.ErrCoverageAlreadyAccepted):
		return refusal("COVERAGE_ALREADY_ACCEPTED", err.Error())
	case errors.Is(err, domain.ErrCoverageSameProgramme):
		return refusal("COVERAGE_SAME_PROGRAMME", err.Error())
	case errors.Is(err, domain.ErrCoverageModuleMismatch):
		return refusal("COVERAGE_MODULE_MISMATCH", err.Error())
	case errors.Is(err, domain.ErrCoverageWouldChain):
		return refusal("COVERAGE_WOULD_CHAIN", err.Error())
	case errors.Is(err, domain.ErrCoverageSelf):
		return refusal("COVERAGE_SELF", err.Error())
	case errors.Is(err, domain.ErrInstanceCovered):
		return refusal("INSTANCE_COVERED", err.Error())
	case errors.Is(err, domain.ErrProgrammeNotFound):
		return refusal("PROGRAMME_NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrProgrammeNotPlanned):
		// Its own code rather than NOT_YOUR_PROGRAMME: the caller may well lead a programme, and
		// the repair is not a grant. Either this faculty does not run this programme, or it has
		// run out — and both need somebody to decide, not somebody to be granted something.
		return refusal("PROGRAMME_NOT_PLANNED", err.Error())
	case errors.Is(err, domain.ErrSameSemester):
		return refusal("SAME_SEMESTER", err.Error())
	case errors.Is(err, domain.ErrQuotaInvalid):
		return refusal("QUOTA_INVALID", err.Error())
	case errors.Is(err, domain.ErrStudyYearOutOfRange):
		return refusal("STUDY_YEAR_OUT_OF_RANGE", err.Error())

	// The semester refusals, which arrive through the same service because every demand names a
	// semester. Same codes as the semester area uses, so that a client branches on one meaning
	// per code rather than on one meaning per field.
	case semesterRefusal(err) != nil:
		return semesterRefusal(err)

	default:
		// Anything else is ours, not the caller's — see internalRefusal for why the sentence is
		// generic and the log line is not.
		return internalRefusal("demand", err)
	}
}

// instanceUseModel is the cause of a refusal as the schema spells it.
func instanceUseModel(c *domain.InstanceUse) *model.InstanceUse {
	if c == nil {
		return nil
	}
	m := model.InstanceUse(*c)
	return &m
}

func moduleMergeModel(m domain.ModuleMerge) *model.ModuleMerge {
	out := &model.ModuleMerge{
		DryRun:     m.DryRun,
		Merged:     m.Merged,
		Moved:      make([]*model.CourseInstance, 0, len(m.Moved)),
		Collisions: make([]*model.ModuleMergeCollision, 0, len(m.Collisions)),
	}
	for _, i := range m.Moved {
		out.Moved = append(out.Moved, courseInstanceModel(i))
	}
	for _, c := range m.Collisions {
		out.Collisions = append(out.Collisions, &model.ModuleMergeCollision{
			Local:    courseInstanceModel(c.Local),
			Existing: courseInstanceModel(c.Existing),
		})
	}
	return out
}
