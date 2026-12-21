package graph

import (
	"errors"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/google/uuid"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/obcode/tallox.go/graph/model"
	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// What the catalogue resolvers translate with. Separate from catalogue.resolvers.go because
// gqlgen rewrites that file from the schema on every generate.

// programmeModel reshapes a programme for the wire, with its regulations if it carries any.
func programmeModel(p domain.Programme) *model.Programme {
	out := &model.Programme{
		Code:           p.Code,
		Title:          p.Title,
		Active:         p.Active,
		PlanningStatus: p.PlanningStatus,
		Spos:           make([]*model.Spo, 0, len(p.Spos)),
	}
	for _, s := range p.Spos {
		out.Spos = append(out.Spos, spoModel(s, out))
	}
	return out
}

// spoModel reshapes one version of some regulations.
//
// programme is passed in rather than read off the value, so that a version reached through its
// own programme points back at the same object instead of a copy — otherwise a query walking
// programme → spos → programme would render the programme twice, once with its versions and
// once without.
func spoModel(s domain.Spo, programme *model.Programme) *model.Spo {
	out := &model.Spo{
		ID:        s.ID.String(),
		Version:   s.Version,
		Programme: programme,
	}
	if !s.ValidFrom.IsZero() {
		date := model.NewDate(s.ValidFrom)
		out.ValidFrom = &date
	}
	if s.PrimussID != "" {
		id := s.PrimussID
		out.PrimussID = &id
	}
	if out.Programme == nil {
		out.Programme = programmeModel(s.Programme)
	}
	return out
}

// moduleModel reshapes a module, keeping the domain value for the two fields that take an
// argument.
func moduleModel(m domain.Module) *model.Module {
	out := &model.Module{
		ID:                      m.ID.String(),
		Name:                    m.Name,
		HomeProgramme:           programmeModel(m.HomeProgramme),
		SubjectGroup:            subjectGroupRefModel(m.SubjectGroup),
		CourseType:              m.CourseType,
		Frequency:               m.Frequency,
		ContactHoursPerWeek:     m.ContactHoursPerWeek,
		Credits:                 m.Credits,
		Active:                  m.Active,
		Official:                m.Official,
		RetiredAt:               m.RetiredAt,
		Components:              make([]*model.ModuleComponent, 0, len(m.Components)),
		Offerings:               make([]*model.ModuleOffering, 0, len(m.Offerings)),
		Source:                  m.Source,
		Kind:                    m.Kind,
		ProjectBased:            m.ProjectBased,
		EnglishPossible:         m.EnglishPossible(),
		SemesterSpan:            max(m.SemesterSpan, 1),
		ContactHoursPerSemester: m.ContactHoursPerSemester(),
		Domain:                  m,
	}

	if m.Responsible != nil {
		out.Responsible = teacherModel(*m.Responsible)
	}
	if m.ZpaID != nil {
		id := strconv.FormatInt(*m.ZpaID, 10)
		out.ZpaID = &id
	}
	if hours, ok := m.ComponentHours(); ok {
		out.ComponentHours = &hours
	}
	for _, c := range m.Components {
		out.Components = append(out.Components, &model.ModuleComponent{
			ID:            c.ID.String(),
			Kind:          c.Kind,
			TeachingHours: c.TeachingHours,
			Position:      c.Position,
		})
	}
	for _, o := range m.Offerings {
		out.Offerings = append(out.Offerings, &model.ModuleOffering{
			Spo:                  spoModel(o.Spo, nil),
			IsDuty:               o.IsDuty,
			ModuleCodes:          o.ModuleCodes,
			Focuses:              o.Focuses,
			Baskets:              o.Baskets,
			MinProgrammeSemester: o.MinProgrammeSemester,
		})
	}
	return out
}

// teacherModel reshapes somebody who teaches for the wire.
func teacherModel(t domain.Teacher) *model.Teacher {
	out := &model.Teacher{
		ID:                   t.ID.String(),
		Name:                 t.Name,
		SortName:             t.SortName,
		IsProfessor:          t.IsProfessor,
		IsLecturerOnContract: t.IsLecturerOnContract,
		IsHonoraryProfessor:  t.IsHonoraryProfessor,
		IsStaff:              t.IsStaff,
		Active:               t.Active,
		IsUser:               t.IsUser,
		EnteredByHand:        t.EnteredByHand,
		Kind:                 t.Kind(),
	}
	if t.ZPAID != "" {
		id := t.ZPAID
		out.ZpaID = &id
	}
	// The three that are absent rather than empty. A mail address the source does not have is
	// null and not "", because the difference decides whether this person can ever be connected
	// to somebody who signs in.
	if t.Mail != "" {
		mail := t.Mail
		out.Mail = &mail
	}
	if t.Faculty != "" {
		faculty := t.Faculty
		out.Faculty = &faculty
	}
	if t.LastSemester != "" {
		semester := t.LastSemester
		out.LastSemester = &semester
	}
	return out
}

func moduleModels(modules []domain.Module) []*model.Module {
	out := make([]*model.Module, 0, len(modules))
	for _, m := range modules {
		out = append(out, moduleModel(m))
	}
	return out
}

// moduleFilterFrom reads the input, which is optional and may be absent entirely.
func moduleFilterFrom(in *model.ModuleFilter) (domain.ModuleFilter, error) {
	if in == nil {
		return domain.ModuleFilter{}, nil
	}

	filter := domain.ModuleFilter{
		Frequency: in.Frequency,
	}
	if in.Programme != nil {
		filter.Programme = *in.Programme
	}
	if in.Spo != nil {
		id, err := uuid.Parse(*in.Spo)
		if err != nil {
			return filter, badRequest("SPO_ID_INVALID", "Diese Prüfungsordnung gibt es nicht.")
		}
		filter.Spo = id
	}
	if in.Duty != nil {
		filter.Duty = *in.Duty
	}
	if in.Search != nil {
		filter.Search = *in.Search
	}
	if in.IncludeInactive != nil {
		filter.IncludeInactive = *in.IncludeInactive
	}
	if in.WithoutSubjectGroup != nil {
		filter.WithoutSubjectGroup = *in.WithoutSubjectGroup
	}
	if in.SubjectGroup != nil {
		id, err := uuid.Parse(*in.SubjectGroup)
		if err != nil {
			return domain.ModuleFilter{}, refusal("INVALID_ID", "Das ist keine gültige Kennung.")
		}
		filter.SubjectGroup = id
	}
	if in.WithoutComponents != nil {
		filter.WithoutComponents = *in.WithoutComponents
	}
	filter.Degree = in.Degree
	filter.ProjectBased = in.ProjectBased
	if in.Responsible != nil {
		id, err := uuid.Parse(*in.Responsible)
		if err != nil {
			return filter, badRequest("TEACHER_NOT_FOUND", "Diese Person gibt es nicht.")
		}
		filter.Responsible = id
	}
	return filter, nil
}

// componentsFrom reads the split off the wire. Positions are assigned by the service from the
// order, so the input does not carry them.
func componentsFrom(in []*model.ModuleComponentInput) []domain.ModuleComponent {
	out := make([]domain.ModuleComponent, 0, len(in))
	for _, c := range in {
		if c == nil {
			continue
		}
		out = append(out, domain.ModuleComponent{Kind: c.Kind, TeachingHours: c.TeachingHours})
	}
	return out
}

// catalogueUserFacing turns a service refusal into an error the interface can branch on.
//
// The code is the contract and the German sentence is the part that gets reworded — matching
// prose across a repository boundary breaks the first time somebody improves a message.
func catalogueUserFacing(actor principal.Actor, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrCatalogueForbidden):
		return &gqlerror.Error{
			Message:    domain.ErrCatalogueForbidden.Error(),
			Extensions: map[string]any{"code": "FORBIDDEN"},
		}
	case errors.Is(err, domain.ErrSemesterSpanInvalid):
		return &gqlerror.Error{
			Message:    err.Error(),
			Extensions: map[string]any{"code": "SEMESTER_SPAN_INVALID"},
		}
	case errors.Is(err, domain.ErrModuleNotFound):
		return &gqlerror.Error{
			Message:    domain.ErrModuleNotFound.Error(),
			Extensions: map[string]any{"code": "MODULE_NOT_FOUND"},
		}
	case errors.Is(err, domain.ErrNotYourProgramme):
		// Two codes behind one refusal, because the two situations need different actions from
		// the person reading it. A lead who has simply not been assigned a programme should not
		// go asking for a role they already hold.
		if policy.HoldsProgrammeLeadWithoutScope(actor) {
			return &gqlerror.Error{
				Message:    policy.ProgrammeScopeMissingReason,
				Extensions: map[string]any{"code": "PROGRAMME_SCOPE_MISSING"},
			}
		}
		return &gqlerror.Error{
			Message:    policy.PlanningReason,
			Extensions: map[string]any{"code": "NOT_YOUR_PROGRAMME"},
		}
	case errors.Is(err, domain.ErrNotYourModuleSplit):
		// The same two "scope missing" codes as above, and a third for everybody else. Which
		// sentence is chosen in the policy, so the code is chosen to match it.
		switch reason := policy.ModuleSplitRefusal(actor); reason {
		case policy.SubjectGroupScopeMissingReason:
			return &gqlerror.Error{
				Message:    reason,
				Extensions: map[string]any{"code": "SUBJECT_GROUP_SCOPE_MISSING"},
			}
		case policy.ProgrammeScopeMissingReason:
			return &gqlerror.Error{
				Message:    reason,
				Extensions: map[string]any{"code": "PROGRAMME_SCOPE_MISSING"},
			}
		default:
			return &gqlerror.Error{
				Message:    reason,
				Extensions: map[string]any{"code": "NOT_YOUR_MODULE"},
			}
		}
	case errors.Is(err, domain.ErrNotYourModuleMerge):
		// The split rule on both rows, so the same two "scope missing" codes come first.
		switch reason := policy.ModuleSplitRefusal(actor); reason {
		case policy.SubjectGroupScopeMissingReason:
			return &gqlerror.Error{
				Message:    reason,
				Extensions: map[string]any{"code": "SUBJECT_GROUP_SCOPE_MISSING"},
			}
		case policy.ProgrammeScopeMissingReason:
			return &gqlerror.Error{
				Message:    reason,
				Extensions: map[string]any{"code": "PROGRAMME_SCOPE_MISSING"},
			}
		default:
			return &gqlerror.Error{
				Message:    policy.ModuleMergeReason,
				Extensions: map[string]any{"code": "NOT_YOUR_MODULE"},
			}
		}
	case errors.Is(err, domain.ErrModuleMerged):
		return &gqlerror.Error{
			Message:    domain.ErrModuleMerged.Error(),
			Extensions: map[string]any{"code": "MODULE_MERGED"},
		}
	case errors.Is(err, domain.ErrMergeTargetInvalid):
		return &gqlerror.Error{
			Message:    domain.ErrMergeTargetInvalid.Error(),
			Extensions: map[string]any{"code": "MODULE_MERGE_TARGET_INVALID"},
		}
	case errors.Is(err, domain.ErrComponentInvalid):
		return &gqlerror.Error{
			Message:    err.Error(),
			Extensions: map[string]any{"code": "COMPONENTS_INVALID"},
		}
	case errors.Is(err, domain.ErrLocalModuleInvalid):
		return &gqlerror.Error{
			Message:    err.Error(),
			Extensions: map[string]any{"code": "LOCAL_MODULE_INVALID"},
		}
	case errors.Is(err, domain.ErrProgrammeNotFound):
		return &gqlerror.Error{
			Message:    domain.ErrProgrammeNotFound.Error(),
			Extensions: map[string]any{"code": "PROGRAMME_NOT_FOUND"},
		}
	case errors.Is(err, domain.ErrProgrammeNotPlanned):
		// Its own code, because the repair is neither a role nor another programme: somebody has
		// to decide that the faculty plans this one, or it is not this faculty's at all.
		return &gqlerror.Error{
			Message:    domain.ErrProgrammeNotPlanned.Error(),
			Extensions: map[string]any{"code": "PROGRAMME_NOT_PLANNED"},
		}
	case errors.Is(err, domain.ErrProgrammeStatusUnknown):
		return &gqlerror.Error{
			Message:    domain.ErrProgrammeStatusUnknown.Error(),
			Extensions: map[string]any{"code": "PROGRAMME_STATUS_UNKNOWN"},
		}
	case errors.Is(err, domain.ErrDegreeUnknown):
		return &gqlerror.Error{
			Message:    domain.ErrDegreeUnknown.Error(),
			Extensions: map[string]any{"code": "DEGREE_UNKNOWN"},
		}
	case errors.Is(err, domain.ErrLocalModuleNameTaken):
		// Its own code rather than a generic write refusal: the repair is to pick another name,
		// and nothing else about the request is wrong.
		return &gqlerror.Error{
			Message:    err.Error(),
			Extensions: map[string]any{"code": "MODULE_NAME_TAKEN"},
		}
	case errors.Is(err, domain.ErrSubjectGroupNotFound):
		// Only from createLocalModule, and only after the permission said yes — so a caller who
		// reads this one may enter the course, and learns no more than the group list shows them.
		return &gqlerror.Error{
			Message:    domain.ErrSubjectGroupNotFound.Error(),
			Extensions: map[string]any{"code": "SUBJECT_GROUP_NOT_FOUND"},
		}
	case errors.Is(err, domain.ErrModuleInDemand):
		// Its own code, because the repair is somewhere else: the demand page, where the cohorts
		// are withdrawn. Instances are not confidential, so the refusal leaks nothing.
		return &gqlerror.Error{
			Message:    err.Error(),
			Extensions: map[string]any{"code": "MODULE_IN_DEMAND"},
		}
	case errors.Is(err, domain.ErrTeacherEntryRefused):
		return &gqlerror.Error{
			Message:    policy.EnterTeacherReason,
			Extensions: map[string]any{"code": "TEACHER_ENTRY_REFUSED"},
		}
	case errors.Is(err, domain.ErrLocalTeacherInvalid):
		return &gqlerror.Error{
			Message:    err.Error(),
			Extensions: map[string]any{"code": "LOCAL_TEACHER_INVALID"},
		}
	case errors.Is(err, domain.ErrTeacherMailTaken):
		// One code for "somebody who teaches has it" and "somebody with an account has it", and
		// never the constraint: the repair is the same, and the sentence says no more than that.
		return &gqlerror.Error{
			Message:    domain.ErrTeacherMailTaken.Error(),
			Extensions: map[string]any{"code": "TEACHER_MAIL_TAKEN"},
		}
	case errors.Is(err, domain.ErrTeacherNotFound):
		return &gqlerror.Error{
			Message:    domain.ErrTeacherNotFound.Error(),
			Extensions: map[string]any{"code": "TEACHER_NOT_FOUND"},
		}
	default:
		// Anything else is ours, not the caller's. The sentence is generic on purpose: a
		// database error in the clear says things about rows nobody asked about — and it is
		// logged for the same reason the demand's is: a refusal that leaves no trace cannot be
		// answered by the person who meets it or by the one they report it to.
		log.Error().Err(err).
			Str("area", "catalogue").
			Str("actor", actor.ID.String()).
			Str("kind", string(actor.Kind)).
			Msg("refused with INTERNAL")
		return &gqlerror.Error{
			Message:    "Das hat nicht geklappt. Bitte später erneut versuchen.",
			Extensions: map[string]any{"code": "INTERNAL"},
		}
	}
}

func badRequest(code, message string) error {
	return &gqlerror.Error{Message: message, Extensions: map[string]any{"code": code}}
}

// normaliseCode accepts what somebody types for a programme code.
//
// The same normalisation the service applies to a filter, applied here too because these two
// fields take the code as an argument and never reach the service. Upper-cased and trimmed:
// `if` and `IF` are the same programme to a person.
func normaliseCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// localModuleSpec turns the input into what the service takes.
//
// The home programme is filled in by the caller: on the way in it is resolved from the code, and
// on the way through a change it comes off the stored row — which is the whole reason it is not
// set here.
func localModuleSpec(input model.LocalModuleInput) (domain.NewLocalModule, error) {
	components := make([]domain.ModuleComponent, 0, len(input.Components))
	for _, c := range input.Components {
		components = append(components, domain.ModuleComponent{
			Kind:          c.Kind,
			TeachingHours: c.TeachingHours,
		})
	}

	return domain.NewLocalModule{
		Name:                input.Name,
		Kind:                input.Kind,
		CourseType:          input.CourseType,
		Frequency:           input.Frequency,
		ContactHoursPerWeek: input.ContactHoursPerWeek,
		Credits:             input.Credits,
		Active:              input.Active,
		Components:          components,
	}, nil
}

// localTeacherSpec turns the input into what the service takes. Normalising is the service's.
func localTeacherSpec(input model.LocalTeacherInput) domain.NewLocalTeacher {
	return domain.NewLocalTeacher{
		Surname:              input.Surname,
		GivenName:            input.GivenName,
		Mail:                 input.Mail,
		IsLecturerOnContract: input.IsLecturerOnContract,
		Active:               input.Active,
	}
}
