package graph

import (
	"errors"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/graph/model"
	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
)

// The subject group area, on the way out and on the way back.
//
// Nothing here is confidential — a subject group is who works on what, and the counts are over
// catalogue rows. The one thing this file has to get right is that the refusals name what is
// missing rather than saying "not allowed", because the two states an administrator meets here
// have different repairs: a code that is taken, and a person who does not hold the role.

func subjectGroupModel(g domain.SubjectGroup) *model.SubjectGroup {
	return &model.SubjectGroup{
		ID:          g.ID.String(),
		Code:        g.Code,
		Name:        g.Name,
		Active:      g.Active,
		Leads:       personModels(g.Leads),
		Members:     personModels(g.Members),
		ModuleCount: g.ModuleCount,
	}
}

func subjectGroupModels(groups []domain.SubjectGroup) []*model.SubjectGroup {
	out := make([]*model.SubjectGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, subjectGroupModel(g))
	}
	return out
}

// subjectGroupError maps the refusals this area produces to codes the interface branches on.
//
// The German sentence is the half that gets reworded after a support question; the code is the
// stable half of the contract. Anything unrecognised is ours, not the caller's, and leaves as
// the generic INTERNAL with the truth in the log.
func subjectGroupError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrNotAdministrator):
		return refusal("NOT_ADMINISTRATOR", err.Error())
	case errors.Is(err, domain.ErrSubjectGroupNotFound):
		return refusal("SUBJECT_GROUP_NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrSubjectGroupCodeTaken):
		return refusal("SUBJECT_GROUP_CODE_TAKEN", err.Error())
	case errors.Is(err, domain.ErrSubjectGroupCodeInvalid):
		return refusal("SUBJECT_GROUP_CODE_INVALID", err.Error())
	case errors.Is(err, domain.ErrSubjectGroupNameBlank):
		return refusal("SUBJECT_GROUP_NAME_BLANK", err.Error())
	case errors.Is(err, domain.ErrNotYourSubjectGroup),
		errors.Is(err, domain.ErrNotAllowedToFileModules),
		errors.Is(err, domain.ErrModuleFiledElsewhere):
		// One code for the three ways filing can be refused, because the interface does the
		// same thing with all of them: show the sentence. They are separate errors so that the
		// sentence can differ — "not your group", "you lead none", "that module is somebody
		// else's" have three different repairs — and one code because a client branching on
		// which of them it was would be branching on somebody else's subject group.
		return refusal("NOT_YOUR_SUBJECT_GROUP", err.Error())
	case errors.Is(err, domain.ErrNotASubjectGroupLead):
		// The repair is a role grant, not a different group, so it gets its own code — an
		// administrator who reads "that group does not exist" would go looking for the group.
		return refusal("NOT_A_SUBJECT_GROUP_LEAD", err.Error())
	case errors.Is(err, domain.ErrPartnerWritesNothing):
		return refusal("PARTNER_READS_ONLY", policy.PartnerReason)
	case errors.Is(err, domain.ErrObserverWritesNothing):
		return refusal("OBSERVER_READS_ONLY", policy.ObserverReason)
	case errors.Is(err, domain.ErrTimetablerWritesNothing):
		return refusal("TIMETABLER_READS_ONLY", policy.TimetablerReason)
	case errors.Is(err, domain.ErrNotAuthenticated):
		return refusal("UNAUTHENTICATED", "Nicht angemeldet.")
	case coded(err):
		// A refusal another area built — parseID, the semester's — passing through on its way out.
		return err
	}
	return internalRefusal("subjectgroup", err)
}

// parseIDs turns a list of identifiers into uuids, refusing the whole list on the first one that
// is not.
//
// All or nothing rather than skipping the bad ones: these lists are "the set afterwards", so
// dropping an unparsable entry would silently write a smaller set than the caller asked for —
// and on the list of leads, a smaller set is a revocation nobody performed.
func parseIDs(raw []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(raw))
	for _, r := range raw {
		id, err := parseID(r)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// errorsIsSubjectGroupNotFound is the one refusal in this area that is rendered as an empty
// answer rather than as an error.
func errorsIsSubjectGroupNotFound(err error) bool {
	return errors.Is(err, domain.ErrSubjectGroupNotFound)
}

// subjectGroupRefModel reshapes the reference a module carries. nil in, nil out: a module in no
// subject group is the ordinary state until the faculty has worked through its catalogue, and it
// has to render as an absence rather than as an empty group.
func subjectGroupRefModel(ref *domain.SubjectGroupRef) *model.SubjectGroupRef {
	if ref == nil {
		return nil
	}
	return &model.SubjectGroupRef{
		ID:     ref.ID.String(),
		Code:   ref.Code,
		Name:   ref.Name,
		Active: ref.Active,
	}
}

// moduleRefModels reshapes what a subject group holds.
func moduleRefModels(modules []domain.ModuleRef) []*model.ModuleRef {
	out := make([]*model.ModuleRef, 0, len(modules))
	for _, m := range modules {
		out = append(out, &model.ModuleRef{
			ID:                m.ID.String(),
			Name:              m.Name,
			HomeProgrammeCode: m.HomeProgrammeCode,
			Compulsory:        m.Compulsory,
			IndependentWork:   m.IndependentWork,
		})
	}
	return out
}
