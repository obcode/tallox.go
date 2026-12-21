package store_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Merging a local course into the ZPA module it turned out to be, against a real database.
//
// What has to hold is about rows: the instances keep their ids and with them their parts, wishes
// and assignments; where both rows have an entry for the same thing the ZPA module's stays; a
// colliding cohort stops everything; and the local row is out of the lists for good.

func (f demandFixture) merge(t *testing.T, local uuid.UUID, dryRun bool) domain.ModuleMerge {
	t.Helper()
	merged, err := f.demand.MergeLocalModule(t.Context(), local, f.module, uuid.Nil, dryRun)
	if err != nil {
		t.Fatalf("cannot merge: %v", err)
	}
	return merged
}

func (f demandFixture) moduleOf(t *testing.T, instance uuid.UUID) uuid.UUID {
	t.Helper()
	var module uuid.UUID
	if err := f.schema.Pool.QueryRow(t.Context(),
		`SELECT module_id FROM course_instance WHERE id = $1`, instance).Scan(&module); err != nil {
		t.Fatalf("cannot read the instance's module: %v", err)
	}
	return module
}

func (f demandFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.schema.Pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("cannot run %q: %v", sql, err)
	}
}

func TestMergingALocalCourseMovesItsInstancesWithTheirAssignments(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	local, instance := f.placeholderIn(t, f.semester)
	f.staff(t, instance.Parts[0].ID)

	merged := f.merge(t, local.ID, false)
	if !merged.Merged || len(merged.Collisions) != 0 || len(merged.Moved) != 1 ||
		merged.Moved[0].ID != instance.ID {
		t.Fatalf("merge = %+v, want the one instance moved", merged)
	}
	if got := f.moduleOf(t, instance.ID); got != f.module {
		t.Errorf("the instance is at module %s, want the ZPA module", got)
	}
	after := f.reread(t, instance.ID)
	if len(after.Parts) != 1 || after.Parts[0].ID != instance.Parts[0].ID {
		t.Errorf("the parts changed: %+v", after.Parts)
	}
	var held int
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT count(*) FROM assignment WHERE instance_part_id = $1`,
		instance.Parts[0].ID).Scan(&held); err != nil || held != 1 {
		t.Errorf("the part's assignment: %d rows (%v), want it kept", held, err)
	}

	// The local row is out of the lists, says where it went, and cannot be brought back.
	modules := store.NewModules(f.schema.Pool)
	row, err := modules.ModuleByID(ctx, local.ID)
	if err != nil || row == nil || row.Active {
		t.Fatalf("the local course after the merge: %+v (%v), want it inactive", row, err)
	}
	if into, err := f.demand.ModuleMergedInto(ctx, local.ID); err != nil || into == nil ||
		*into != f.module {
		t.Errorf("mergedInto = %v (%v), want the ZPA module", into, err)
	}
	if _, err := modules.UpdateLocalModule(ctx, local.ID, placeholderSpec(f.programme, true),
		uuid.Nil); !errors.Is(err, domain.ErrModuleNotFound) {
		t.Errorf("reactivating the merged course gave %v, want ErrModuleNotFound", err)
	}
	if _, err := f.demand.MergeLocalModule(ctx, local.ID, f.module, uuid.Nil, false); !errors.Is(
		err, domain.ErrModuleMerged) {
		t.Errorf("merging twice gave %v, want ErrModuleMerged", err)
	}

	// The ZPA module kept its own split: a lecture and a lab, not the placeholder's lecture.
	target, err := modules.ModuleByID(ctx, f.module)
	if err != nil || target == nil || len(target.Components) != 2 {
		t.Errorf("the ZPA module's split after the merge: %+v (%v), want its own two parts",
			target, err)
	}
}

func TestADryRunMergeChangesNothing(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	local, instance := f.placeholderIn(t, f.semester)

	merged := f.merge(t, local.ID, true)
	if merged.Merged || !merged.DryRun || len(merged.Moved) != 1 {
		t.Fatalf("dry run = %+v, want a preview of one instance", merged)
	}
	if got := f.moduleOf(t, instance.ID); got != local.ID {
		t.Errorf("the dry run moved the instance to %s", got)
	}
	if into, _ := f.demand.ModuleMergedInto(t.Context(), local.ID); into != nil {
		t.Errorf("the dry run marked the course as merged into %s", into)
	}
}

// Two cohorts with the same label in the same semester and programme are two assignments to put
// together, and that is a person's decision. Nothing is written, and the answer names the pair.
func TestACollidingCohortStopsTheMerge(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	local, instance := f.placeholderIn(t, f.semester)
	existing, err := f.demand.CreateCourseInstance(t.Context(), domain.NewCourseInstance{
		SemesterID: f.semester.ID, ModuleID: f.module, ProgrammeID: f.programme, Track: "A",
	})
	if err != nil {
		t.Fatalf("cannot declare the ZPA module: %v", err)
	}

	merged := f.merge(t, local.ID, false)
	if merged.Merged || len(merged.Collisions) != 1 ||
		merged.Collisions[0].Local.ID != instance.ID ||
		merged.Collisions[0].Existing.ID != existing.ID {
		t.Fatalf("merge = %+v, want one collision and nothing written", merged)
	}
	if got := f.moduleOf(t, instance.ID); got != local.ID {
		t.Errorf("a refused merge moved the instance to %s", got)
	}
	if into, _ := f.demand.ModuleMergedInto(t.Context(), local.ID); into != nil {
		t.Errorf("a refused merge marked the course as merged")
	}
}

// Rows that may exist on both sides: the ZPA module's stays, the local course's leftover goes,
// and a reservation never gets weaker.
func TestAMergeKeepsTheZPAModulesRowsWhereBothHaveOne(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	local, _ := f.placeholderIn(t, f.semester)
	storetest.SeedPerson(t, f.schema, testdata.Drei, "LECTURER")
	storetest.SeedPerson(t, f.schema, testdata.Vier, "LECTURER")
	drei, vier := testdata.Drei.ID(), testdata.Vier.ID()

	competence := `INSERT INTO competence (module_id, person_id, level, entered_by)
	               VALUES ($1, $2, $3, $2)`
	f.exec(t, competence, f.module, drei, "CAN_TEACH")
	f.exec(t, competence, local.ID, drei, "WOULD_LIKE")
	f.exec(t, competence, local.ID, vier, "WOULD_LIKE")

	reservation := `INSERT INTO advance_wish (person_id, semester_code, module_id, programme_id,
	                                          priority, note)
	                VALUES ($1, '2027-WS', $2, $3, $4, $5)`
	f.exec(t, reservation, drei, f.module, f.programme, 3, "")
	f.exec(t, reservation, drei, local.ID, f.programme, 1, "nur die Vorlesung")
	f.exec(t, reservation, vier, local.ID, f.programme, 2, "")

	f.merge(t, local.ID, false)

	type level struct {
		person uuid.UUID
		level  string
	}
	rows, err := f.schema.Pool.Query(ctx,
		`SELECT person_id, level FROM competence WHERE module_id = ANY($1) ORDER BY level`,
		[]uuid.UUID{f.module, local.ID})
	if err != nil {
		t.Fatal(err)
	}
	var levels []level
	for rows.Next() {
		var l level
		if err := rows.Scan(&l.person, &l.level); err != nil {
			t.Fatal(err)
		}
		levels = append(levels, l)
	}
	rows.Close()
	want := []level{{drei, "CAN_TEACH"}, {vier, "WOULD_LIKE"}}
	if len(levels) != 2 || levels[0] != want[0] || levels[1] != want[1] {
		t.Errorf("competences after the merge = %+v, want %+v", levels, want)
	}
	var onLocal int
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT count(*) FROM competence WHERE module_id = $1`, local.ID).Scan(&onLocal); err != nil ||
		onLocal != 0 {
		t.Errorf("%d competences left on the local course (%v)", onLocal, err)
	}

	var priority int
	var note string
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT priority, note FROM advance_wish WHERE person_id = $1 AND module_id = $2`,
		drei, f.module).Scan(&priority, &note); err != nil {
		t.Fatalf("cannot read the kept reservation: %v", err)
	}
	if priority != 1 || note != "nur die Vorlesung" {
		t.Errorf("kept reservation = %d %q, want the higher priority and the note", priority, note)
	}
	var reservations int
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT count(*) FROM advance_wish WHERE module_id = $1`, f.module).Scan(&reservations); err != nil ||
		reservations != 2 {
		t.Errorf("%d reservations on the ZPA module (%v), want 2", reservations, err)
	}
}

// The target has to be an active module from the ZPA, and the course a local one.
func TestAMergeNeedsALocalCourseAndAZPAModule(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	local, _ := f.placeholderIn(t, f.semester)
	other, err := store.NewModules(f.schema.Pool).CreateLocalModule(ctx, domain.NewLocalModule{
		HomeProgrammeID: f.programme, Name: "Noch eine Lehrveranstaltung",
		Kind: domain.ModuleKindModule, CourseType: domain.CourseTypeSU,
		Frequency: domain.FrequencyOnAnnouncement, Active: true,
	}, uuid.Nil)
	if err != nil {
		t.Fatalf("cannot record a second course: %v", err)
	}

	if _, err := f.demand.MergeLocalModule(ctx, local.ID, other.ID, uuid.Nil, false); !errors.Is(
		err, domain.ErrMergeTargetInvalid) {
		t.Errorf("merging into a local course gave %v, want ErrMergeTargetInvalid", err)
	}
	if _, err := f.demand.MergeLocalModule(ctx, local.ID, local.ID, uuid.Nil, false); !errors.Is(
		err, domain.ErrMergeTargetInvalid) {
		t.Errorf("merging into itself gave %v, want ErrMergeTargetInvalid", err)
	}
	if _, err := f.demand.MergeLocalModule(ctx, f.module, f.withoutHours, uuid.Nil, false); !errors.Is(
		err, domain.ErrModuleNotFound) {
		t.Errorf("merging a ZPA module gave %v, want ErrModuleNotFound", err)
	}
}

// A cohort covered by another programme's cohort of the same course: the coverage key names the
// module, so both have to move in one statement, and the coverage has to survive it.
func TestAMergeKeepsACoverageBetweenTheCoursesCohorts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	local, host := f.placeholderIn(t, f.semester)
	guest, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID: f.semester.ID, ModuleID: local.ID,
		ProgrammeID: programmeID(t, f.schema, storetest.FixtureProgrammeB), Track: "A",
	})
	if err != nil {
		t.Fatalf("cannot declare the guest cohort: %v", err)
	}
	// Declaring a cohort of a module another programme already holds asks for the coverage itself.
	var before *uuid.UUID
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT covered_by_instance_id FROM course_instance WHERE id = $1`, guest.ID).Scan(&before); err != nil ||
		before == nil || *before != host.ID {
		if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
			t.Fatalf("cannot ask for the coverage: %v", err)
		}
	}

	if merged := f.merge(t, local.ID, false); !merged.Merged || len(merged.Moved) != 2 {
		t.Fatalf("merge = %+v, want both cohorts moved", merged)
	}
	var coveredBy uuid.UUID
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT covered_by_instance_id FROM course_instance WHERE id = $1 AND module_id = $2`,
		guest.ID, f.module).Scan(&coveredBy); err != nil || coveredBy != host.ID {
		t.Errorf("the guest is covered by %s (%v), want the host under the ZPA module", coveredBy, err)
	}
}
