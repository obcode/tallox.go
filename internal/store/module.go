package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
)

// Catalogue reading, and the one write that belongs to it.
//
// The shape of this file is set by a decision made once: a list of modules costs a fixed number
// of statements rather than one per row. Four for a filtered list — modules, programmes,
// components, offerings — stitched in Go. The alternative is a resolver per relation and a
// query per module, which at 506 modules is 500 round trips to render one screen.
//
// A loader framework would solve the same problem generically and is not worth it here: the
// whole catalogue is under two thousand rows, and "load what this screen needs, then join it"
// is a technique a reader can follow without learning anything first.

// Modules is the persistence behind domain.CatalogueService.
type Modules struct {
	pool *pgxpool.Pool
}

// NewModules binds the catalogue queries to a pool.
//
// A pool rather than a DBTX: replacing a module's split is a statement about a set of rows and
// takes a transaction of its own.
func NewModules(pool *pgxpool.Pool) *Modules { return &Modules{pool: pool} }

var _ domain.CatalogueReader = (*Modules)(nil)

// Programmes lists the study programmes with their versions of the regulations.
func (m *Modules) Programmes(ctx context.Context, includeUnplanned bool) ([]domain.Programme, error) {
	q := New(m.pool)

	rows, err := q.ListProgrammes(ctx, includeUnplanned)
	if err != nil {
		return nil, fmt.Errorf("cannot read the programmes: %w", err)
	}

	spos, err := q.ListSpos(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot read the regulations: %w", err)
	}

	byProgramme := make(map[uuid.UUID][]domain.Spo, len(rows))
	for _, s := range spos {
		byProgramme[s.ProgrammeID] = append(byProgramme[s.ProgrammeID], domain.Spo{
			ID:        s.ID,
			Version:   int(s.Version),
			ValidFrom: dateOrZero(s.ValidFrom),
			PrimussID: stringOrEmpty(s.PrimussID),
		})
	}

	out := make([]domain.Programme, 0, len(rows))
	for _, row := range rows {
		programme := domain.Programme{
			ID: row.ID, Code: row.Code, Title: row.Title, Active: row.Active,
			PlanningStatus: domain.ProgrammeStatus(row.PlanningStatus),
		}
		// The programme is filled in on each of its own versions, so that a caller walking from
		// a programme to a version and back does not find a hole.
		for _, spo := range byProgramme[row.ID] {
			spo.Programme = programme
			programme.Spos = append(programme.Spos, spo)
		}
		out = append(out, programme)
	}
	return out, nil
}

// ProgrammesByID resolves a handful of programmes by id, without their regulations.
func (m *Modules) ProgrammesByID(ctx context.Context, ids []uuid.UUID) ([]domain.Programme, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	rows, err := New(m.pool).ProgrammesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("cannot read the programmes: %w", err)
	}

	out := make([]domain.Programme, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.Programme{
			ID: row.ID, Code: row.Code, Title: row.Title, Active: row.Active,
			PlanningStatus: domain.ProgrammeStatus(row.PlanningStatus),
		})
	}
	return out, nil
}

// ProgrammeByCode returns one programme with its regulations, or (nil, nil).
func (m *Modules) ProgrammeByCode(ctx context.Context, code string) (*domain.Programme, error) {
	// Through the list rather than a query of its own: there are twenty programmes, the list is
	// already assembled with its regulations attached, and a second assembly of the same shape
	// is a second place for the two to disagree.
	//
	// Including the ones this faculty does not plan. Reading the demand of a programme that has
	// run out is a legitimate question — it is the record of what the faculty did — and the
	// refusal to *write* one belongs where the write is.
	all, err := m.Programmes(ctx, true)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Code == code {
			return &all[i], nil
		}
	}
	return nil, nil
}

// ProgrammeLeads lists who holds PROGRAMME_LEAD for each of these programmes, in one statement.
func (m *Modules) ProgrammeLeads(ctx context.Context,
	codes []string) (map[string][]domain.Person, error) {
	rows, err := New(m.pool).ProgrammeLeadsFor(ctx, codes)
	if err != nil {
		return nil, fmt.Errorf("cannot read the programme leads: %w", err)
	}
	out := make(map[string][]domain.Person, len(codes))
	for _, row := range rows {
		out[row.ProgrammeCode] = append(out[row.ProgrammeCode], domain.Person{
			ID: row.ID, Mail: row.Mail, SortName: row.SortName,
			Name:   domain.PlainName(row.Name, row.SortName),
			Active: row.Active,
			// Everybody in this list holds PROGRAMME_LEAD by construction: the query filters on it.
			Roles: []policy.Role{policy.RoleProgrammeLead},
		})
	}
	return out, nil
}

// Teachers lists the people who teach.
func (m *Modules) Teachers(ctx context.Context, filter domain.TeacherFilter) ([]domain.Teacher, error) {
	params := ListTeachersParams{IncludeInactive: filter.IncludeInactive}
	if filter.Search != "" {
		params.Search = &filter.Search
	}

	rows, err := New(m.pool).ListTeachers(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("cannot read the teachers: %w", err)
	}

	out := make([]domain.Teacher, 0, len(rows))
	for _, row := range rows {
		out = append(out, teacherFrom(teacherRow(row)))
	}
	return out, nil
}

// teacherRow is the shape both teacher queries produce.
//
// sqlc emits one type per query; they are structurally identical because the SELECT lists are.
// Converting rather than copying field by field makes that a compile-time claim.
type teacherRow struct {
	ID                   uuid.UUID
	Mail                 string
	FullName             string
	ShortName            string
	IsProfessor          bool
	IsLecturerOnContract bool
	IsHonoraryProfessor  bool
	IsStaff              bool
	Active               bool
	Faculty              *string
	LastSemester         *string
	IsUser               bool
	EnteredByHand        bool
	ZpaID                string
	EnteredByName        string
	EnteredBySortName    string
	EnteredByMail        string
}

func teacherFrom(row teacherRow) domain.Teacher {
	return domain.Teacher{
		ID:                   row.ID,
		Name:                 domain.PlainName(row.FullName, row.ShortName),
		SortName:             row.ShortName,
		Mail:                 row.Mail,
		IsProfessor:          row.IsProfessor,
		IsLecturerOnContract: row.IsLecturerOnContract,
		IsHonoraryProfessor:  row.IsHonoraryProfessor,
		IsStaff:              row.IsStaff,
		Active:               row.Active,
		Faculty:              stringOrEmpty(row.Faculty),
		LastSemester:         stringOrEmpty(row.LastSemester),
		IsUser:               row.IsUser,
		EnteredByHand:        row.EnteredByHand,
		ZPAID:                row.ZpaID,
		EnteredBy:            enteredByFrom(row),
	}
}

// enteredByFrom is the account that entered a row by hand, or nil: for a row the import created,
// and for one whose account no longer exists.
func enteredByFrom(row teacherRow) *domain.TeacherEnteredBy {
	if row.EnteredByMail == "" {
		return nil
	}
	return &domain.TeacherEnteredBy{
		Name: domain.PlainName(row.EnteredByName, row.EnteredBySortName),
		Mail: row.EnteredByMail,
	}
}

// Modules lists the catalogue, filtered, with each module's split and offerings attached.
func (m *Modules) Modules(ctx context.Context, filter domain.ModuleFilter) ([]domain.Module, error) {
	q := New(m.pool)

	params := ListModulesParams{
		IncludeInactive:     filter.IncludeInactive,
		WithoutComponents:   filter.WithoutComponents,
		WithoutSubjectGroup: filter.WithoutSubjectGroup,
		// An empty frequency list means "every frequency", carried as its own flag rather than
		// as an empty array: `= ANY('{}')` is false for every row, so the natural reading of an
		// empty filter would return nothing at all.
		AnyFrequency: len(filter.Frequency) == 0,
		Frequencies:  make([]string, 0, len(filter.Frequency)),
	}
	for _, f := range filter.Frequency {
		params.Frequencies = append(params.Frequencies, string(f))
	}
	if filter.Programme != "" {
		params.Programme = &filter.Programme
	}
	if filter.Spo != uuid.Nil {
		params.Spo = uuid.NullUUID{UUID: filter.Spo, Valid: true}
	}
	if filter.Duty != "" {
		duty := string(filter.Duty)
		params.Duty = &duty
	}
	if filter.Search != "" {
		params.Search = &filter.Search
	}
	if filter.Responsible != uuid.Nil {
		params.Responsible = uuid.NullUUID{UUID: filter.Responsible, Valid: true}
	}
	params.Degree = degreeParam(filter.Degree)
	params.ProjectBased = filter.ProjectBased
	if filter.SubjectGroup != uuid.Nil {
		params.SubjectGroup = uuid.NullUUID{UUID: filter.SubjectGroup, Valid: true}
	}

	rows, err := q.ListModules(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("cannot read the modules: %w", err)
	}
	if len(rows) == 0 {
		return []domain.Module{}, nil
	}

	modules := make([]domain.Module, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		modules = append(modules, moduleFrom(row))
		ids = append(ids, row.ID)
	}

	if err := m.attach(ctx, q, modules, ids); err != nil {
		return nil, err
	}
	return modules, nil
}

// ModuleByID returns one module with everything attached, or (nil, nil).
func (m *Modules) ModuleByID(ctx context.Context, id uuid.UUID) (*domain.Module, error) {
	q := New(m.pool)

	row, err := q.ModuleByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the module: %w", err)
	}

	modules := []domain.Module{moduleFrom(ListModulesRow(row))}
	if err := m.attach(ctx, q, modules, []uuid.UUID{id}); err != nil {
		return nil, err
	}
	return &modules[0], nil
}

// ModulesByID returns a handful of modules with everything attached, keyed by nothing — the
// caller matches them up.
//
// For the demand, whose instances name tens of modules out of 506. Filtering the list query
// would read the catalogue to answer a question about twenty rows, and a Module assembled
// differently here than there would be a Module whose empty split means something else — and an
// empty split is what stops an instance being declared.
func (m *Modules) ModulesByID(ctx context.Context, ids []uuid.UUID) ([]domain.Module, error) {
	if len(ids) == 0 {
		return []domain.Module{}, nil
	}

	q := New(m.pool)

	rows, err := q.ModulesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("cannot read the modules: %w", err)
	}

	modules := make([]domain.Module, 0, len(rows))
	found := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		modules = append(modules, moduleFrom(ListModulesRow(row)))
		found = append(found, row.ID)
	}
	if err := m.attach(ctx, q, modules, found); err != nil {
		return nil, err
	}
	return modules, nil
}

// attach fills in the home programme, the split and the offerings of a set of modules.
//
// Three statements regardless of how many modules there are, which is the whole point.
func (m *Modules) attach(ctx context.Context, q *Queries, modules []domain.Module, ids []uuid.UUID) error {
	// Every programme, planned or not: a module is at home where it is at home, and one whose
	// programme has run out would otherwise lose its home in every list it appears in.
	programmes, err := m.Programmes(ctx, true)
	if err != nil {
		return err
	}
	byID := make(map[uuid.UUID]domain.Programme, len(programmes))
	for _, p := range programmes {
		// Without its own versions attached: a module's home programme is being named here, not
		// described, and carrying 29 regulations into every one of 500 rows is a lot of bytes
		// for a field nobody asked for.
		byID[p.ID] = domain.Programme{
			ID: p.ID, Code: p.Code, Title: p.Title, Active: p.Active,
			PlanningStatus: p.PlanningStatus,
		}
	}

	// The people the listed modules name as responsible, in one statement. About eighty distinct
	// people across the whole catalogue, so a query per module would be a great many round trips
	// for a handful of rows.
	responsibleIDs := make([]uuid.UUID, 0, len(modules))
	for i := range modules {
		if modules[i].Responsible != nil && !slices.Contains(responsibleIDs, modules[i].Responsible.ID) {
			responsibleIDs = append(responsibleIDs, modules[i].Responsible.ID)
		}
	}
	teachersByID := make(map[uuid.UUID]domain.Teacher, len(responsibleIDs))
	if len(responsibleIDs) > 0 {
		rows, err := q.TeachersByID(ctx, responsibleIDs)
		if err != nil {
			return fmt.Errorf("cannot read the responsible teachers: %w", err)
		}
		for _, row := range rows {
			teachersByID[row.ID] = teacherFrom(teacherRow(row))
		}
	}

	components, err := q.ModuleComponentsFor(ctx, ids)
	if err != nil {
		return fmt.Errorf("cannot read the module components: %w", err)
	}
	componentsByModule := make(map[uuid.UUID][]domain.ModuleComponent, len(ids))
	for _, c := range components {
		componentsByModule[c.ModuleID] = append(componentsByModule[c.ModuleID], domain.ModuleComponent{
			ID:            c.ID,
			Kind:          domain.InstancePartKind(c.Kind),
			TeachingHours: numericFloat(c.TeachingHours),
			Position:      int(c.Position),
		})
	}

	offerings, err := q.ModuleOfferingsFor(ctx, ids)
	if err != nil {
		return fmt.Errorf("cannot read the module offerings: %w", err)
	}
	offeringsByModule := make(map[uuid.UUID][]domain.ModuleOffering, len(ids))
	for _, o := range offerings {
		offeringsByModule[o.ModuleID] = append(offeringsByModule[o.ModuleID], domain.ModuleOffering{
			ID: o.ID,
			Spo: domain.Spo{
				ID:        o.SpoID,
				Version:   int(o.SpoVersion),
				ValidFrom: dateOrZero(o.SpoValidFrom),
				PrimussID: stringOrEmpty(o.SpoPrimussID),
				Programme: domain.Programme{
					ID:     o.ProgrammeID,
					Code:   o.ProgrammeCode,
					Title:  o.ProgrammeTitle,
					Active: o.ProgrammeActive,
				},
			},
			IsDuty:               o.IsDuty,
			ModuleCodes:          o.ModuleCodes,
			Focuses:              o.Focuses,
			Baskets:              o.Baskets,
			MinProgrammeSemester: intOrNil(o.MinProgrammeSemester),
		})
	}

	for i := range modules {
		modules[i].HomeProgramme = byID[modules[i].HomeProgramme.ID]
		modules[i].Components = componentsByModule[modules[i].ID]
		modules[i].Offerings = offeringsByModule[modules[i].ID]
		if modules[i].Responsible != nil {
			if teacher, ok := teachersByID[modules[i].Responsible.ID]; ok {
				modules[i].Responsible = &teacher
			} else {
				// The row is gone between the two statements. Rare and harmless, and a module
				// with no responsible person is a state the schema already allows.
				modules[i].Responsible = nil
			}
		}
	}
	return nil
}

// SetModuleComponents replaces a module's split.
//
// In a transaction, because delete-then-insert has a moment in between where the module has no
// split at all — and a module with no split is one an instance cannot be declared for. Somebody
// reading the catalogue during that moment would see a module become undeclarable and then not.
//
// The guard belongs here in the same sense the last-administrator guard does: it is a statement
// about a set of rows, and a version of it in a service layer passes its unit test while the
// shipped code races.
func (m *Modules) SetModuleComponents(
	ctx context.Context, moduleID uuid.UUID, components []domain.ModuleComponent, by uuid.UUID,
) (*domain.Module, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot begin: %w", err)
	}
	// Rollback after a successful commit is a no-op, so this needs no branching.
	defer func() { _ = tx.Rollback(ctx) }()

	if err := writeComponents(ctx, New(tx), moduleID, components, by); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("cannot commit: %w", err)
	}
	return m.ModuleByID(ctx, moduleID)
}

// SetModuleProjectBased marks a module as a PBLV or takes the mark back.
func (m *Modules) SetModuleProjectBased(ctx context.Context, moduleID uuid.UUID,
	projectBased bool) (*domain.Module, error) {
	n, err := New(m.pool).SetModuleProjectBased(ctx, SetModuleProjectBasedParams{
		ID:           moduleID,
		ProjectBased: projectBased,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot mark the module: %w", err)
	}
	if n == 0 {
		return nil, nil
	}
	return m.ModuleByID(ctx, moduleID)
}

// SetModuleSemesterSpan states over how many semesters a module runs.
func (m *Modules) SetModuleSemesterSpan(ctx context.Context, moduleID uuid.UUID,
	semesters int) (*domain.Module, error) {
	n, err := New(m.pool).SetModuleSemesterSpan(ctx, SetModuleSemesterSpanParams{
		ID:           moduleID,
		SemesterSpan: int16(semesters), //nolint:gosec // bounded to 1..2 by the service and a CHECK
	})
	if err != nil {
		return nil, fmt.Errorf("cannot set the module's semesters: %w", err)
	}
	if n == 0 {
		return nil, nil
	}
	return m.ModuleByID(ctx, moduleID)
}

func moduleFrom(row ListModulesRow) domain.Module {
	module := domain.Module{
		ID:                  row.ID,
		Name:                row.Name,
		HomeProgramme:       domain.Programme{ID: row.HomeProgrammeID},
		CourseType:          domain.CourseType(row.CourseType),
		Frequency:           domain.Frequency(row.Frequency),
		ContactHoursPerWeek: intOrNil(row.ContactHoursPerWeek),
		Credits:             intOrNil(row.Credits),
		Active:              row.Active,
		Official:            row.Official,
		ZpaID:               row.ZpaModuleRef,
		Source:              domain.ModuleSource(row.Source),
		Kind:                domain.ModuleKind(row.Kind),
		ProjectBased:        row.ProjectBased,
		SemesterSpan:        int(row.SemesterSpan),
		TeachingLanguage:    domain.Language(stringOrEmpty(row.TeachingLanguage)),
		OtherLanguage:       domain.Language(stringOrEmpty(row.OtherLanguage)),
	}
	if row.SubjectGroupID.Valid {
		module.SubjectGroup = &domain.SubjectGroupRef{
			ID:   row.SubjectGroupID.UUID,
			Code: stringOrEmpty(row.SubjectGroupCode),
			Name: stringOrEmpty(row.SubjectGroupName),
			// Read rather than assumed: a module can sit in a retired group for as long as a split
			// takes, and a screen that called it active would hide exactly the rows somebody is in
			// the middle of moving.
			Active: row.SubjectGroupActive != nil && *row.SubjectGroupActive,
		}
	}
	if row.ResponsibleTeacherID.Valid {
		// Only the id here; attach() fills in the rest in one statement for the whole list.
		module.Responsible = &domain.Teacher{ID: row.ResponsibleTeacherID.UUID}
	}
	if row.RetiredAt.Valid {
		at := row.RetiredAt.Time
		module.RetiredAt = &at
	}
	return module
}

func dateOrZero(d pgtype.Date) time.Time {
	if !d.Valid {
		return time.Time{}
	}
	return d.Time
}

func stringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func intOrNil(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// numericFloat reads a numeric(4,2) as a float.
//
// Hours are a small decimal — two, two and a half, four — and float64 represents every value the
// constraint permits exactly enough to add up. The column is numeric rather than float precisely
// so the database is not the place that rounds.
func numericFloat(n pgtype.Numeric) float64 {
	if !n.Valid {
		return 0
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return 0
	}
	return f.Float64
}

func numericFrom(f float64) (pgtype.Numeric, error) {
	var n pgtype.Numeric
	if err := n.Scan(fmt.Sprintf("%.2f", f)); err != nil {
		return n, fmt.Errorf("cannot represent %v as hours: %w", f, err)
	}
	return n, nil
}

// nonNilUUID turns the anonymous id into an absent one.
//
// created_by records who stated the split, and the nil uuid is what an unauthenticated caller
// carries — writing it would be a foreign key to a person who cannot exist.
func nonNilUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// CreateLocalModule adds a catalogue row the faculty enters itself, with its split.
//
// One transaction, for the reason SetModuleComponents gives: a module with no split is one no
// instance can be declared for, and a row that exists for a moment without one is a row somebody
// can meet in exactly that state. Here it is worse than there — the module is brand new, so the
// moment is the only one in which anybody would look at it.
//
// The unique index on (home programme, lower(name)) is what makes a second click a no-op rather
// than a second row, and 23505 becomes ErrLocalModuleNameTaken.
//
// A subject group in spec is written in the same transaction, with the creator as assigned_by.
// A group that does not exist or is retired is ErrSubjectGroupNotFound and leaves no module row.
func (m *Modules) CreateLocalModule(ctx context.Context, spec domain.NewLocalModule, by uuid.UUID,
) (*domain.Module, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)

	row, err := q.InsertLocalModule(ctx, InsertLocalModuleParams{
		HomeProgrammeID:     spec.HomeProgrammeID,
		Name:                spec.Name,
		CourseType:          string(spec.CourseType),
		Frequency:           string(spec.Frequency),
		ContactHoursPerWeek: int32OrNil(spec.ContactHoursPerWeek),
		Credits:             int32OrNil(spec.Credits),
		Kind:                string(spec.Kind),
		CreatedBy:           nullUUID(nonNilUUID(by)),
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, domain.ErrLocalModuleNameTaken
		}
		return nil, fmt.Errorf("cannot record the course: %w", err)
	}

	if err := writeComponents(ctx, q, row.ID, spec.Components, by); err != nil {
		return nil, err
	}
	if spec.SubjectGroupID != nil {
		filed, err := q.FileNewLocalModule(ctx, FileNewLocalModuleParams{
			ModuleID:       row.ID,
			SubjectGroupID: *spec.SubjectGroupID,
			AssignedBy:     nullUUID(nonNilUUID(by)),
		})
		// No row is a group that does not exist or has been retired; the foreign key is the
		// same answer arriving through a group deleted in between. Either way the deferred
		// rollback takes the module with it — a course that was meant to be filed and is not
		// would land on the work list of unsorted modules without anybody having chosen that.
		if isForeignKeyViolation(err) || (err == nil && filed == 0) {
			return nil, domain.ErrSubjectGroupNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("cannot file the course under its subject group: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("cannot commit: %w", err)
	}
	return m.ModuleByID(ctx, row.ID)
}

// UpdateLocalModule corrects a local course, or takes it out of the lists with active = false.
//
// active = false is ErrModuleInDemand while a semester that is not FINAL has an instance of it.
//
// No rows back means the id names no local module — either nothing at all, or an imported row,
// and the two are deliberately the same answer here: the statement names the source, so a
// mistyped id changes nothing instead of editing the catalogue the import owns.
func (m *Modules) UpdateLocalModule(ctx context.Context, id uuid.UUID,
	spec domain.NewLocalModule, by uuid.UUID,
) (*domain.Module, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)

	_, err = q.UpdateLocalModule(ctx, UpdateLocalModuleParams{
		ID:                  id,
		Name:                spec.Name,
		CourseType:          string(spec.CourseType),
		Frequency:           string(spec.Frequency),
		ContactHoursPerWeek: int32OrNil(spec.ContactHoursPerWeek),
		Credits:             int32OrNil(spec.Credits),
		Kind:                string(spec.Kind),
		Active:              spec.Active,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrModuleNotFound
		}
		if isUniqueViolation(err) {
			return nil, domain.ErrLocalModuleNameTaken
		}
		return nil, fmt.Errorf("cannot change the course: %w", err)
	}

	// Inside the write's transaction, so that a refusal changes nothing. Every write with
	// active = false asks, not only the transition: an inactive course that still has open
	// demand is the state this exists to prevent, and a rename should not cement it.
	if !spec.Active {
		open, err := q.ModuleHasOpenInstance(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("cannot read the course's demand: %w", err)
		}
		if open {
			return nil, domain.ErrModuleInDemand
		}
	}

	if err := writeComponents(ctx, q, id, spec.Components, by); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("cannot commit: %w", err)
	}
	return m.ModuleByID(ctx, id)
}

// writeComponents replaces a module's split inside a transaction somebody else opened.
//
// The body SetModuleComponents already had, lifted out so the local-module paths use the same
// one. A second copy would be a second place for "position is the caller's order" to be true.
func writeComponents(ctx context.Context, q *Queries, moduleID uuid.UUID,
	components []domain.ModuleComponent, by uuid.UUID,
) error {
	if err := q.ReplaceModuleComponents(ctx, moduleID); err != nil {
		return fmt.Errorf("cannot clear the split: %w", err)
	}
	for _, c := range components {
		hours, err := numericFrom(c.TeachingHours)
		if err != nil {
			return err
		}
		if err := q.InsertModuleComponent(ctx, InsertModuleComponentParams{
			ModuleID:      moduleID,
			Kind:          string(c.Kind),
			TeachingHours: hours,
			Position:      int32(c.Position),
			CreatedBy:     nullUUID(nonNilUUID(by)),
		}); err != nil {
			return fmt.Errorf("cannot record a part of the split: %w", err)
		}
	}
	return nil
}

// SetProgrammePlanningStatus records that this faculty plans a programme, or no longer does.
//
// No row back means no programme of that code, which the service turns into the ordinary "no
// such programme" — there is nothing else this statement can fail to match on.
func (m *Modules) SetProgrammePlanningStatus(ctx context.Context, code string,
	status domain.ProgrammeStatus, by uuid.UUID,
) (*domain.Programme, error) {
	row, err := New(m.pool).SetProgrammePlanningStatus(ctx, SetProgrammePlanningStatusParams{
		Code:           code,
		PlanningStatus: string(status),
		SetBy:          nullUUID(nonNilUUID(by)),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot record the planning status: %w", err)
	}
	return &domain.Programme{
		ID: row.ID, Code: row.Code, Title: row.Title, Active: row.Active,
		PlanningStatus: domain.ProgrammeStatus(row.PlanningStatus),
	}, nil
}

// SetProgrammeDegree records whether a programme leads to a bachelor's or a master's, or takes it
// back with nil.
//
// No row back means no programme of that code, like the planning status above.
func (m *Modules) SetProgrammeDegree(ctx context.Context, code string, degree *domain.Degree,
	by uuid.UUID,
) (*domain.Programme, error) {
	row, err := New(m.pool).SetProgrammeDegree(ctx, SetProgrammeDegreeParams{
		Code:   code,
		Degree: degreeParam(degree),
		SetBy:  nullUUID(nonNilUUID(by)),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot record the degree: %w", err)
	}
	return &domain.Programme{
		ID: row.ID, Code: row.Code, Title: row.Title, Active: row.Active,
		PlanningStatus: domain.ProgrammeStatus(row.PlanningStatus),
	}, nil
}

// ProgrammeDegrees maps the code of every programme with a recorded degree to it.
func (m *Modules) ProgrammeDegrees(ctx context.Context) (map[string]domain.Degree, error) {
	rows, err := New(m.pool).ListProgrammeDegrees(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot read the degrees: %w", err)
	}
	out := make(map[string]domain.Degree, len(rows))
	for _, row := range rows {
		out[row.Code] = domain.Degree(row.Degree)
	}
	return out, nil
}

// degreeParam is a degree as the queries take it: nil for "any" or "none".
func degreeParam(d *domain.Degree) *string {
	if d == nil {
		return nil
	}
	s := string(*d)
	return &s
}

// languagesOf completes a module carried inside another row — an assignment's, a wish's — with
// what its description says about language, so that Module.englishPossible answers the same
// there as on the catalogue's own row rather than false for a module read in part.
func languagesOf(m domain.Module, source string, teaching, other *string) domain.Module {
	m.Source = domain.ModuleSource(source)
	m.TeachingLanguage = domain.Language(stringOrEmpty(teaching))
	m.OtherLanguage = domain.Language(stringOrEmpty(other))
	return m
}

// CreateLocalTeacher enters somebody who teaches and whom the ZPA does not list yet.
//
// One transaction, so that the account check and the insert see the same state. The unique index
// on teacher.mail covers the other half — an address somebody who teaches already has — and its
// 23505 becomes the same ErrTeacherMailTaken, never the constraint in the clear.
func (m *Modules) CreateLocalTeacher(ctx context.Context, spec domain.NewLocalTeacher, by uuid.UUID,
) (*domain.Teacher, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)

	taken, err := q.MailBelongsToAnotherAccount(ctx, MailBelongsToAnotherAccountParams{Mail: spec.Mail})
	if err != nil {
		return nil, fmt.Errorf("cannot read the accounts: %w", err)
	}
	if taken {
		return nil, domain.ErrTeacherMailTaken
	}

	id, err := q.InsertLocalTeacher(ctx, InsertLocalTeacherParams{
		Mail:                 spec.Mail,
		FullName:             spec.FullName(),
		ShortName:            spec.SortName(),
		IsLecturerOnContract: spec.IsLecturerOnContract,
		CreatedBy:            nullUUID(nonNilUUID(by)),
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, domain.ErrTeacherMailTaken
		}
		return nil, fmt.Errorf("cannot record the teacher: %w", err)
	}

	teacher, err := teacherByID(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("cannot commit: %w", err)
	}
	return teacher, nil
}

// UpdateLocalTeacher corrects a teacher entered by hand, or takes them out of the lists.
//
// No rows back means the id names no local teacher — nothing at all, or a row the import owns,
// including one it has taken over since. The statement names the source, so the two are the same
// answer and a mistyped id edits nothing.
func (m *Modules) UpdateLocalTeacher(ctx context.Context, id uuid.UUID, spec domain.NewLocalTeacher,
) (*domain.Teacher, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)

	taken, err := q.MailBelongsToAnotherAccount(ctx, MailBelongsToAnotherAccountParams{
		Mail:      spec.Mail,
		TeacherID: uuid.NullUUID{UUID: id, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("cannot read the accounts: %w", err)
	}

	_, err = q.UpdateLocalTeacher(ctx, UpdateLocalTeacherParams{
		ID:                   id,
		Mail:                 spec.Mail,
		FullName:             spec.FullName(),
		ShortName:            spec.SortName(),
		IsLecturerOnContract: spec.IsLecturerOnContract,
		Active:               spec.Active,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrTeacherNotFound
		}
		if isUniqueViolation(err) {
			return nil, domain.ErrTeacherMailTaken
		}
		return nil, fmt.Errorf("cannot change the teacher: %w", err)
	}
	// After the update rather than before, so that an id naming nothing answers
	// ErrTeacherNotFound whatever address it was sent with.
	if taken {
		return nil, domain.ErrTeacherMailTaken
	}

	teacher, err := teacherByID(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("cannot commit: %w", err)
	}
	return teacher, nil
}

func teacherByID(ctx context.Context, q *Queries, id uuid.UUID) (*domain.Teacher, error) {
	rows, err := q.TeachersByID(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, fmt.Errorf("cannot read the teacher: %w", err)
	}
	if len(rows) != 1 {
		return nil, fmt.Errorf("cannot read the teacher %s back: %d rows", id, len(rows))
	}
	t := teacherFrom(teacherRow(rows[0]))
	return &t, nil
}
