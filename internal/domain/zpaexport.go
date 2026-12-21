package domain

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// The semester's plan as the ZPA's timetabling takes it over (zpaExport).
//
// Asked for on 2026-12-02 and first produced by a script in the private operations repository;
// moved here on 2026-12-10 once the ZPA wanted to fetch it itself, with a service account. The
// format is the script's, unchanged — `tallox-zpa-export`, version 1 — because the ZPA's import
// already reads it from an uploaded file, and the document this field returns is that file.
// Additions since: `zpaId` at the assignment; `isLecturerOnContract` and `enteredBy` at the
// assignment (2026-12-17), so that the ZPA can tell lecturers on contract apart and knows whom to
// ask about somebody entered by hand; `createdBy` at the assignment (2026-12-21), the same value as
// `enteredBy` under the name the ZPA's reader expects.
//
// Nothing here decides what may be seen. Every row comes from the services the GraphQL fields
// use, under the caller's own actor: an assignment appears when `assignments` would show it to
// the caller, a confirmation only for a caller who may read confirmations (full reach). Through a
// service account — no roles, no full reach — that is what any account reads: the demand, and the
// assignments once the semester's are published. Wishes are never read.

// ZPAExportFormat and ZPAExportVersion name the document. A change that removes or renames a key
// is a new version; adding one is not.
const (
	ZPAExportFormat  = "tallox-zpa-export"
	ZPAExportVersion = 1
)

// ZPAExportSources are the services the export reads through. The services, not their stores, so
// that every rule they apply applies here too.
type ZPAExportSources struct {
	Semesters  *SemesterService
	Catalogue  *CatalogueService
	Demand     *DemandService
	Assignment *AssignmentService
	Marks      *PlanningMarkService
}

// ZPAExportServer is the build stamp the document names, so that the ZPA can say which server
// produced a file it has questions about.
type ZPAExportServer struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// ZPAExport is the document. Field order and names are the format; keep them as they are.
type ZPAExport struct {
	Format         string               `json:"format"`
	Version        int                  `json:"version"`
	Semester       string               `json:"semester"`
	ExportedAt     string               `json:"exportedAt"`
	Server         ZPAExportServer      `json:"server"`
	SemesterStatus ZPAExportStatus      `json:"semesterStatus"`
	Readiness      []ZPAExportReadiness `json:"readiness"`
	Instances      []ZPAExportInstance  `json:"instances"`
}

// ZPAExportStatus is where the semester stands.
type ZPAExportStatus struct {
	Phase                     policy.Phase `json:"phase"`
	AssignmentsPublishedAt    *time.Time   `json:"assignmentsPublishedAt"`
	AssignmentConfirmationDue *string      `json:"assignmentConfirmationDue"`
}

// ZPAExportReadiness says per study programme whether the ZPA may take it over: its lead has
// reported the review complete and the semester's assignments are published. An announcement, not
// a lock — everything stays editable until FINAL.
type ZPAExportReadiness struct {
	Programme         string     `json:"programme"`
	Title             string     `json:"title"`
	PlanningStatus    string     `json:"planningStatus"`
	ReviewCompletedAt *time.Time `json:"reviewCompletedAt"`
	Ready             bool       `json:"ready"`
}

// ZPAExportInstance is one cohort of one module in one programme.
type ZPAExportInstance struct {
	ID                string              `json:"id"`
	Semester          string              `json:"semester"`
	Programme         string              `json:"programme"`
	ProgrammeSemester *int                `json:"programmeSemester"`
	Track             string              `json:"track"`
	Module            ZPAExportModule     `json:"module"`
	Topic             *string             `json:"topic"`
	Delivery          Delivery            `json:"delivery"`
	TaughtInEnglish   bool                `json:"taughtInEnglish"`
	CiE               bool                `json:"cie"`
	Note              string              `json:"note"`
	TeachingHours     float64             `json:"teachingHours"`
	UpdatedAt         time.Time           `json:"updatedAt"`
	CoveredBy         *ZPAExportCoverage  `json:"coveredBy"`
	Attends           []ZPAExportAttended `json:"attends"`
	Parts             []ZPAExportPart     `json:"parts"`
}

// ZPAExportModule is the catalogue entry. zpaId is null for the faculty's own courses.
type ZPAExportModule struct {
	ID           string       `json:"id"`
	ZpaID        *string      `json:"zpaId"`
	Source       ModuleSource `json:"source"`
	Name         string       `json:"name"`
	Kind         ModuleKind   `json:"kind"`
	SubjectGroup *string      `json:"subjectGroup"`
}

// ZPAExportCoverage is another programme's instance holding this one's teaching.
type ZPAExportCoverage struct {
	InstanceID string     `json:"instanceId"`
	AcceptedAt *time.Time `json:"acceptedAt"`
}

// ZPAExportAttended is a part of a sibling cohort this one attends.
type ZPAExportAttended struct {
	PartID        string  `json:"partId"`
	FromTrack     string  `json:"fromTrack"`
	FromProgramme *string `json:"fromProgramme"`
}

// ZPAExportPart is one assignable unit. `position` orders the parts for display and means nothing
// else: not contiguous, not from zero. Read `kind`.
type ZPAExportPart struct {
	ID                   string               `json:"id"`
	Kind                 InstancePartKind     `json:"kind"`
	Position             int                  `json:"position"`
	TeachingHours        *float64             `json:"teachingHours"`
	SharedAcrossTracks   bool                 `json:"sharedAcrossTracks"`
	DividedFrom          *string              `json:"dividedFrom"`
	TaughtByOtherFaculty *string              `json:"taughtByOtherFaculty"`
	Assignment           *ZPAExportAssignment `json:"assignment"`
}

// ZPAExportAssignment is who holds a part.
type ZPAExportAssignment struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Mail      *string `json:"mail"`
	PersonID  *string `json:"personId"`
	TeacherID *string `json:"teacherId"`
	ZpaID     *string `json:"zpaId"`
	// IsLecturerOnContract is the teacher row's flag (for an account, found by the address); null
	// where Tallox has no teacher row for the person.
	IsLecturerOnContract *bool `json:"isLecturerOnContract"`
	// EnteredBy is the account that entered the person by hand, also after the ZPA has taken the
	// row over; null for somebody the ZPA import brought in.
	EnteredBy *ZPAExportEnteredBy `json:"enteredBy"`
	// CreatedBy carries the same value as EnteredBy under the name the ZPA reads (after the
	// teacher row's created_by column). Both stay in version 1: dropping enteredBy would be a
	// rename, and a rename is a new version.
	CreatedBy    *ZPAExportEnteredBy    `json:"createdBy"`
	Note         string                 `json:"note"`
	CreatedAt    time.Time              `json:"createdAt"`
	UpdatedAt    time.Time              `json:"updatedAt"`
	Confirmation *ZPAExportConfirmation `json:"confirmation"`
}

// ZPAExportEnteredBy is whom the ZPA asks about a person entered by hand.
type ZPAExportEnteredBy struct {
	Name string `json:"name"`
	Mail string `json:"mail"`
}

// ZPAExportConfirmation is the person's "passt so", for a caller who may read it.
type ZPAExportConfirmation struct {
	State       AssignmentConfirmationState `json:"state"`
	ConfirmedAt *time.Time                  `json:"confirmedAt"`
}

// Export builds the document for one semester under the actor's own visibility.
func (src ZPAExportSources) Export(ctx context.Context, actor principal.Actor, semesterCode string,
	server ZPAExportServer, now time.Time) (ZPAExport, error) {
	semester, err := src.Semesters.ByCode(ctx, actor, semesterCode)
	if err != nil {
		return ZPAExport{}, err
	}
	code := semester.Code

	programmes, err := src.Catalogue.Programmes(ctx, actor, true)
	if err != nil {
		return ZPAExport{}, fmt.Errorf("cannot read the programmes: %w", err)
	}
	reviews, err := src.Marks.ReviewCompletions(ctx, actor, code)
	if err != nil {
		return ZPAExport{}, fmt.Errorf("cannot read the review completions: %w", err)
	}
	instances, err := src.Demand.Instances(ctx, actor, DemandFilter{SemesterCode: code})
	if err != nil {
		return ZPAExport{}, fmt.Errorf("cannot read the demand: %w", err)
	}
	assignments, err := src.Assignment.List(ctx, actor, AssignmentQuery{SemesterCode: code})
	if err != nil {
		return ZPAExport{}, fmt.Errorf("cannot read the assignments: %w", err)
	}
	// Confirmations are @fullReach as a field; asked only where the field would answer, so that a
	// service account's export never depends on what the service would make of a caller it was
	// not written for.
	var confirmations []AssignmentConfirmation
	if policy.MayActWithFullReach(actor) {
		if confirmations, err = src.Assignment.Confirmations(ctx, actor, code); err != nil {
			return ZPAExport{}, fmt.Errorf("cannot read the confirmations: %w", err)
		}
	}
	// The examination office's ids of the people who teach, whether they teach on a contract,
	// and who entered them by hand. Retired teachers are not listed; an assignment to one goes out
	// with its mail address alone.
	teachers, err := src.Catalogue.Teachers(ctx, actor, TeacherFilter{IncludeInactive: true})
	if err != nil {
		return ZPAExport{}, fmt.Errorf("cannot read the teachers: %w", err)
	}

	return buildZPAExport(zpaExportInput{
		semester:      semester,
		programmes:    programmes,
		reviews:       reviews,
		instances:     instances,
		assignments:   assignments,
		confirmations: confirmations,
		teachers:      teachers,
		server:        server,
		now:           now,
	}), nil
}

// ExportJSON is Export, encoded: the bytes an uploaded file would contain, without the indentation.
func (src ZPAExportSources) ExportJSON(ctx context.Context, actor principal.Actor, semesterCode string,
	server ZPAExportServer, now time.Time) ([]byte, error) {
	doc, err := src.Export(ctx, actor, semesterCode, server, now)
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("cannot encode the export: %w", err)
	}
	return out, nil
}

type zpaExportInput struct {
	semester      Semester
	programmes    []Programme
	reviews       []ReviewCompletion
	instances     []CourseInstance
	assignments   []Assignment
	confirmations []AssignmentConfirmation
	teachers      []Teacher
	server        ZPAExportServer
	now           time.Time
}

// buildZPAExport is the transformation alone, so that the format can be tested without a
// database.
func buildZPAExport(in zpaExportInput) ZPAExport {
	var published *time.Time
	if !in.semester.AssignmentsPublishedAt.IsZero() {
		at := in.semester.AssignmentsPublishedAt
		published = &at
	}
	var due *string
	if !in.semester.AssignmentConfirmationDue.IsZero() {
		day := in.semester.AssignmentConfirmationDue.Format("2006-01-02")
		due = &day
	}

	catalogue := make(map[string]Programme, len(in.programmes))
	for _, p := range in.programmes {
		catalogue[p.Code] = p
	}
	reviewed := make(map[string]time.Time, len(in.reviews))
	for _, r := range in.reviews {
		reviewed[r.Programme.Code] = r.CompletedAt
	}
	byPart := make(map[uuid.UUID]Assignment, len(in.assignments))
	for _, a := range in.assignments {
		byPart[a.Part.ID] = a
	}
	confirmed := make(map[uuid.UUID]AssignmentConfirmation, len(in.confirmations))
	for _, c := range in.confirmations {
		confirmed[c.PersonID] = c
	}
	known := zpaExportTeachers{
		byID:   make(map[uuid.UUID]Teacher, len(in.teachers)),
		byMail: make(map[string]Teacher, len(in.teachers)),
	}
	for _, t := range in.teachers {
		known.byID[t.ID] = t
		if t.Mail != "" {
			known.byMail[strings.ToLower(t.Mail)] = t
		}
	}

	instances := slices.Clone(in.instances)
	slices.SortStableFunc(instances, func(a, b CourseInstance) int {
		return cmp.Or(
			cmp.Compare(a.Programme.Code, b.Programme.Code),
			cmp.Compare(intOrZero(a.ProgrammeSemester), intOrZero(b.ProgrammeSemester)),
			cmp.Compare(a.Module.Name, b.Module.Name),
			cmp.Compare(a.Track, b.Track),
		)
	})

	seen := map[string]bool{}
	out := ZPAExport{
		Format:     ZPAExportFormat,
		Version:    ZPAExportVersion,
		Semester:   in.semester.Code,
		ExportedAt: in.now.Format(time.RFC3339),
		Server:     in.server,
		SemesterStatus: ZPAExportStatus{
			Phase:                     in.semester.Phase,
			AssignmentsPublishedAt:    published,
			AssignmentConfirmationDue: due,
		},
		Readiness: []ZPAExportReadiness{},
		Instances: make([]ZPAExportInstance, 0, len(instances)),
	}

	for _, inst := range instances {
		seen[inst.Programme.Code] = true
		row := ZPAExportInstance{
			ID:                inst.ID.String(),
			Semester:          in.semester.Code,
			Programme:         inst.Programme.Code,
			ProgrammeSemester: inst.ProgrammeSemester,
			Track:             inst.Track,
			Module: ZPAExportModule{
				ID:     inst.Module.ID.String(),
				Source: inst.Module.Source,
				Name:   inst.Module.Name,
				Kind:   inst.Module.Kind,
			},
			Topic:           nonEmpty(inst.Topic),
			Delivery:        inst.Delivery,
			TaughtInEnglish: inst.TaughtInEnglish(),
			CiE:             inst.CiE,
			Note:            inst.Note,
			TeachingHours:   inst.TeachingHours(),
			UpdatedAt:       inst.UpdatedAt,
			Attends:         make([]ZPAExportAttended, 0, len(inst.BorrowedParts)),
			Parts:           make([]ZPAExportPart, 0, len(inst.Parts)),
		}
		if inst.Module.ZpaID != nil {
			id := strconv.FormatInt(*inst.Module.ZpaID, 10)
			row.Module.ZpaID = &id
		}
		if inst.Module.SubjectGroup != nil {
			row.Module.SubjectGroup = nonEmpty(inst.Module.SubjectGroup.Name)
		}
		if c := inst.CoveredBy; c != nil {
			row.CoveredBy = &ZPAExportCoverage{InstanceID: c.Instance.ID.String(), AcceptedAt: c.AcceptedAt}
		}
		for _, b := range inst.BorrowedParts {
			row.Attends = append(row.Attends, ZPAExportAttended{
				PartID: b.Part.ID.String(), FromTrack: b.FromTrack, FromProgramme: nonEmpty(b.FromProgramme),
			})
		}

		parts := slices.Clone(inst.Parts)
		slices.SortStableFunc(parts, func(a, b InstancePart) int { return cmp.Compare(a.Position, b.Position) })
		for _, p := range parts {
			part := ZPAExportPart{
				ID:                   p.ID.String(),
				Kind:                 p.Kind,
				Position:             p.Position,
				TeachingHours:        p.TeachingHours,
				SharedAcrossTracks:   p.SharedAcrossTracks,
				TaughtByOtherFaculty: nonEmpty(p.TaughtBy),
			}
			if p.DividedFrom != uuid.Nil {
				from := p.DividedFrom.String()
				part.DividedFrom = &from
			}
			if a, ok := byPart[p.ID]; ok {
				part.Assignment = zpaExportAssignment(a, confirmed, known)
			}
			row.Parts = append(row.Parts, part)
		}
		out.Instances = append(out.Instances, row)
	}

	codes := make([]string, 0, len(seen))
	for code := range seen {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	for _, code := range codes {
		p := catalogue[code]
		r := ZPAExportReadiness{Programme: code, Title: p.Title, PlanningStatus: string(p.PlanningStatus)}
		if at, ok := reviewed[code]; ok {
			r.ReviewCompletedAt = &at
			r.Ready = published != nil
		}
		out.Readiness = append(out.Readiness, r)
	}
	return out
}

// zpaExportTeachers finds the teacher row behind an assignee: by id for an assignment to a
// teacher, by the address for one to an account.
type zpaExportTeachers struct {
	byID   map[uuid.UUID]Teacher
	byMail map[string]Teacher
}

func (k zpaExportTeachers) of(who Assignee) (Teacher, bool) {
	if who.TeacherID != uuid.Nil {
		if t, ok := k.byID[who.TeacherID]; ok {
			return t, true
		}
	}
	if who.Mail != "" {
		t, ok := k.byMail[strings.ToLower(who.Mail)]
		return t, ok
	}
	return Teacher{}, false
}

func zpaExportAssignment(a Assignment, confirmed map[uuid.UUID]AssignmentConfirmation,
	known zpaExportTeachers) *ZPAExportAssignment {
	who := a.Assignee
	out := &ZPAExportAssignment{
		ID:        a.ID.String(),
		Name:      who.Name,
		Mail:      nonEmpty(who.Mail),
		Note:      a.Note,
		CreatedAt: a.CreatedAt,
		UpdatedAt: a.UpdatedAt,
	}
	if who.PersonID != uuid.Nil {
		id := who.PersonID.String()
		out.PersonID = &id
		if c, ok := confirmed[who.PersonID]; ok {
			conf := &ZPAExportConfirmation{State: c.State}
			if !c.ConfirmedAt.IsZero() {
				at := c.ConfirmedAt
				conf.ConfirmedAt = &at
			}
			out.Confirmation = conf
		}
	}
	if who.TeacherID != uuid.Nil {
		id := who.TeacherID.String()
		out.TeacherID = &id
	}
	if t, ok := known.of(who); ok {
		out.ZpaID = nonEmpty(t.ZPAID)
		contract := t.IsLecturerOnContract
		out.IsLecturerOnContract = &contract
		if by := t.EnteredBy; by != nil {
			out.EnteredBy = &ZPAExportEnteredBy{Name: by.Name, Mail: by.Mail}
			createdBy := *out.EnteredBy
			out.CreatedBy = &createdBy
		}
	}
	return out
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func intOrZero(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
