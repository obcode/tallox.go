package domain

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// Two more refusals, both about the shape of what was asked rather than about permission.
var (
	// ErrProgrammeNotFound is a code that names no study programme.
	ErrProgrammeNotFound = errors.New("diesen Studiengang gibt es nicht")
	// ErrProgrammeSemesterInvalid is a cohort year outside what a degree has.
	ErrProgrammeSemesterInvalid = errors.New("das Fachsemester muss zwischen 1 und 12 liegen")
	// ErrQuotaInvalid is a quota no capacity calculation produces.
	ErrQuotaInvalid = errors.New("das Kontingent muss zwischen 0 und 10000 SWS liegen")
	// ErrStudyYearOutOfRange is a study year too far from now to plan.
	ErrStudyYearOutOfRange = errors.New("dieses Studienjahr liegt zu weit entfernt")
	// ErrNoteTooLong is a note past what a sentence beside a row can be.
	ErrNoteTooLong = errors.New("die Notiz darf höchstens 2000 Zeichen lang sein")
	// ErrDuplicateEntry is the same module, or the same cohort of one, twice in one plan.
	ErrDuplicateEntry = errors.New("jedes Modul und jeder Zug darf nur einmal vorkommen")
	// ErrTooManyTracks is more cohorts than the alphabet has letters.
	ErrTooManyTracks = errors.New("so viele Züge kann ein Modul nicht haben")
	// ErrTooManyGroups is more parallel groups than anybody runs.
	ErrTooManyGroups = errors.New("so viele Gruppen kann ein Zug nicht haben")
	// ErrPhaseClosed is the phase refusing a write.
	//
	// The sentence a person reads is policy.PhaseClosedReason — the refusal is produced by the
	// table there, so the wording belongs there too, next to the decision it explains. This one
	// is what the sentinel says when something prints it.
	ErrPhaseClosed = errors.New("die Phase lässt diese Änderung nicht zu")
)

// trackPattern is the same shape the database enforces in course_instance_track_is_a_label.
//
// Both, deliberately, and for the reason the semester code gives one file over: here so that the
// caller gets a sentence they can act on, and in the database so that a future import or admin
// command cannot write something no interface would accept.
var trackPattern = regexp.MustCompile(`^[A-Z0-9]{0,3}$`)

// DemandService is the demand planning: declare what a study programme needs, split it into
// parallel cohorts, and say what each of them is made of.
//
// # What it is allowed to decide
//
// Nothing about who may do it. Every write here asks policy.MayWriteDemand, which intersects
// the phase table with the programme scope, and the two halves of that are maintained where
// they are decided rather than here. What this service owns is the shape of a request — a
// parallel cohort is a short label, hours are a small positive number, an instance holds a
// bounded number of parts — and the order in which the pieces are read.
//
// # Why the phase is read from the instance
//
// Every write path reads the row it is about before deciding, and the row carries the phase of
// its semester. That is one round trip that answers both halves of the rule at once, and it
// removes the case where a caller names a semester and an instance that are not the same one.
type DemandService struct {
	store     DemandStore
	catalogue CatalogueReader
	semesters *SemesterService
}

// NewDemandService wires the service.
func NewDemandService(store DemandStore, catalogue CatalogueReader, semesters *SemesterService) *DemandService {
	return &DemandService{store: store, catalogue: catalogue, semesters: semesters}
}

// Instances lists the demand of a semester.
//
// Readable by anybody with an account and no particular role, like the catalogue and the
// semester list. The demand is not confidential — it is what the wish phase is about, and a
// lecturer who cannot see which instances exist has nothing to register interest in. What is
// scoped is writing it.
func (s *DemandService) Instances(ctx context.Context, actor principal.Actor,
	filter DemandFilter,
) ([]CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	semester, err := s.semesters.ByCode(ctx, actor, filter.SemesterCode)
	if err != nil {
		return nil, err
	}
	filter.SemesterCode = semester.Code
	filter.Programme = normaliseProgrammeCode(filter.Programme)
	filter.Reach = policy.DemandReadScope(actor)

	return s.store.CourseInstances(ctx, filter)
}

// TeachingLoad is the semester's teaching, attributed to the programme whose instances hold it.
//
// Readable by everybody who may read the demand, through both doors: it is a sum over rows that
// are not confidential, and an evaluation script is exactly who it is for. A semester nobody has
// touched answers with every planned programme at zero rather than with a refusal, the way its
// demand answers with an empty list. The exception is ContractLecturerHours, a sum over
// assignments, which follows the assignment rule and is nil where that rule does not reach.
func (s *DemandService) TeachingLoad(ctx context.Context, actor principal.Actor,
	semesterCode string,
) ([]TeachingLoad, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	semester, err := s.semesters.ByCode(ctx, actor, semesterCode)
	if err != nil {
		return nil, err
	}
	loads, err := s.store.TeachingLoad(ctx, semester.Code)
	if err != nil {
		return nil, err
	}
	loads = withinReach(actor, loads, func(l TeachingLoad) uuid.UUID { return l.Programme.ID })

	// The quota of the study year the semester belongs to. A code that came through ByCode is
	// well-formed, so the second result cannot be false here.
	year, _ := StudyYear(semester.Code)
	quotas, err := s.quotasByProgramme(ctx, year)
	if err != nil {
		return nil, err
	}

	// A summer is read against what the winter before it left, so it needs that winter.
	var winter map[uuid.UUID]float64
	if strings.HasSuffix(semester.Code, string(TermSummer)) {
		winterLoads, err := s.store.TeachingLoad(ctx, SemesterCode(year, TermWinter))
		if err != nil {
			return nil, err
		}
		winter = hoursByProgramme(winterLoads)
	}

	// The one figure here that sums assignments. It follows their rule, not the demand's: filtered
	// in SQL, and shown for a programme only when the caller may read all of that programme's
	// assignments — a partial sum would move whenever somebody else's part is filled.
	reach := policy.AssignmentVisibility(actor, semester.State())
	contract, err := s.store.ContractLecturerHours(ctx, semester.Code, reach)
	if err != nil {
		return nil, err
	}

	for i := range loads {
		id := loads[i].Programme.ID
		if reach.CoversProgramme(id) {
			hours := contract[id]
			loads[i].ContractLecturerHours = &hours
		}
		if hours, ok := quotas[id]; ok {
			loads[i].YearlyQuota = &hours
		}
		if winter != nil {
			spent := winter[id]
			loads[i].SpentInWinter = &spent
		}
	}
	return loads, nil
}

// StudyYearLoad is a study year's teaching by paying programme, winter and summer side by side
// against the year's quota.
//
// Readable like the teaching load it is made of. Every programme that appears in either semester
// is listed, in the order of its code.
func (s *DemandService) StudyYearLoad(ctx context.Context, actor principal.Actor,
	studyYear int,
) ([]StudyYearLoad, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	if err := s.plannableYear(studyYear); err != nil {
		return nil, err
	}

	winter, err := s.store.TeachingLoad(ctx, SemesterCode(studyYear, TermWinter))
	if err != nil {
		return nil, err
	}
	summer, err := s.store.TeachingLoad(ctx, SemesterCode(studyYear+1, TermSummer))
	if err != nil {
		return nil, err
	}
	quotas, err := s.quotasByProgramme(ctx, studyYear)
	if err != nil {
		return nil, err
	}

	byID := map[uuid.UUID]*StudyYearLoad{}
	entry := func(p Programme) *StudyYearLoad {
		if e, ok := byID[p.ID]; ok {
			return e
		}
		e := &StudyYearLoad{Programme: p, StudyYear: studyYear}
		if hours, ok := quotas[p.ID]; ok {
			e.YearlyQuota = &hours
		}
		byID[p.ID] = e
		return e
	}
	for _, l := range winter {
		e := entry(l.Programme)
		e.WinterHours = l.TeachingHours()
		e.PartsWithoutHours += l.PartsWithoutHours()
	}
	for _, l := range summer {
		e := entry(l.Programme)
		e.SummerHours = l.TeachingHours()
		e.PartsWithoutHours += l.PartsWithoutHours()
	}

	out := make([]StudyYearLoad, 0, len(byID))
	for _, e := range byID {
		out = append(out, *e)
	}
	out = withinReach(actor, out, func(l StudyYearLoad) uuid.UUID { return l.Programme.ID })
	sort.Slice(out, func(i, j int) bool { return out[i].Programme.Code < out[j].Programme.Code })
	return out, nil
}

// quotasByProgramme is a study year's quotas keyed by programme.
func (s *DemandService) quotasByProgramme(ctx context.Context, studyYear int) (map[uuid.UUID]float64, error) {
	quotas, err := s.store.ProgrammeQuotas(ctx, studyYear)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]float64, len(quotas))
	for _, q := range quotas {
		out[q.Programme.ID] = q.TeachingHours
	}
	return out, nil
}

// hoursByProgramme is a semester's teaching keyed by the programme that pays for it.
func hoursByProgramme(loads []TeachingLoad) map[uuid.UUID]float64 {
	out := make(map[uuid.UUID]float64, len(loads))
	for _, l := range loads {
		out[l.Programme.ID] = l.TeachingHours()
	}
	return out
}

// maxQuota bounds a quota at what no programme of this faculty comes near — a typo guard, like
// the bound on a part's hours, not a statement about capacity.
const maxQuota = 10000

// ProgrammeQuotas lists what the programmes may spend in a study year.
//
// Readable by everybody who may read the demand, through both doors: it is the line the teaching
// load is read against, and the load is readable the same way.
func (s *DemandService) ProgrammeQuotas(ctx context.Context, actor principal.Actor,
	studyYear int,
) ([]ProgrammeQuota, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	if err := s.plannableYear(studyYear); err != nil {
		return nil, err
	}
	quotas, err := s.store.ProgrammeQuotas(ctx, studyYear)
	if err != nil {
		return nil, err
	}
	return withinReach(actor, quotas, func(q ProgrammeQuota) uuid.UUID { return q.Programme.ID }), nil
}

// withinReach keeps the rows of the programmes the caller reads.
//
// In Go and not in the query, and that is honest here in a way it would not be for the wishes:
// each row *is* one programme's figure, keyed by it, so dropping a row is the same predicate a
// WHERE clause on the key would be — nothing is summed across the line it draws. The figures of
// the rows that stay are unchanged by the rows that go.
func withinReach[T any](actor principal.Actor, rows []T, programme func(T) uuid.UUID) []T {
	reach := policy.DemandReadScope(actor)
	if reach.All {
		return rows
	}
	out := make([]T, 0, len(rows))
	for _, r := range rows {
		if reach.Allows(programme(r)) {
			out = append(out, r)
		}
	}
	return out
}

// SetProgrammeQuota enters, corrects or — with nil — takes back a programme's quota for a study
// year. Returns the quota as it now stands, or nil when it was taken back.
func (s *DemandService) SetProgrammeQuota(ctx context.Context, actor principal.Actor,
	programme string, studyYear int, hours *float64,
) (*ProgrammeQuota, error) {
	if !policy.MaySetProgrammeQuota(actor) {
		return nil, ErrCatalogueForbidden
	}
	if err := s.plannableYear(studyYear); err != nil {
		return nil, err
	}
	code := normaliseProgrammeCode(programme)

	if hours == nil {
		found, err := s.catalogue.ProgrammeByCode(ctx, code)
		if err != nil {
			return nil, err
		}
		if found == nil {
			return nil, ErrProgrammeNotFound
		}
		return nil, s.store.ClearProgrammeQuota(ctx, code, studyYear)
	}

	if *hours < 0 || *hours > maxQuota {
		return nil, ErrQuotaInvalid
	}
	quota, err := s.store.SetProgrammeQuota(ctx, code, studyYear, *hours, actor.ID)
	if err != nil {
		return nil, err
	}
	if quota == nil {
		return nil, ErrProgrammeNotFound
	}
	return quota, nil
}

// plannableYear holds a study year to the reach of a plan: its winter must be a semester one
// may plan. The same bound for the same reason — a mistyped year in a script would otherwise
// record a figure for a year nobody will ever look at.
func (s *DemandService) plannableYear(studyYear int) error {
	if !IsPlannable(s.semesters.now(), SemesterCode(studyYear, TermWinter)) {
		return ErrStudyYearOutOfRange
	}
	return nil
}

// Instance returns one instance, or (nil, nil).
func (s *DemandService) Instance(ctx context.Context, actor principal.Actor, id uuid.UUID) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	instance, err := s.store.CourseInstanceByID(ctx, id)
	if err != nil || instance == nil {
		return instance, err
	}
	// One row in hand, so the guard form: an instance outside the caller's reach is not there.
	if !policy.DemandReadScope(actor).Allows(instance.Programme.ID) {
		return nil, nil
	}
	return instance, nil
}

// DeclareInstance is a demand about to be declared, as the interface states it.
//
// The semester and the programme arrive as the names they have in the faculty rather than as
// ids: those are what a URL, a script and a conversation carry.
type DeclareInstance struct {
	SemesterCode string
	Programme    string
	ModuleID     uuid.UUID
	// Track is the parallel cohort, empty for a module that runs once — which is the ordinary
	// case and therefore the default.
	Track string
	// ProgrammeSemester is the cohort year, or nil to take what the programme's regulations say.
	ProgrammeSemester *int
	// Note is the sentence beside the row, empty for none.
	Note string
}

// Declare records that a study programme needs this module in this semester, for this cohort.
//
// This is the mutation the whole area exists for, and it is where a semester row comes into
// existence for the third time in the system: nobody creates a semester, but declaring a demand
// for one is a decision about it, and the row is the record of that decision.
func (s *DemandService) Declare(ctx context.Context, actor principal.Actor, spec DeclareInstance) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	programme, err := s.programme(ctx, spec.Programme)
	if err != nil {
		return nil, err
	}

	// ByCode rather than a bare lookup: it validates the code, refuses one too far from now to
	// plan, and answers for a semester nobody has touched — which is the ordinary state of the
	// semester somebody is about to declare the first demand for.
	semester, err := s.semesters.ByCode(ctx, actor, spec.SemesterCode)
	if err != nil {
		return nil, err
	}

	if err := s.mayWrite(actor, programme.ID, semester.Phase); err != nil {
		return nil, err
	}

	track, err := normaliseTrack(spec.Track)
	if err != nil {
		return nil, err
	}
	if err := validProgrammeSemester(spec.ProgrammeSemester); err != nil {
		return nil, err
	}
	note, err := normaliseNote(spec.Note)
	if err != nil {
		return nil, err
	}

	recorded, err := s.semesters.ensure(ctx, semester.Code)
	if err != nil {
		return nil, err
	}

	return s.store.CreateCourseInstance(ctx, NewCourseInstance{
		SemesterID:        recorded.ID,
		ModuleID:          spec.ModuleID,
		ProgrammeID:       programme.ID,
		Track:             track,
		ProgrammeSemester: spec.ProgrammeSemester,
		Note:              note,
		CreatedBy:         actor.ID,
	})
}

// Duplicate copies an instance to a second parallel cohort.
//
// sourceTrack renames the original, and it is the whole reason this is one operation rather than
// two: a single cohort becoming two is one decision, and doing it in two steps leaves a moment
// in which the pair does not look like a pair.
func (s *DemandService) Duplicate(ctx context.Context, actor principal.Actor, id uuid.UUID,
	track, sourceTrack string,
) (*CourseInstance, error) {
	instance, err := s.writable(ctx, actor, id)
	if err != nil {
		return nil, err
	}

	newTrack, err := normaliseTrack(track)
	if err != nil {
		return nil, err
	}
	renamed, err := normaliseTrack(sourceTrack)
	if err != nil {
		return nil, err
	}
	if newTrack == "" {
		// The second cohort of a module is what makes a cohort letter mean anything. Without
		// one the copy would collide with its own source on the identity, and the message for
		// that ("already declared") would describe the symptom rather than the mistake.
		return nil, ErrTrackInvalid
	}

	return s.store.DuplicateCourseInstance(ctx, instance.ID, newTrack, renamed, actor.ID)
}

// Change writes the two editable things about an instance: its cohort and its cohort year.
func (s *DemandService) Change(ctx context.Context, actor principal.Actor, id uuid.UUID,
	track string, programmeSemester *int,
) (*CourseInstance, error) {
	instance, err := s.writable(ctx, actor, id)
	if err != nil {
		return nil, err
	}

	newTrack, err := normaliseTrack(track)
	if err != nil {
		return nil, err
	}
	if err := validProgrammeSemester(programmeSemester); err != nil {
		return nil, err
	}

	return s.store.UpdateCourseInstance(ctx, instance.ID, newTrack, programmeSemester)
}

// SetFormat writes how a cohort is taught: in a block or across the semester, and whether in
// English. englishOverride nil returns the language to what the catalogue says.
//
// Judged by the assignment's rule rather than the demand's (policy.MayWriteInstanceFormat), and
// refused with the assignment's sentinels, because that is the screen it is set on and the person
// who asked for it is a subject group lead.
func (s *DemandService) SetFormat(ctx context.Context, actor principal.Actor, id uuid.UUID,
	delivery Delivery, englishOverride *bool,
) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	if _, ok := ParseDelivery(string(delivery)); !ok {
		return nil, ErrDeliveryInvalid
	}

	instance, err := s.formatWritable(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	// Only a change to English is refused. A cohort that already runs in English keeps its value
	// when somebody saves its delivery, so a decision taken before the rule existed is not turned
	// into a refusal of an unrelated edit.
	if englishOverride != nil && *englishOverride && !instance.TaughtInEnglish() &&
		!instance.Module.EnglishPossible() {
		return nil, ErrEnglishNotOffered
	}
	// A course in English runs in English: the listing comes off first. The store holds the same
	// condition in its statement for a listing that arrives after this read.
	if instance.CiE && !instance.TaughtInEnglishWith(englishOverride) {
		return nil, ErrCiENeedsEnglish
	}
	return s.store.SetCourseInstanceFormat(ctx, instance.ID, delivery, englishOverride)
}

// SetCiE writes whether a cohort is listed as a course in English (CiE).
//
// policy.MayWriteInstanceCiE: the format's rule, and whoever teaches a part of the cohort. Listing
// needs a module whose description names English; taking a cohort off the list never does.
//
// A course in English runs in English (decided 2026-12-15), so listing a cohort that runs in
// German switches its language in the same statement. That is the one way a lecturer sets the
// language of a cohort — deliberately: English is what the module description allows anyway, and
// a listing that needed a lead to switch the language first would wait on somebody else.
func (s *DemandService) SetCiE(ctx context.Context, actor principal.Actor, id uuid.UUID, cie bool,
) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	instance, err := s.store.CourseInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrInstanceNotFound
	}

	teaches := false
	if actor.ID != uuid.Nil {
		if teaches, err = s.store.TeachesCourseInstance(ctx, instance.ID, actor.ID); err != nil {
			return nil, err
		}
	}
	subjectGroupID := uuid.Nil
	if instance.Module.SubjectGroup != nil {
		subjectGroupID = instance.Module.SubjectGroup.ID
	}
	if !policy.MayWriteInstanceCiE(actor, subjectGroupID, instance.Programme.ID,
		instance.SemesterPhase, teaches) {
		if !teaches && !policy.MayActInSubjectGroup(actor, subjectGroupID) &&
			!policy.MayPlanProgramme(actor, instance.Programme.ID) {
			return nil, ErrNotYourSubject
		}
		return nil, ErrAssignmentPhaseClosed
	}

	if cie && !instance.CiE && !instance.Module.EnglishPossible() {
		return nil, ErrEnglishNotOffered
	}
	return s.store.SetCourseInstanceCiE(ctx, instance.ID, cie)
}

// formatWritable reads the instance and decides policy.MayWriteInstanceFormat for it, refusing
// with the assignment's sentinels.
func (s *DemandService) formatWritable(ctx context.Context, actor principal.Actor, id uuid.UUID,
) (*CourseInstance, error) {
	instance, err := s.store.CourseInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrInstanceNotFound
	}

	subjectGroupID := uuid.Nil
	if instance.Module.SubjectGroup != nil {
		subjectGroupID = instance.Module.SubjectGroup.ID
	}
	if !policy.MayWriteInstanceFormat(actor, subjectGroupID, instance.Programme.ID,
		instance.SemesterPhase) {
		if !policy.MayActInSubjectGroup(actor, subjectGroupID) &&
			!policy.MayPlanProgramme(actor, instance.Programme.ID) {
			return nil, ErrNotYourSubject
		}
		return nil, ErrAssignmentPhaseClosed
	}
	return instance, nil
}

// SetTopic writes which seminar a cohort of an umbrella module is. An empty topic, or one of
// only spaces, takes it away.
//
// Judged by the union of the demand's and the assignment's rule (policy.MayWriteInstanceTopic):
// the programme lead names the seminars in advance so that colleagues can wish for one, and the
// subject group lead may correct the title when the cohort is staffed.
func (s *DemandService) SetTopic(ctx context.Context, actor principal.Actor, id uuid.UUID,
	topic string,
) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	normalised, err := normaliseTopic(topic)
	if err != nil {
		return nil, err
	}

	instance, err := s.store.CourseInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrInstanceNotFound
	}

	subjectGroupID := uuid.Nil
	if instance.Module.SubjectGroup != nil {
		subjectGroupID = instance.Module.SubjectGroup.ID
	}
	if !policy.MayWriteInstanceTopic(actor, subjectGroupID, instance.Programme.ID,
		instance.SemesterPhase) {
		if !policy.MayActInSubjectGroup(actor, subjectGroupID) &&
			!policy.MayPlanProgramme(actor, instance.Programme.ID) {
			return nil, ErrNotYourSubject
		}
		return nil, ErrAssignmentPhaseClosed
	}

	return s.store.SetCourseInstanceTopic(ctx, instance.ID, normalised)
}

// DividePart cuts a piece of the given hours off a part — the lecture of 4 given 2 and 2, by two
// people or by us and another faculty.
//
// Judged by the assignment's rule (policy.MayDivideInstancePart) and refused with its sentinels,
// like SetFormat: it is arranged where the instance is staffed, and it leaves the instance's hours
// as the programme lead planned them.
func (s *DemandService) DividePart(ctx context.Context, actor principal.Actor, partID uuid.UUID,
	hours float64,
) (*CourseInstance, error) {
	instance, err := s.dividablePart(ctx, actor, partID)
	if err != nil {
		return nil, err
	}
	if len(instance.Parts) >= MaxPartsPerInstance {
		return nil, ErrTooManyParts
	}
	if hours <= 0 || hours > 20 {
		return nil, ErrPartInvalid
	}
	return s.store.DivideInstancePart(ctx, partID, hours)
}

// RejoinPart puts a piece back into the part it was cut from.
func (s *DemandService) RejoinPart(ctx context.Context, actor principal.Actor, partID uuid.UUID,
) (*CourseInstance, error) {
	if _, err := s.dividablePart(ctx, actor, partID); err != nil {
		return nil, err
	}
	return s.store.RejoinInstancePart(ctx, partID)
}

// SetPartTaughtBy says which other faculty teaches a part, or with an empty name that we do.
//
// Trimmed here, for the reason normaliseNote gives: a field somebody cleared with a trailing space
// is a cleared field.
func (s *DemandService) SetPartTaughtBy(ctx context.Context, actor principal.Actor, partID uuid.UUID,
	faculty string,
) (*CourseInstance, error) {
	if _, err := s.dividablePart(ctx, actor, partID); err != nil {
		return nil, err
	}
	faculty = strings.TrimSpace(faculty)
	if utf8.RuneCountInString(faculty) > MaxTaughtByLength {
		return nil, ErrTaughtByTooLong
	}
	return s.store.SetInstancePartTaughtBy(ctx, partID, faculty)
}

// dividablePart reads the instance of a part and asks the assignment's rule about it.
func (s *DemandService) dividablePart(ctx context.Context, actor principal.Actor, partID uuid.UUID,
) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	instance, err := s.store.CourseInstanceByPartID(ctx, partID)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrPartNotFound
	}

	subjectGroupID := uuid.Nil
	if instance.Module.SubjectGroup != nil {
		subjectGroupID = instance.Module.SubjectGroup.ID
	}
	if !policy.MayDivideInstancePart(actor, subjectGroupID, instance.Programme.ID,
		instance.SemesterPhase) {
		if !policy.MayActInSubjectGroup(actor, subjectGroupID) &&
			!policy.MayPlanProgramme(actor, instance.Programme.ID) {
			return nil, ErrNotYourSubject
		}
		return nil, ErrAssignmentPhaseClosed
	}
	return instance, nil
}

// Withdraw removes an instance that is not needed after all.
func (s *DemandService) Withdraw(ctx context.Context, actor principal.Actor, id uuid.UUID) error {
	instance, err := s.writable(ctx, actor, id)
	if err != nil {
		return err
	}
	return s.store.DeleteCourseInstance(ctx, instance.ID)
}

// AddPart appends a part — the second laboratory group, the tutorial nobody planned for.
//
// How the multiplicity of a module's split is expressed: the split says a laboratory is two
// hours, and how many groups of it a cohort runs is a planning decision made here.
func (s *DemandService) AddPart(ctx context.Context, actor principal.Actor, instanceID uuid.UUID,
	kind InstancePartKind, hours *float64,
) (*CourseInstance, error) {
	instance, err := s.writable(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	if len(instance.Parts) >= MaxPartsPerInstance {
		return nil, ErrTooManyParts
	}
	if err := validPart(kind, hours); err != nil {
		return nil, err
	}
	return s.store.AddInstancePart(ctx, instance.ID, kind, hours)
}

// ChangePart writes a part's kind and hours.
func (s *DemandService) ChangePart(ctx context.Context, actor principal.Actor, partID uuid.UUID,
	kind InstancePartKind, hours *float64,
) (*CourseInstance, error) {
	if _, err := s.writablePart(ctx, actor, partID); err != nil {
		return nil, err
	}
	if err := validPart(kind, hours); err != nil {
		return nil, err
	}
	return s.store.UpdateInstancePart(ctx, partID, kind, hours)
}

// RemovePart removes one.
func (s *DemandService) RemovePart(ctx context.Context, actor principal.Actor, partID uuid.UUID) (*CourseInstance, error) {
	if _, err := s.writablePart(ctx, actor, partID); err != nil {
		return nil, err
	}
	return s.store.DeleteInstancePart(ctx, partID)
}

// SharePartAcrossTracks makes one part serve the sibling cohorts too: the lecture given once for
// IF3A and IF3B, whose hours count once.
//
// Deliberately not the default. A cohort holds its own teaching unless somebody says otherwise,
// because that is what usually happens and because the other way round — sharing by default,
// unshared on request — would make the faculty's hours look smaller than they are until somebody
// noticed.
func (s *DemandService) SharePartAcrossTracks(ctx context.Context, actor principal.Actor,
	partID uuid.UUID,
) (*CourseInstance, error) {
	if _, err := s.writablePart(ctx, actor, partID); err != nil {
		return nil, err
	}
	return s.store.ShareInstancePartAcrossTracks(ctx, partID)
}

// SplitPartAcrossTracks undoes that, and every cohort holds its own again.
func (s *DemandService) SplitPartAcrossTracks(ctx context.Context, actor principal.Actor,
	partID uuid.UUID,
) (*CourseInstance, error) {
	if _, err := s.writablePart(ctx, actor, partID); err != nil {
		return nil, err
	}
	return s.store.SplitInstancePartAcrossTracks(ctx, partID)
}

// Coverage: one programme's demand met by another programme's event.
//
// THE HANDSHAKE, AND WHY IT IS ONE
//
// Three methods, and between them they are the reason this is not a single column somebody sets.
// The permission model of the whole demand hangs off course_instance.programme_id — a lead writes
// their own programme and nobody else's. A one-sided link would be a lead writing a fact into a
// programme they do not lead: "your event now also serves my students" is a claim on somebody
// else's teaching, and the person who has to hold it never said yes.
//
// So each half is an ordinary demand write against the caller's own programme:
//
//	RequestCoverage  writable(guest)  — my demand is met elsewhere
//	AcceptCoverage   writable(host)   — yes, I hold it for them too
//	ReleaseCoverage  either           — it is over
//
// No new policy function, and no new cell in the write matrix. Two people who each may write one
// programme can between them express something neither could write alone, and nobody needs a role
// that reaches both — which matters, because the role that reaches every programme is the dean's
// office and the faculty does not want its leads to have it.

// RequestCoverage asks that this instance's demand be met by another programme's event.
//
// The permission is about the *guest* and nothing else. What the caller writes is a statement
// about their own declaration, and the instance they point at is not changed by it — not its
// parts, not its assignments, not what it costs. Which is why the caller may point at an instance
// they have no permission over at all, and why the schema rather than this method decides whether
// that instance is a legitimate target.
//
// allTracks asks for a pool — every cohort of the host's programme — and changes nothing about
// the permission: it is still a statement about the guest's own declaration, answered by the same
// one agreement of the holding programme's lead.
func (s *DemandService) RequestCoverage(ctx context.Context, actor principal.Actor,
	guestID, hostID uuid.UUID, allTracks bool,
) (*CourseInstance, error) {
	if _, err := s.writable(ctx, actor, guestID); err != nil {
		return nil, err
	}
	return s.store.RequestInstanceCoverage(ctx, guestID, hostID, actor.ID, allTracks)
}

// AcceptCoverage agrees to hold this event for the asking programme as well.
//
// The permission is about the *host*: the asking instance is read to find out which programme is
// being asked, and that is the programme the caller must be able to write. Deliberately not the
// guest's — a lead who could agree on the strength of leading the programme that asked would be a
// one-sided handshake with an extra step.
//
// Reading the guest first needs no permission of its own: the demand is readable by anybody with
// an account, and what comes back here is which programme was asked, which is not a secret.
func (s *DemandService) AcceptCoverage(ctx context.Context, actor principal.Actor,
	guestID uuid.UUID,
) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	guest, err := s.store.CourseInstanceByID(ctx, guestID)
	if err != nil {
		return nil, err
	}
	if guest == nil {
		return nil, ErrInstanceNotFound
	}
	if guest.CoveredBy == nil {
		return nil, ErrCoverageNotRequested
	}

	host, err := s.store.CourseInstanceByID(ctx, guest.CoveredBy.Instance.ID)
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, ErrInstanceNotFound
	}
	if err := s.mayWrite(actor, host.Programme.ID, host.SemesterPhase); err != nil {
		return nil, err
	}

	return s.store.AcceptInstanceCoverage(ctx, guestID, actor.ID)
}

// ReleaseCoverage ends it: a request withdrawn, a request declined, or an agreement revised.
//
// Either lead may. The asking one because it is their demand; the holding one because it is their
// teaching, and a programme that cannot walk away from an agreement could only correct it by
// asking somebody else to.
//
// One method for all three cases because they are one state — the demand is simply not covered.
// Three would be three places to get the permission wrong, and the difference between "declined"
// and "withdrawn" is a fact about the past that the two timestamps already record.
func (s *DemandService) ReleaseCoverage(ctx context.Context, actor principal.Actor,
	guestID uuid.UUID,
) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	guest, err := s.store.CourseInstanceByID(ctx, guestID)
	if err != nil {
		return nil, err
	}
	if guest == nil {
		return nil, ErrInstanceNotFound
	}
	if guest.CoveredBy == nil {
		return nil, ErrCoverageNotRequested
	}

	guestErr := s.mayWrite(actor, guest.Programme.ID, guest.SemesterPhase)
	if guestErr == nil {
		return s.store.ReleaseInstanceCoverage(ctx, guestID)
	}

	host, err := s.store.CourseInstanceByID(ctx, guest.CoveredBy.Instance.ID)
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, ErrInstanceNotFound
	}
	if err := s.mayWrite(actor, host.Programme.ID, host.SemesterPhase); err != nil {
		// Neither side. The refusal reported is the asking programme's, because that is the
		// instance the caller named: telling somebody they may not write the *other* programme
		// would answer a question they did not ask.
		return nil, guestErr
	}

	return s.store.ReleaseInstanceCoverage(ctx, guestID)
}

// CoverageCandidates lists the instances that could cover this one.
//
// A read, and scoped like every other demand read — anybody with an account may see which
// instances exist. The list is the schema's four conditions, so a picker built from it offers
// exactly what a request would be allowed to name.
func (s *DemandService) CoverageCandidates(ctx context.Context, actor principal.Actor,
	guestID uuid.UUID,
) ([]CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}
	return s.store.HostCandidates(ctx, guestID)
}

// CopyFrom declares in one semester what the same programme declared in another.
//
// The permission is about the target semester and nothing else: what is being written is next
// year's demand, and reading last year's is something anybody with an account may do anyway.
//
// The report is returned even when nothing happened. A copy into a semester that already holds
// the same instances writes nothing, and "nothing happened" is indistinguishable from "it
// failed" to the person who pressed the button.
func (s *DemandService) CopyFrom(ctx context.Context, actor principal.Actor,
	fromCode, toCode, programmeCode string,
) (CopyReport, error) {
	if err := mayRead(actor); err != nil {
		return CopyReport{}, err
	}

	programme, err := s.programme(ctx, programmeCode)
	if err != nil {
		return CopyReport{}, err
	}

	from, err := s.semesters.ByCode(ctx, actor, fromCode)
	if err != nil {
		return CopyReport{}, err
	}
	to, err := s.semesters.ByCode(ctx, actor, toCode)
	if err != nil {
		return CopyReport{}, err
	}
	if from.Code == to.Code {
		return CopyReport{}, ErrSameSemester
	}

	if err := s.mayWrite(actor, programme.ID, to.Phase); err != nil {
		return CopyReport{}, err
	}

	report := CopyReport{From: from.Code, To: to.Code, Programme: *programme}

	// A source nobody has recorded anything about holds no demand, so there is nothing to copy
	// and no row to create for it. The target gets its row either way, because copying into it
	// is a decision about it even when the copy turns out to be empty.
	recordedTo, err := s.semesters.ensure(ctx, to.Code)
	if err != nil {
		return report, err
	}
	if from.Recorded() {
		counts, err := s.store.CopyDemand(ctx, from, recordedTo, programme.ID, actor.ID)
		if err != nil {
			return report, err
		}
		report.Counts = counts
	}

	instances, err := s.store.CourseInstances(ctx, DemandFilter{
		SemesterCode: to.Code,
		Programme:    programme.Code,
		// The answer to a write the caller was allowed to make: the programme's whole demand.
		Reach: policy.ProgrammeScope{All: true},
	})
	if err != nil {
		return report, err
	}
	report.Instances = instances
	return report, nil
}

// PlanDemand writes a whole screen of demand at once: which modules are offered, in how many
// cohorts, with how many groups in each.
//
// # What it is for
//
// The faculty plans a semester as a table, and this is that table as one act. Everything the
// interface can do row by row it can also do here, which is what makes "tick fifteen modules and
// save" a single reconcilable statement instead of fifteen mutations that can half-succeed.
//
// # What it may touch
//
// Only the modules named in entries. A module the caller says nothing about is not planned, not
// unplanned, not touched — because the screen this comes from has filters on it, and a save must
// never withdraw what the person could not see.
//
// # dryRun
//
// Returns the same report without writing anything. The interface asks for one before a save
// that would withdraw something, so that a tick taken away by accident is a sentence to read
// rather than a row that is gone. A dry run also records nothing about the semester: the row that
// says a decision was taken about it comes into being with the decision, not with the preview.
func (s *DemandService) PlanDemand(ctx context.Context, actor principal.Actor,
	semesterCode, programmeCode string, entries []DemandEntry, dryRun bool,
) (DemandPlan, error) {
	if err := mayRead(actor); err != nil {
		return DemandPlan{}, err
	}

	programme, err := s.programme(ctx, programmeCode)
	if err != nil {
		return DemandPlan{}, err
	}

	semester, err := s.semesters.ByCode(ctx, actor, semesterCode)
	if err != nil {
		return DemandPlan{}, err
	}

	if err := s.mayWrite(actor, programme.ID, semester.Phase); err != nil {
		return DemandPlan{}, err
	}

	entries, err = normaliseEntries(entries)
	if err != nil {
		return DemandPlan{}, err
	}

	// The semester row is the store's business, and deliberately so: it has to come into
	// existence inside the same transaction the plan is written in, so that a dry run — which
	// rolls that transaction back — leaves no trace of a semester nobody decided anything about.
	// Doing it here instead meant a preview either created the row it must not create, or handed
	// the store an id that referenced nothing.
	plan, err := s.store.PlanDemand(ctx, semester.Code, programme.ID, entries, actor.ID, dryRun)
	if err != nil {
		return plan, err
	}

	instances, err := s.store.CourseInstances(ctx, DemandFilter{
		SemesterCode: semester.Code,
		Programme:    programme.Code,
		// The answer to a write the caller was allowed to make: the programme's whole demand.
		Reach: policy.ProgrammeScope{All: true},
	})
	if err != nil {
		return plan, err
	}
	plan.Instances = instances
	for _, instance := range instances {
		plan.TeachingHours += instance.TeachingHours()
	}
	return plan, nil
}

// normaliseEntries checks the shape of a plan and puts its cohort letters in the form the schema
// holds.
//
// Everything here is about the request rather than about permission, and every refusal is one a
// person could hit by holding a key down on a stepper. The rules that matter — who may write,
// whether the module can be planned at all — are asked elsewhere and by the database.
func normaliseEntries(entries []DemandEntry) ([]DemandEntry, error) {
	out := make([]DemandEntry, 0, len(entries))
	seenModule := make(map[uuid.UUID]bool, len(entries))

	for _, entry := range entries {
		if seenModule[entry.ModuleID] {
			return nil, ErrDuplicateEntry
		}
		seenModule[entry.ModuleID] = true

		if len(entry.Tracks) > MaxTracksPerModule {
			return nil, ErrTooManyTracks
		}
		if err := validProgrammeSemester(entry.ProgrammeSemester); err != nil {
			return nil, err
		}
		if entry.Note != nil {
			note, err := normaliseNote(*entry.Note)
			if err != nil {
				return nil, err
			}
			entry.Note = &note
		}

		seenTrack := make(map[string]bool, len(entry.Tracks))
		tracks := make([]DemandTrack, 0, len(entry.Tracks))
		for _, t := range entry.Tracks {
			track, err := normaliseTrack(t.Track)
			if err != nil {
				return nil, err
			}
			if seenTrack[track] {
				return nil, ErrDuplicateEntry
			}
			seenTrack[track] = true

			if t.Groups < 0 || t.Groups > MaxGroupsPerTrack {
				return nil, ErrTooManyGroups
			}
			tracks = append(tracks, DemandTrack{Track: track, Groups: t.Groups})
		}

		entry.Tracks = tracks
		out = append(out, entry)
	}
	return out, nil
}

// writable reads the instance a write is about and decides whether this actor may write it.
//
// One read, both halves: the row names its programme and carries its semester's phase.
func (s *DemandService) writable(ctx context.Context, actor principal.Actor, id uuid.UUID) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	instance, err := s.store.CourseInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrInstanceNotFound
	}
	if err := s.mayWrite(actor, instance.Programme.ID, instance.SemesterPhase); err != nil {
		return nil, err
	}
	return instance, nil
}

// writablePart is the same for an operation named by one of an instance's parts.
func (s *DemandService) writablePart(ctx context.Context, actor principal.Actor, partID uuid.UUID) (*CourseInstance, error) {
	if err := mayRead(actor); err != nil {
		return nil, err
	}

	instance, err := s.store.CourseInstanceByPartID(ctx, partID)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrPartNotFound
	}
	if err := s.mayWrite(actor, instance.Programme.ID, instance.SemesterPhase); err != nil {
		return nil, err
	}
	return instance, nil
}

// mayWrite asks the policy and picks which refusal to report.
//
// Two sentinels rather than one, because the repairs differ and the interface has to be able to
// say which: a phase that is closed is moved by the dean's office, a programme somebody does not
// lead is not.
func (s *DemandService) mayWrite(actor principal.Actor, programmeID uuid.UUID, phase policy.Phase) error {
	if policy.MayWriteDemand(actor, programmeID, phase) {
		return nil
	}
	if !policy.MayPlanProgramme(actor, programmeID) {
		return ErrNotYourProgramme
	}
	return ErrPhaseClosed
}

// programme resolves the study programme a write names.
//
// Only the writes go through here — reading the demand of any programme is an ordinary question,
// including one that has run out, because that is the record of what the faculty did.
//
// A programme this faculty does not plan is refused, and that is a statement about the thing
// rather than about the person: `NOT_OURS` is somebody else's programme, `DISCONTINUED` is one
// of ours that has run out, and in neither case is the repair a role. Which is why it is not
// ErrNotYourProgramme — that sentence would send somebody asking for a grant that would not help.
func (s *DemandService) programme(ctx context.Context, code string) (*Programme, error) {
	programme, err := s.catalogue.ProgrammeByCode(ctx, normaliseProgrammeCode(code))
	if err != nil {
		return nil, err
	}
	if programme == nil {
		return nil, ErrProgrammeNotFound
	}
	if !programme.PlanningStatus.Planned() {
		return nil, ErrProgrammeNotPlanned
	}
	return programme, nil
}

// normaliseTrack accepts what somebody types for a parallel cohort and stores what the schema
// holds: `a` and `A` are the same cohort to a person, and refusing the first would be pedantry.
func normaliseTrack(track string) (string, error) {
	track = strings.ToUpper(strings.TrimSpace(track))
	if !trackPattern.MatchString(track) {
		return "", ErrTrackInvalid
	}
	return track, nil
}

func validProgrammeSemester(n *int) error {
	if n == nil {
		return nil
	}
	if *n < 1 || *n > 12 {
		return ErrProgrammeSemesterInvalid
	}
	return nil
}

// MaxNoteLength bounds the note beside a row. The database CHECK says the same number; this is
// the one a person is told.
const MaxNoteLength = 2000

// normaliseNote trims the note and refuses one that would not fit the column.
//
// Trimmed here rather than left to the caller, because the interface sends whatever is in the
// field, and a field somebody cleared with a trailing space is a cleared field.
func normaliseNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxNoteLength {
		return "", ErrNoteTooLong
	}
	return note, nil
}

// MaxTopicLength bounds a topic. A heading, not a paragraph: the note is for the paragraph.
const MaxTopicLength = 120

// normaliseTopic trims a topic and turns the empty one into no topic, which is the only spelling
// course_instance_topic_is_a_heading admits. Counted in characters, like the note.
func normaliseTopic(topic string) (*string, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(topic) > MaxTopicLength {
		return nil, ErrTopicTooLong
	}
	return &topic, nil
}

// validPart is the shape of a part, not its meaning.
//
// The hours may be absent — an instance can be declared before the detail is settled, which is
// what a demand deadline that comes before the detail requires. What they may not be is zero or
// negative: a part that credits nobody with anything is a statement nobody meant to make, and
// the database says the same thing in instance_part_hours_are_plausible.
func validPart(kind InstancePartKind, hours *float64) error {
	if _, ok := ParseInstancePartKind(string(kind)); !ok {
		return ErrPartInvalid
	}
	if hours != nil && (*hours <= 0 || *hours > 20) {
		return ErrPartInvalid
	}
	return nil
}
