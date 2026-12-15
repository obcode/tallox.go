package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// The demand against a real database.
//
// Every rule under test here is a statement about rows — the parts are made from the split in
// the same transaction that writes the instance, the identity is a unique key, a withdrawal is
// refused by a foreign key, a copy is all or nothing. A fake store passes all four while the
// shipped statements do something else, which is why none of this is tested against one.

// demandFixture is a projected catalogue with a split on the ordinary module and two semesters.
type demandFixture struct {
	schema    *storetest.Schema
	demand    *store.Demand
	semester  domain.Semester
	previous  domain.Semester
	programme uuid.UUID
	// module is the ordinary module, split into a two-hour lecture and a two-hour laboratory.
	module uuid.UUID
	// withoutHours is the module the examination office states no hours for. Nothing can be
	// split and nothing can be proposed, so it is what is left of the precondition.
	withoutHours uuid.UUID
}

// everyProgramme is the reach of an ordinary account; the partner narrowing has tests of its own.
var everyProgramme = policy.ProgrammeScope{All: true}

func newDemandFixture(t *testing.T) demandFixture {
	t.Helper()

	s := storetest.New(t)
	storetest.SeedZPACatalogue(t, s)
	project(t, s)

	ctx := t.Context()
	modules := store.NewModules(s.Pool)
	semesters := store.NewSemesters(s.Pool)

	current, err := semesters.EnsureSemester(ctx, "2027-SS")
	if err != nil {
		t.Fatalf("cannot record the semester: %v", err)
	}
	previous, err := semesters.EnsureSemester(ctx, "2026-WS")
	if err != nil {
		t.Fatalf("cannot record the previous semester: %v", err)
	}

	fixture := demandFixture{
		schema:       s,
		demand:       store.NewDemand(s.Pool, modules),
		semester:     current,
		previous:     previous,
		programme:    programmeID(t, s, storetest.FixtureProgrammeA),
		module:       moduleID(t, s, storetest.FixtureModuleOrdinary),
		withoutHours: moduleID(t, s, storetest.FixtureModuleWithoutHours),
	}

	if _, err := modules.SetModuleComponents(ctx, fixture.module, []domain.ModuleComponent{
		{Kind: domain.PartKindLecture, TeachingHours: 2, Position: 0},
		{Kind: domain.PartKindLab, TeachingHours: 2, Position: 1},
	}, uuid.Nil); err != nil {
		t.Fatalf("cannot state the module's split: %v", err)
	}

	return fixture
}

func programmeID(t *testing.T, s *storetest.Schema, code string) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := s.Pool.QueryRow(t.Context(),
		`SELECT id FROM programme WHERE code = $1`, code).Scan(&id); err != nil {
		t.Fatalf("cannot find programme %s: %v", code, err)
	}
	return id
}

func moduleID(t *testing.T, s *storetest.Schema, zpaID int64) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	if err := s.Pool.QueryRow(t.Context(),
		`SELECT id FROM module WHERE zpa_module_ref = $1`, zpaID).Scan(&id); err != nil {
		t.Fatalf("cannot find module %d: %v", zpaID, err)
	}
	return id
}

// confirmedModuleID is moduleID for a module somebody has confirmed the proposed split of — the
// one click that makes a module plannable.
func confirmedModuleID(t *testing.T, s *storetest.Schema, zpaID int64) uuid.UUID {
	t.Helper()

	id := moduleID(t, s, zpaID)
	modules := store.NewModules(s.Pool)
	module, err := modules.ModuleByID(t.Context(), id)
	if err != nil || module == nil {
		t.Fatalf("cannot read module %d: %v", zpaID, err)
	}
	if _, err := modules.SetModuleComponents(t.Context(), id, module.ProposedComponents(), uuid.Nil); err != nil {
		t.Fatalf("cannot confirm the split of module %d: %v", zpaID, err)
	}
	return id
}

func (f demandFixture) declare(t *testing.T, track string) *domain.CourseInstance {
	t.Helper()

	instance, err := f.demand.CreateCourseInstance(t.Context(), domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ModuleID:    f.module,
		ProgrammeID: f.programme,
		Track:       track,
	})
	if err != nil {
		t.Fatalf("cannot declare the instance: %v", err)
	}
	return instance
}

// partsOf is the parts of the one instance of a module in the fixture's semester.
func (f demandFixture) partsOf(t *testing.T, moduleID uuid.UUID) []domain.InstancePart {
	t.Helper()

	instances, err := f.demand.CourseInstances(t.Context(), domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code, Module: moduleID,
	})
	if err != nil {
		t.Fatalf("cannot read the demand of one module: %v", err)
	}
	if len(instances) != 1 {
		t.Fatalf("the module runs in %d instances, want 1", len(instances))
	}
	return instances[0].Parts
}

// instances is the demand of the fixture's semester and programme, in the order the screen
// shows it.
func (f demandFixture) instances(t *testing.T) []domain.CourseInstance {
	t.Helper()

	instances, err := f.demand.CourseInstances(t.Context(), domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code,
		Programme:    storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("cannot read the demand: %v", err)
	}
	return instances
}

func kinds(parts []domain.InstancePart) []domain.InstancePartKind {
	out := make([]domain.InstancePartKind, 0, len(parts))
	for _, p := range parts {
		out = append(out, p.Kind)
	}
	return out
}

// The precondition of the whole feature, and the thing that makes the module split a work list
// rather than a decoration.
func TestDeclaringAnInstanceMakesItsPartsFromTheSplit(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	instance := f.declare(t, "A")

	if got := kinds(instance.Parts); len(got) != 2 || got[0] != domain.PartKindLecture || got[1] != domain.PartKindLab {
		t.Fatalf("the instance holds %v, want one lecture and one laboratory — one part per "+
			"unit of the module's split, in its order", got)
	}
	for _, p := range instance.Parts {
		if p.TeachingHours == nil || *p.TeachingHours != 2 {
			t.Errorf("part %s is credited with %v hours, want the 2 the split states",
				p.Kind, p.TeachingHours)
		}
		if p.SharedAcrossTracks {
			t.Errorf("part %s is shared across cohorts on creation — the ordinary case is that "+
				"every cohort holds its own, and sharing is a deliberate act", p.Kind)
		}
	}
	if instance.TeachingHours() != 4 {
		t.Errorf("the instance costs %v hours, want 4 — the sum over its parts, not the "+
			"module's own figure", instance.TeachingHours())
	}
	if instance.Module.Name == "" {
		t.Error("the instance's module arrived without its catalogue entry")
	}
	if len(instance.Module.Components) != 2 {
		t.Errorf("the instance's module carries %d components — a Module assembled without them "+
			"reports every module as undeclarable", len(instance.Module.Components))
	}
}

// What is left of the precondition once a split can be estimated: a module the examination
// office states no hours for. Twelve real modules are in that state, and for those the repair is
// to enter the split by hand.
func TestAModuleWithoutHoursCannotBeDeclared(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	_, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ModuleID:    f.withoutHours,
		ProgrammeID: f.programme,
	})
	if !errors.Is(err, domain.ErrModuleNotDecomposed) {
		t.Fatalf("declaring a module with no hours gave %v, want ErrModuleNotDecomposed", err)
	}

	// And nothing was written. The check is inside the transaction, so a refused declaration
	// leaves no instance with no parts behind.
	var instances int
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT count(*) FROM course_instance WHERE module_id = $1`, f.withoutHours).Scan(&instances); err != nil {
		t.Fatalf("cannot count the instances: %v", err)
	}
	if instances != 0 {
		t.Errorf("%d instance(s) survived the refusal — the precondition is checked outside the "+
			"transaction that writes", instances)
	}
}

func TestTheSameCohortCannotBeDeclaredTwice(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	f.declare(t, "A")

	_, err := f.demand.CreateCourseInstance(t.Context(), domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ModuleID:    f.module,
		ProgrammeID: f.programme,
		Track:       "A",
	})
	if !errors.Is(err, domain.ErrTrackTaken) {
		t.Fatalf("declaring the same cohort twice gave %v, want ErrTrackTaken", err)
	}
}

// The cohort year is seeded from the regulations and is a decision afterwards — the migration's
// argument for storing it rather than deriving it on every read.
func TestTheCohortYearIsSeededFromTheRegulations(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	instance := f.declare(t, "")

	var stated *int
	if err := f.schema.Pool.QueryRow(t.Context(),
		`SELECT min(o.min_programme_semester)
		   FROM module_offering o JOIN spo s ON s.id = o.spo_id
		  WHERE o.module_id = $1 AND s.programme_id = $2`,
		f.module, f.programme).Scan(&stated); err != nil {
		t.Fatalf("cannot read what the regulations say: %v", err)
	}
	if stated == nil {
		t.Skip("the fixture's regulations state no earliest semester for this module")
	}
	if instance.ProgrammeSemester == nil || *instance.ProgrammeSemester != *stated {
		t.Errorf("the cohort year is %v, want the %d the regulations state",
			instance.ProgrammeSemester, *stated)
	}
}

// Splitting one cohort into two is one act: the source is renamed in the same transaction that
// declares the sibling, so the two never exist as a pair that does not look like one.
func TestDuplicatingCopiesThePartsAndRenamesTheSource(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	source := f.declare(t, "")

	second, err := f.demand.DuplicateCourseInstance(ctx, source.ID, "B", "A", uuid.Nil)
	if err != nil {
		t.Fatalf("cannot duplicate the instance: %v", err)
	}

	if second.Track != "B" {
		t.Errorf("the new cohort is %q, want B", second.Track)
	}
	if got := kinds(second.Parts); len(got) != 2 {
		t.Errorf("the new cohort holds %v, want its own copy of both parts", got)
	}
	if len(second.BorrowedParts) != 0 {
		t.Errorf("the new cohort borrows %d part(s); nothing was shared, so it should hold "+
			"everything itself", len(second.BorrowedParts))
	}

	renamed, err := f.demand.CourseInstanceByID(ctx, source.ID)
	if err != nil {
		t.Fatalf("cannot re-read the source: %v", err)
	}
	if renamed.Track != "A" {
		t.Errorf("the source cohort is %q, want A — a cohort splitting in two renames the "+
			"original in the same transaction, or every label is wrong in between", renamed.Track)
	}
}

// The shared lecture: one row, held once, counted once, and rendered by both cohorts.
func TestSharingAPartAcrossCohorts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	first := f.declare(t, "A")
	second, err := f.demand.DuplicateCourseInstance(ctx, first.ID, "B", "", uuid.Nil)
	if err != nil {
		t.Fatalf("cannot duplicate the instance: %v", err)
	}

	lecture := partOfKind(t, first, domain.PartKindLecture)
	shared, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID)
	if err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}

	if got := kinds(shared.Parts); len(got) != 2 {
		t.Errorf("the owning cohort holds %v, want its lecture and its laboratory", got)
	}
	if !partOfKind(t, shared, domain.PartKindLecture).SharedAcrossTracks {
		t.Error("the lecture is not marked as held for the sibling cohorts")
	}

	sibling, err := f.demand.CourseInstanceByID(ctx, second.ID)
	if err != nil {
		t.Fatalf("cannot re-read the sibling: %v", err)
	}
	if got := kinds(sibling.Parts); len(got) != 1 || got[0] != domain.PartKindLab {
		t.Errorf("the sibling holds %v, want only its laboratory — its own lecture goes when "+
			"the other one starts serving it, or the cohort attends two lectures", got)
	}
	if len(sibling.BorrowedParts) != 1 || sibling.BorrowedParts[0].Part.Kind != domain.PartKindLecture {
		t.Fatalf("the sibling borrows %v, want the shared lecture — a cohort rendered with "+
			"laboratories and no lecture looks like a planning mistake", sibling.BorrowedParts)
	}
	if sibling.BorrowedParts[0].FromTrack != "A" {
		t.Errorf("the borrowed lecture comes from cohort %q, want A",
			sibling.BorrowedParts[0].FromTrack)
	}
	if sibling.TeachingHours() != 2 {
		t.Errorf("the sibling costs %v hours, want 2 — a lecture held once is counted once, "+
			"at the cohort that owns the row", sibling.TeachingHours())
	}
}

func TestSharingNeedsASiblingCohort(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	only := f.declare(t, "")

	_, err := f.demand.ShareInstancePartAcrossTracks(t.Context(),
		partOfKind(t, only, domain.PartKindLecture).ID)
	if !errors.Is(err, domain.ErrNoSiblingTracks) {
		t.Fatalf("sharing a part with nobody to share it with gave %v, want ErrNoSiblingTracks", err)
	}
}

// The inverse, and it has to be as easy as the merge: sharing is a judgement that gets revised.
func TestSplittingGivesEveryCohortItsOwnPartAgain(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	first := f.declare(t, "A")
	second, err := f.demand.DuplicateCourseInstance(ctx, first.ID, "B", "", uuid.Nil)
	if err != nil {
		t.Fatalf("cannot duplicate the instance: %v", err)
	}
	lecture := partOfKind(t, first, domain.PartKindLecture)
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}

	back, err := f.demand.SplitInstancePartAcrossTracks(ctx, lecture.ID)
	if err != nil {
		t.Fatalf("cannot stop sharing the lecture: %v", err)
	}
	if partOfKind(t, back, domain.PartKindLecture).SharedAcrossTracks {
		t.Error("the lecture is still marked as shared")
	}

	sibling, err := f.demand.CourseInstanceByID(ctx, second.ID)
	if err != nil {
		t.Fatalf("cannot re-read the sibling: %v", err)
	}
	if got := kinds(sibling.Parts); len(got) != 2 {
		t.Fatalf("the sibling holds %v, want its own lecture back alongside its laboratory", got)
	}
	if len(sibling.BorrowedParts) != 0 {
		t.Errorf("the sibling still borrows %d part(s)", len(sibling.BorrowedParts))
	}
	if hours := partOfKind(t, sibling, domain.PartKindLecture).TeachingHours; hours == nil || *hours != 2 {
		t.Errorf("the sibling's own lecture is credited with %v hours, want the shared one's 2", hours)
	}

	// Undoing it twice must not give anybody a second lecture.
	if _, err := f.demand.SplitInstancePartAcrossTracks(ctx, lecture.ID); !errors.Is(err, domain.ErrNotSharedAcrossTracks) {
		t.Errorf("undoing an unshared part gave %v, want ErrNotSharedAcrossTracks", err)
	}
}

func TestWithdrawingAnInstanceTakesItsParts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	instance := f.declare(t, "A")

	if err := f.demand.DeleteCourseInstance(ctx, instance.ID); err != nil {
		t.Fatalf("cannot withdraw the instance: %v", err)
	}

	var parts int
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT count(*) FROM instance_part WHERE course_instance_id = $1`,
		instance.ID).Scan(&parts); err != nil {
		t.Fatalf("cannot count the parts: %v", err)
	}
	if parts != 0 {
		t.Errorf("%d part(s) outlived their instance", parts)
	}

	if err := f.demand.DeleteCourseInstance(ctx, instance.ID); !errors.Is(err, domain.ErrInstanceNotFound) {
		t.Errorf("withdrawing it twice gave %v, want ErrInstanceNotFound", err)
	}
}

func TestPartsCanBeAddedRemovedAndCorrected(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	instance := f.declare(t, "A")

	hours := 2.0
	withGroup, err := f.demand.AddInstancePart(ctx, instance.ID, domain.PartKindLab, &hours)
	if err != nil {
		t.Fatalf("cannot add a laboratory group: %v", err)
	}
	if len(withGroup.Parts) != 3 {
		t.Fatalf("the instance holds %d parts, want three — the second laboratory group is one "+
			"click, which is how the multiplicity is expressed", len(withGroup.Parts))
	}
	if withGroup.TeachingHours() != 6 {
		t.Errorf("the instance costs %v hours, want 6 — a four-hour module running one lecture "+
			"and two laboratory groups", withGroup.TeachingHours())
	}

	added := withGroup.Parts[len(withGroup.Parts)-1]
	corrected := 3.0
	changed, err := f.demand.UpdateInstancePart(ctx, added.ID, domain.PartKindExercise, &corrected)
	if err != nil {
		t.Fatalf("cannot correct the part: %v", err)
	}
	last := changed.Parts[len(changed.Parts)-1]
	if last.Kind != domain.PartKindExercise || last.TeachingHours == nil || *last.TeachingHours != 3 {
		t.Errorf("the corrected part is %s with %v hours, want an exercise with 3",
			last.Kind, last.TeachingHours)
	}

	removed, err := f.demand.DeleteInstancePart(ctx, added.ID)
	if err != nil {
		t.Fatalf("cannot remove the part: %v", err)
	}
	if len(removed.Parts) != 2 {
		t.Errorf("the instance holds %d parts, want two again", len(removed.Parts))
	}
}

func TestChangingACohortRefusesOneThatExists(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	first := f.declare(t, "A")
	second := f.declare(t, "B")

	if _, err := f.demand.UpdateCourseInstance(ctx, second.ID, "A", nil); !errors.Is(err, domain.ErrTrackTaken) {
		t.Fatalf("renaming B onto A gave %v, want ErrTrackTaken", err)
	}

	year := 3
	changed, err := f.demand.UpdateCourseInstance(ctx, first.ID, "A", &year)
	if err != nil {
		t.Fatalf("cannot correct the cohort year: %v", err)
	}
	if changed.ProgrammeSemester == nil || *changed.ProgrammeSemester != 3 {
		t.Errorf("the cohort year is %v, want 3", changed.ProgrammeSemester)
	}
}

// Copying is what makes the second semester cheap, and what it must never do is undo work in
// the semester it copies into.
func TestCopyingASemesterSkipsWhatIsAlreadyDeclared(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// Last semester's demand: two cohorts, one of them with an extra laboratory group.
	previous := f.previous
	first, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID: previous.ID, ModuleID: f.module, ProgrammeID: f.programme, Track: "A",
	})
	if err != nil {
		t.Fatalf("cannot declare last semester's demand: %v", err)
	}
	if _, err := f.demand.DuplicateCourseInstance(ctx, first.ID, "B", "", uuid.Nil); err != nil {
		t.Fatalf("cannot declare the second cohort: %v", err)
	}
	hours := 2.0
	if _, err := f.demand.AddInstancePart(ctx, first.ID, domain.PartKindLab, &hours); err != nil {
		t.Fatalf("cannot add last semester's second laboratory group: %v", err)
	}

	counts, err := f.demand.CopyDemand(ctx, previous, f.semester, f.programme, uuid.Nil)
	if err != nil {
		t.Fatalf("cannot copy the demand: %v", err)
	}
	if counts.Created != 2 || counts.Skipped != 0 || counts.PartsCreated != 5 {
		t.Errorf("the copy reports %+v, want two instances, nothing skipped and five parts — "+
			"the number of laboratory groups is the decision nobody wants to enter again", counts)
	}

	copied, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("cannot read the copied demand: %v", err)
	}
	if len(copied) != 2 {
		t.Fatalf("the target semester holds %d instances, want 2", len(copied))
	}

	// Somebody corrects the copy, and then presses the button again.
	year := 5
	if _, err := f.demand.UpdateCourseInstance(ctx, copied[0].ID, copied[0].Track, &year); err != nil {
		t.Fatalf("cannot correct the copied instance: %v", err)
	}

	again, err := f.demand.CopyDemand(ctx, previous, f.semester, f.programme, uuid.Nil)
	if err != nil {
		t.Fatalf("cannot copy the demand again: %v", err)
	}
	if again.Created != 0 || again.Skipped != 2 || again.PartsCreated != 0 {
		t.Errorf("the second copy reports %+v, want nothing created and two skipped", again)
	}

	unchanged, err := f.demand.CourseInstanceByID(ctx, copied[0].ID)
	if err != nil {
		t.Fatalf("cannot re-read the corrected instance: %v", err)
	}
	if unchanged.ProgrammeSemester == nil || *unchanged.ProgrammeSemester != 5 {
		t.Errorf("the correction is gone (cohort year %v, want 5) — a copy overwrote work in "+
			"the semester it was copying into", unchanged.ProgrammeSemester)
	}
}

// Sharing survives a copy, unlike a duplication — the sibling comes along, so the lecture that
// was held once for both is held once for both again.
func TestCopyingKeepsASharedLectureShared(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	first, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID: f.previous.ID, ModuleID: f.module, ProgrammeID: f.programme, Track: "A",
	})
	if err != nil {
		t.Fatalf("cannot declare last semester's demand: %v", err)
	}
	if _, err := f.demand.DuplicateCourseInstance(ctx, first.ID, "B", "", uuid.Nil); err != nil {
		t.Fatalf("cannot declare the second cohort: %v", err)
	}
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx,
		partOfKind(t, first, domain.PartKindLecture).ID); err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}

	if _, err := f.demand.CopyDemand(ctx, f.previous, f.semester, f.programme, uuid.Nil); err != nil {
		t.Fatalf("cannot copy the demand: %v", err)
	}

	copied, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("cannot read the copied demand: %v", err)
	}

	var hours float64
	for _, instance := range copied {
		hours += instance.TeachingHours()
	}
	if hours != 6 {
		t.Errorf("the copied semester costs %v hours, want 6 — one shared lecture and two "+
			"laboratories. Dropping the sharing on a copy silently doubles the faculty's "+
			"hours every time somebody presses the button", hours)
	}
}

func TestTheDemandListIsNarrowedAndCarriesEverythingAScreenNeeds(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	f.declare(t, "A")
	f.declare(t, "B")

	all, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme, SemesterCode: f.semester.Code})
	if err != nil {
		t.Fatalf("cannot read the demand: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("the semester holds %d instances, want 2", len(all))
	}
	if all[0].Track != "A" || all[1].Track != "B" {
		t.Errorf("the cohorts arrive as %q, %q — sibling cohorts sit next to each other in "+
			"cohort order", all[0].Track, all[1].Track)
	}
	if all[0].SemesterPhase == "" {
		t.Error("the instance arrived without its semester's phase, which every write to it " +
			"is judged against")
	}

	other, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code, Programme: storetest.FixtureProgrammeB,
	})
	if err != nil {
		t.Fatalf("cannot read the other programme's demand: %v", err)
	}
	if len(other) != 0 {
		t.Errorf("the other programme's demand holds %d instances, want none", len(other))
	}

	byModule, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code, Module: f.withoutHours,
	})
	if err != nil {
		t.Fatalf("cannot read the demand of one module: %v", err)
	}
	if len(byModule) != 0 {
		t.Errorf("filtering by a module nobody declared gave %d instances", len(byModule))
	}
}

func partOfKind(t *testing.T, instance *domain.CourseInstance, kind domain.InstancePartKind) domain.InstancePart {
	t.Helper()

	for _, p := range instance.Parts {
		if p.Kind == kind {
			return p
		}
	}
	t.Fatalf("the instance holds no %s", kind)
	return domain.InstancePart{}
}

// No instance from a guess. A module nobody has confirmed the split of is refused — by the single
// declaration and by the planning sheet alike — and nothing is written. Taken back on 2026-10-16
// after a "je nach Fach" module was planned as 2 × OTHER 4 + 2 × EXERCISE 2 = 12 hours instead of 6.
func TestAnInstanceNeedsAConfirmedSplit(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// The second fixture module — four hours, lecture plus exercise — and nobody has stated how
	// they divide. There is a proposal, and it is not enough.
	unsplit := moduleID(t, f.schema, storetest.FixtureModuleDutyDiffers)

	_, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ModuleID:    unsplit,
		ProgrammeID: f.programme,
	})
	if !errors.Is(err, domain.ErrModuleNotDecomposed) {
		t.Fatalf("declaring without a confirmed split gave %v, want ErrModuleNotDecomposed", err)
	}

	plan, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(unsplit, track("", 2))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("planning gave %v", err)
	}
	if len(plan.Created) != 0 || len(plan.Refused) != 1 ||
		plan.Refused[0].Code != "MODULE_NOT_DECOMPOSED" {
		t.Fatalf("planning created %d and refused %+v, want one MODULE_NOT_DECOMPOSED",
			len(plan.Created), plan.Refused)
	}

	var instances int
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT count(*) FROM course_instance WHERE module_id = $1`, unsplit).Scan(&instances); err != nil {
		t.Fatalf("cannot count the instances: %v", err)
	}
	if instances != 0 {
		t.Fatalf("%d instance(s) of an unconfirmed module were written", instances)
	}

	// Confirming the proposal is the repair, and then the parts are exactly the confirmed split.
	confirmed := confirmedModuleID(t, f.schema, storetest.FixtureModuleDutyDiffers)
	instance, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ModuleID:    confirmed,
		ProgrammeID: f.programme,
	})
	if err != nil {
		t.Fatalf("declaring after confirming gave %v", err)
	}
	if got := kinds(instance.Parts); len(got) != 2 ||
		got[0] != domain.PartKindLecture || got[1] != domain.PartKindExercise {
		t.Fatalf("the instance holds %v, want the confirmed lecture and exercise", got)
	}
}

// planEntry is the shorthand the reconciliation tests read in.
func planEntry(moduleID uuid.UUID, tracks ...domain.DemandTrack) domain.DemandEntry {
	return domain.DemandEntry{ModuleID: moduleID, Tracks: tracks}
}

func track(letter string, groups int) domain.DemandTrack {
	return domain.DemandTrack{Track: letter, Groups: groups}
}

// The four directions of the reconciliation, in the order somebody actually does them: declare a
// module, give it a second cohort, give the cohorts different numbers of groups, take one away.
func TestPlanningReconcilesAWholeScreen(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// One module, one cohort, two laboratory groups.
	plan, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("", 2))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("planning gave %v", err)
	}
	if len(plan.Created) != 1 || len(plan.Withdrawn) != 0 {
		t.Fatalf("the first plan reports %+v, want one instance created", plan)
	}

	instances := f.instances(t)
	if len(instances) != 1 {
		t.Fatalf("the semester holds %d instances, want 1", len(instances))
	}
	if got := len(instances[0].Parts); got != 3 {
		t.Errorf("the cohort holds %d parts, want a lecture and two laboratory groups", got)
	}

	// A second cohort, and the first one gets its letter in the same act — the instance that was
	// there is renamed rather than withdrawn and rebuilt.
	before := instances[0].ID
	plan, err = f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 3), track("B", 2))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("planning the second cohort gave %v", err)
	}
	if len(plan.Created) != 1 || len(plan.Withdrawn) != 0 {
		t.Errorf("adding a cohort reports %+v, want one created and none withdrawn — the first "+
			"cohort is renamed, not replaced", plan)
	}

	instances = f.instances(t)
	if len(instances) != 2 {
		t.Fatalf("the module runs in %d cohorts, want 2", len(instances))
	}
	if instances[0].ID != before {
		t.Errorf("the original instance was replaced instead of renamed — its parts and, later, " +
			"the wishes on them would have gone with it")
	}
	if instances[0].Track != "A" || instances[1].Track != "B" {
		t.Fatalf("the cohorts are %q and %q, want A and B", instances[0].Track, instances[1].Track)
	}
	// Different numbers of groups per cohort, which is the case the table has to allow: one
	// lecture and three laboratories against one lecture and two.
	if got := len(instances[0].Parts); got != 4 {
		t.Errorf("cohort A holds %d parts, want a lecture and three groups", got)
	}
	if got := len(instances[1].Parts); got != 3 {
		t.Errorf("cohort B holds %d parts, want a lecture and two groups", got)
	}

	// Back to one cohort: B goes, A stays and keeps its letter.
	plan, err = f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("planning back to one cohort gave %v", err)
	}
	if len(plan.Withdrawn) != 1 || plan.Withdrawn[0].Track != "B" {
		t.Errorf("reducing the cohorts reports %+v, want B withdrawn", plan.Withdrawn)
	}
	if len(plan.Changed) == 0 {
		t.Error("the group count went from three to one and nothing was reported")
	}

	instances = f.instances(t)
	if len(instances) != 1 || len(instances[0].Parts) != 2 {
		t.Fatalf("what is left is %d instance(s) with %d parts, want one with a lecture and one "+
			"group", len(instances), len(instances[0].Parts))
	}

	// And the module named nowhere in the plan is not touched by any of this.
	if plan.Empty() {
		t.Error("a plan that withdrew a cohort reports itself as empty")
	}
	if !plan.Destructive() {
		t.Error("a plan that withdrew a cohort does not report itself as destructive")
	}
}

// An umbrella module — the seminar the catalogue holds once and the faculty runs fourteen times
// a semester — is planned as one cohort per seminar. Nothing below the service may bound that
// more tightly than the service does, or the plan is refused half-way by a constraint.
func TestPlanningAnUmbrellaModuleAsFourteenCohorts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)

	tracks := make([]domain.DemandTrack, 14)
	for i := range tracks {
		tracks[i] = track(string(rune('A'+i)), 0)
	}
	plan, err := f.demand.PlanDemand(t.Context(), f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, tracks...)}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("planning fourteen cohorts gave %v", err)
	}
	if len(plan.Created) != 14 {
		t.Errorf("the plan reports %d instances created, want 14", len(plan.Created))
	}

	instances := f.instances(t)
	if len(instances) != 14 {
		t.Fatalf("the module runs in %d cohorts, want 14", len(instances))
	}
	if instances[0].Track != "A" || instances[13].Track != "N" {
		t.Errorf("the cohorts run from %q to %q, want A to N", instances[0].Track, instances[13].Track)
	}
}

// The property the interface's filters rest on: what is not on the screen is not in the plan, and
// what is not in the plan is not touched.
func TestPlanningLeavesUnnamedModulesAlone(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	other := confirmedModuleID(t, f.schema, storetest.FixtureModuleDutyDiffers)

	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme, []domain.DemandEntry{
		planEntry(f.module, track("", 1)),
		planEntry(other, track("", 1)),
	}, uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}

	// A second save that mentions only one of them — the other must survive it untouched, the
	// way a filtered screen leaves the rest of the catalogue alone.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("", 2))}, uuid.Nil, false); err != nil {
		t.Fatalf("the second plan gave %v", err)
	}

	if got := len(f.instances(t)); got != 2 {
		t.Errorf("%d instances survive, want 2 — a plan that does not name a module must not "+
			"withdraw it", got)
	}
}

// A tick taken away is shown before it is acted on, so the preview has to be exactly what the
// save would do — and it has to leave nothing behind.
func TestADryRunReportsEverythingAndWritesNothing(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 2), track("B", 2))},
		uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}

	dry, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module)}, uuid.Nil, true)
	if err != nil {
		t.Fatalf("the dry run gave %v", err)
	}
	if !dry.DryRun || len(dry.Withdrawn) != 2 {
		t.Fatalf("the dry run reports %+v, want both cohorts as withdrawn", dry)
	}

	if got := len(f.instances(t)); got != 2 {
		t.Errorf("%d instances survive the dry run, want both — a preview that writes is not a "+
			"preview", got)
	}
}

// What a "group" multiplies, and where it multiplies nothing.
//
// The figure applies to the practical unit of the split — the laboratory, the exercise, and yes
// the seminar of a module that is nothing else, because those do run in parallel groups. A module
// that is nothing but a lecture has no such unit, and there the figure has to be without effect
// rather than an error: a screen sending a uniform 2 for every row must not fail on it, and
// parallel lectures are not what anybody means.
func TestGroupsMultiplyThePracticalUnitAndNothingElse(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	seminar := confirmedModuleID(t, f.schema, storetest.FixtureModuleTwoSlots)
	lectureOnly := confirmedModuleID(t, f.schema, storetest.FixtureModuleWithoutName)

	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme, []domain.DemandEntry{
		planEntry(seminar, track("", 3)),
		planEntry(lectureOnly, track("", 3)),
	}, uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}

	seminarParts := f.partsOf(t, seminar)
	if len(seminarParts) != 3 {
		t.Errorf("the seminar holds %d parts, want three parallel seminar groups",
			len(seminarParts))
	}
	for _, p := range seminarParts {
		if p.Kind != domain.PartKindSeminar {
			t.Errorf("a seminar group came out as %s", p.Kind)
		}
	}

	lectureParts := f.partsOf(t, lectureOnly)
	if len(lectureParts) != 1 || lectureParts[0].Kind != domain.PartKindLecture {
		t.Errorf("the lecture-only module holds %v, want one lecture — a number of groups has "+
			"nothing to multiply there", kinds(lectureParts))
	}
}

// A shared lecture serves the cohort that appears beside it, so the new one must not get a
// lecture of its own — the same rule duplicating an instance follows, applied where a plan
// creates one.
func TestPlanningDoesNotGiveANewCohortAnAlreadySharedLecture(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	first := f.declare(t, "A")
	second, err := f.demand.DuplicateCourseInstance(ctx, first.ID, "B", "", uuid.Nil)
	if err != nil {
		t.Fatalf("cannot declare the second cohort: %v", err)
	}
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx,
		partOfKind(t, first, domain.PartKindLecture).ID); err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}
	if err := f.demand.DeleteCourseInstance(ctx, second.ID); err != nil {
		t.Fatalf("cannot withdraw the second cohort: %v", err)
	}

	// And now a plan brings the second cohort back.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1), track("B", 1))},
		uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}

	instances := f.instances(t)
	if len(instances) != 2 {
		t.Fatalf("the module runs in %d cohorts, want 2", len(instances))
	}
	back := instances[1]
	for _, p := range back.Parts {
		if p.Kind == domain.PartKindLecture {
			t.Errorf("the new cohort holds a lecture of its own while the sibling's is held for " +
				"everybody — that is the same teaching counted twice")
		}
	}
	if len(back.BorrowedParts) != 1 {
		t.Errorf("the new cohort borrows %d part(s), want the shared lecture",
			len(back.BorrowedParts))
	}
}

// A plan over rows that were not made by a plan.
//
// The demand of a real installation is not only what this table wrote: cohorts declared one by
// one, a lecture shared across them, a part added by hand, a module whose split somebody cleared
// afterwards. Reconciling *that* is the case a fixture built by the reconciliation itself never
// reaches — and the one a person meets on the day they open the screen for a semester somebody
// else started.
//
// What this asserts is not a particular outcome for each row. It is that no arrangement of them
// costs more than its own row: the plan comes back, the other rows are applied, and whatever
// could not be done is named.
func TestPlanningReconcilesWhatOtherPathsLeftBehind(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// One module, declared as two cohorts the old way — the second by duplication — with the
	// lecture shared and an extra group added by hand.
	first := f.declare(t, "")
	second, err := f.demand.DuplicateCourseInstance(ctx, first.ID, "A", "", uuid.Nil)
	if err != nil {
		t.Fatalf("cannot duplicate: %v", err)
	}
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx,
		partOfKind(t, first, domain.PartKindLecture).ID); err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}
	hours := 2.0
	if _, err := f.demand.AddInstancePart(ctx, second.ID, domain.PartKindExercise, &hours); err != nil {
		t.Fatalf("cannot add a part by hand: %v", err)
	}

	// A second module whose split somebody cleared after declaring it.
	other := confirmedModuleID(t, f.schema, storetest.FixtureModuleDutyDiffers)
	if _, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID: f.semester.ID, ModuleID: other, ProgrammeID: f.programme,
	}); err != nil {
		t.Fatalf("cannot declare the second module: %v", err)
	}
	if _, err := f.schema.Pool.Exec(ctx,
		`DELETE FROM module_component WHERE module_id = $1`, other); err != nil {
		t.Fatalf("cannot clear the split: %v", err)
	}

	// And now the screen saves: the first module in two cohorts with two groups each, the second
	// as it is, and a module that does not exist at all — which is what a load from a moment ago
	// and a deletion in between look like from here.
	plan, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme, []domain.DemandEntry{
		planEntry(f.module, track("", 2), track("A", 2)),
		planEntry(other, track("", 1)),
		planEntry(uuid.New(), track("", 1)),
	}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("planning over a demand somebody else built gave %v — one awkward row must "+
			"cost its own row and not the screen", err)
	}

	if len(plan.Refused) != 1 || plan.Refused[0].Code != "MODULE_NOT_FOUND" {
		t.Errorf("the plan refuses %+v, want the module that is not there", plan.Refused)
	}

	// The shared lecture is still shared, and still counted once.
	instances := f.instances(t)
	var shared int
	for _, instance := range instances {
		for _, p := range instance.Parts {
			if p.SharedAcrossTracks {
				shared++
			}
		}
	}
	if shared != 1 {
		t.Errorf("%d shared parts after the plan, want the one that was there", shared)
	}
}

// The first thing anybody plans in a semester nobody has touched.
//
// This is the case that failed in production, and it failed at the one place where a preview and
// a write differ: the preview must not record the semester, so it used to be handed no semester
// at all — and wrote instances pointing at nothing. A foreign key said so, and the person got
// "Das hat nicht geklappt."
//
// Both halves are asserted here, because they are one property seen from two sides: the dry run
// reports what would happen and leaves no row behind, and the save does the same thing and keeps
// it.
func TestPlanningTheFirstDemandOfAnUntouchedSemester(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// A semester with no row at all: nobody has decided anything about it.
	const untouched = "2033-WS"
	if recorded(t, f.schema, untouched) {
		t.Fatalf("%s is already recorded — this test is about a semester that is not", untouched)
	}

	entries := []domain.DemandEntry{planEntry(f.module, track("", 2))}

	dry, err := f.demand.PlanDemand(ctx, untouched, f.programme, entries, uuid.Nil, true)
	if err != nil {
		t.Fatalf("the dry run gave %v", err)
	}
	if len(dry.Created) != 1 {
		t.Errorf("the dry run reports %+v, want the one cohort it would declare", dry.Created)
	}
	if recorded(t, f.schema, untouched) {
		t.Error("the dry run recorded the semester — the row is the record of a decision, and " +
			"looking is not one")
	}

	if _, err := f.demand.PlanDemand(ctx, untouched, f.programme, entries, uuid.Nil, false); err != nil {
		t.Fatalf("the save gave %v", err)
	}
	if !recorded(t, f.schema, untouched) {
		t.Error("the save did not record the semester it planned in")
	}

	instances, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: untouched, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("cannot read the demand: %v", err)
	}
	if len(instances) != 1 || len(instances[0].Parts) != 3 {
		t.Fatalf("the semester holds %d instance(s), want one with a lecture and two groups",
			len(instances))
	}
}

func recorded(t *testing.T, s *storetest.Schema, code string) bool {
	t.Helper()

	var exists bool
	if err := s.Pool.QueryRow(t.Context(),
		`SELECT EXISTS (SELECT 1 FROM semester WHERE code = $1)`, code).Scan(&exists); err != nil {
		t.Fatalf("cannot look for the semester: %v", err)
	}
	return exists
}

// A programme may declare a module that is at home somewhere else.
//
// The identity of an instance names a programme and a module and says nothing about the two
// belonging together — and that is deliberate rather than an omission. Modules are borrowed
// across programmes and across faculties; the difference between where a module is at home and
// who declares it *is* the dean's office's import/export figure, so a schema that refused the
// case would refuse the thing it exists to measure. It is also the escape hatch the faculty
// needs: a module that has to be offered and is not in this programme's catalogue.
//
// Written down as a test because nothing else says it. There is no constraint to read, no
// comment on a WHERE clause — the rule is the absence of a predicate, and an absence is what
// somebody adds back while tidying up.
func TestAModuleOfAnotherProgrammeCanBeDeclared(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// Its home is PZ; the demand is PA's.
	foreign := confirmedModuleID(t, f.schema, storetest.FixtureModuleOfProgrammeZ)

	instance, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ProgrammeID: f.programme,
		ModuleID:    foreign,
	})
	if err != nil {
		t.Fatalf("declaring a module of another programme: %v", err)
	}
	if instance.Programme.Code != storetest.FixtureProgrammeA || instance.Module.ID != foreign {
		t.Errorf("the instance is %s's offering of %s, want PA's demand for PZ's module",
			instance.Programme.Code, instance.Module.Name)
	}
	if instance.Module.HomeProgramme.Code != storetest.FixtureProgrammeZ {
		t.Errorf("the module's home is %s, so this test is no longer about a foreign one",
			instance.Module.HomeProgramme.Code)
	}
	if len(instance.Parts) == 0 {
		t.Error("the instance has no parts — it was built from neither a split nor a proposal")
	}

	// And it comes back on the programme's own demand, which is the half that makes it usable:
	// a row nobody can see is a row nobody can take back.
	held, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code,
		Programme:    storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("reading the demand: %v", err)
	}
	found := false
	for _, i := range held {
		if i.Module.ID == foreign {
			found = true
		}
	}
	if !found {
		t.Error("the foreign module is not in the programme's demand")
	}
}

// declareSeparatelyIn declares a cohort that holds its own teaching, whatever else is planned.
//
// Declaring beside another programme's declaration of the same module now holds the two together —
// that is the rule. Every test about the *manual* way in needs the other state, and getting there
// is the same two steps a lead takes: declare, then plan separately.
func (f demandFixture) declareSeparatelyIn(t *testing.T, programme, track string) *domain.CourseInstance {
	t.Helper()

	instance := f.declareIn(t, programme, track)
	if instance.CoveredBy == nil {
		return instance
	}

	released, err := f.demand.ReleaseInstanceCoverage(t.Context(), instance.ID)
	if err != nil {
		t.Fatalf("cannot plan %s separately: %v", programme, err)
	}
	return released
}

// declareIn declares the fixture's ordinary module for a named programme and cohort.
//
// The coverage tests need two programmes' demand for one module, which is the case the whole
// mechanism is about and the one the plain declare helper cannot express.
func (f demandFixture) declareIn(t *testing.T, programme, track string) *domain.CourseInstance {
	t.Helper()

	instance, err := f.demand.CreateCourseInstance(t.Context(), domain.NewCourseInstance{
		SemesterID:  f.semester.ID,
		ModuleID:    f.module,
		ProgrammeID: programmeID(t, f.schema, programme),
		Track:       track,
	})
	if err != nil {
		t.Fatalf("cannot declare the instance for %s: %v", programme, err)
	}
	return instance
}

// The case the whole mechanism exists for: two programmes need the module and hold it once.
func TestAcceptingCoverageTakesTheGuestsParts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	// Both hold their own teaching until somebody says otherwise, which is the safe default:
	// coverage by accident would make the faculty's hours look smaller than they are.
	if len(guest.Parts) != 2 {
		t.Fatalf("the guest was declared with %d parts, want 2", len(guest.Parts))
	}
	before := host.TeachingHours() + guest.TeachingHours()
	if before != 8 {
		t.Fatalf("two cohorts of a 4-hour module cost %v hours, want 8", before)
	}

	asked, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false)
	if err != nil {
		t.Fatalf("cannot ask to be covered: %v", err)
	}

	// Asking changes nothing. That is the whole of the two-sided handshake: the other programme
	// has not agreed, so it still holds only its own event and this one still holds its own.
	if asked.CoveredBy == nil {
		t.Fatal("the request was not recorded")
	}
	if asked.CoveredBy.Accepted() {
		t.Error("a request counted as an agreement, which is one side deciding for two")
	}
	if len(asked.Parts) != 2 {
		t.Errorf("asking removed %d of the guest's parts; asking must change nothing",
			2-len(asked.Parts))
	}

	agreed, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil)
	if err != nil {
		t.Fatalf("cannot agree to cover: %v", err)
	}

	if !agreed.CoveredBy.Accepted() {
		t.Error("the agreement was not recorded")
	}
	if len(agreed.Parts) != 0 {
		t.Errorf("the covered cohort still holds %d parts of its own", len(agreed.Parts))
	}
	if got := agreed.TeachingHours(); got != 0 {
		t.Errorf("the covered cohort costs %v hours, want 0 — the event is held once and "+
			"costs once, at the programme that holds it", got)
	}

	// It attends the teaching it no longer owns, or its screen would show a cohort with nothing
	// at all and read as a planning mistake.
	if len(agreed.BorrowedParts) != 2 {
		t.Fatalf("the covered cohort borrows %d parts, want 2", len(agreed.BorrowedParts))
	}
	for _, b := range agreed.BorrowedParts {
		if b.FromProgramme != storetest.FixtureProgrammeA {
			t.Errorf("a borrowed part names programme %q, want %s",
				b.FromProgramme, storetest.FixtureProgrammeA)
		}
	}

	// And the faculty now spends half as much on this module, which is the point.
	after := 0.0
	for _, instance := range f.allInstances(t) {
		after += instance.TeachingHours()
	}
	if after != 4 {
		t.Errorf("one event held for two programmes costs the faculty %v hours, want 4", after)
	}
}

// allInstances is every programme's demand in the fixture's semester.
func (f demandFixture) allInstances(t *testing.T) []domain.CourseInstance {
	t.Helper()

	instances, err := f.demand.CourseInstances(t.Context(), domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code,
	})
	if err != nil {
		t.Fatalf("cannot read the demand: %v", err)
	}
	return instances
}

// The host's own screen has to show the agreement, or it exists only in the other programme's
// table and the lead who made it cannot find it again.
func TestAHostSeesTheDemandsItCovers(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask to be covered: %v", err)
	}

	read, err := f.demand.CourseInstanceByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("cannot read the host: %v", err)
	}
	if len(read.Covers) != 1 {
		t.Fatalf("the host shows %d covered demands, want 1 — an unanswered request is "+
			"exactly what this side needs to see", len(read.Covers))
	}
	if read.Covers[0].Accepted() {
		t.Error("an unanswered request reads as agreed on the host's side")
	}
	if got := read.Covers[0].Instance.Programme.Code; got != storetest.FixtureProgrammeB {
		t.Errorf("the covered demand belongs to %q, want %s", got, storetest.FixtureProgrammeB)
	}

	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); err != nil {
		t.Fatalf("cannot agree: %v", err)
	}
	read, err = f.demand.CourseInstanceByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("cannot re-read the host: %v", err)
	}
	if !read.Covers[0].Accepted() {
		t.Error("the agreement is not visible on the side that made it")
	}

	// The host keeps its own teaching throughout. Coverage takes parts from the guest, never
	// from the cohort that holds the event.
	if len(read.Parts) != 2 {
		t.Errorf("the host holds %d parts, want 2", len(read.Parts))
	}
}

// The transaction assertion, and the one that would pass against a fake.
//
// Agreeing removes the guest's parts. A part somebody already holds refuses to go, and then
// *nothing* happens — not the acceptance either, or the database would say the demand is covered
// while the cohort still holds its own teaching.
func TestAcceptingCoverageIsRefusedWhenAGuestPartIsAssigned(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask to be covered: %v", err)
	}

	// Somebody is already teaching one of the guest's parts.
	storetest.SeedPerson(t, f.schema, testdata.Eins, "LECTURER")
	if _, err := f.schema.Pool.Exec(ctx,
		`INSERT INTO assignment (instance_part_id, person_id) VALUES ($1, $2)`,
		guest.Parts[0].ID, testdata.Eins.ID()); err != nil {
		t.Fatalf("cannot fill a part of the guest: %v", err)
	}

	_, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil)
	if !errors.Is(err, domain.ErrPartAssigned) {
		t.Fatalf("agreeing over a staffed part answered %v, want ErrPartAssigned", err)
	}

	// Nothing moved. Both halves, because a half-written agreement is the state this is a
	// transaction to prevent.
	read, err := f.demand.CourseInstanceByID(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot re-read the guest: %v", err)
	}
	if read.CoveredBy.Accepted() {
		t.Error("the agreement was written even though the parts could not go — the cohort " +
			"now reads as covered while still holding its own teaching")
	}
	if len(read.Parts) != 2 {
		t.Errorf("the guest holds %d parts after a refused agreement, want 2", len(read.Parts))
	}
}

// The inverse has to exist and has to be as easy, because coverage is a judgement that gets
// revised — the colleague who was going to hold it for both is on sabbatical.
func TestReleasingCoverageGivesTheGuestItsTeachingBack(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}
	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); err != nil {
		t.Fatalf("cannot agree: %v", err)
	}

	released, err := f.demand.ReleaseInstanceCoverage(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot end the coverage: %v", err)
	}
	if released.CoveredBy != nil {
		t.Error("the link survived the release")
	}

	// One part per unit of the module's split. What does NOT come back is the number of
	// laboratory groups: the split states one unit per kind, and the multiplicity was a planning
	// decision that went with the parts. Inventing three groups because there were three before
	// would be inventing teaching.
	if got := kinds(released.Parts); len(got) != 2 {
		t.Fatalf("the cohort got %v back, want a lecture and a laboratory", got)
	}
	if got := released.TeachingHours(); got != 4 {
		t.Errorf("the cohort costs %v hours again, want 4", got)
	}
	if len(released.BorrowedParts) != 0 {
		t.Errorf("it still borrows %d parts after holding its own again",
			len(released.BorrowedParts))
	}
}

// Ending a request nobody answered is the same operation, and it must not hand out teaching the
// cohort never stopped holding.
func TestReleasingAnUnansweredRequestChangesNoParts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}

	released, err := f.demand.ReleaseInstanceCoverage(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot withdraw the request: %v", err)
	}
	if released.CoveredBy != nil {
		t.Error("the request survived being withdrawn")
	}
	if len(released.Parts) != 2 {
		t.Errorf("withdrawing a request left the cohort with %d parts, want the 2 it never "+
			"stopped holding", len(released.Parts))
	}
}

// The refusals, each named so the caller can act on it.
func TestCoverageRefusalsNameWhatIsWrong(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	sibling := f.declareIn(t, storetest.FixtureProgrammeA, "B")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, host.ID, host.ID, uuid.Nil, false); !errors.Is(
		err, domain.ErrCoverageSelf) {
		t.Errorf("covering itself answered %v, want ErrCoverageSelf", err)
	}

	// The same programme is what the shared lecture across parallel cohorts is for, and the
	// refusal says so rather than leaving somebody to guess.
	if _, err := f.demand.RequestInstanceCoverage(ctx, sibling.ID, host.ID, uuid.Nil, false); !errors.Is(
		err, domain.ErrCoverageSameProgramme) {
		t.Errorf("coverage inside one programme answered %v, want ErrCoverageSameProgramme", err)
	}

	// Accepting and releasing need a request to act on.
	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); !errors.Is(
		err, domain.ErrCoverageNotRequested) {
		t.Errorf("agreeing with no request answered %v, want ErrCoverageNotRequested", err)
	}
	if _, err := f.demand.ReleaseInstanceCoverage(ctx, guest.ID); !errors.Is(
		err, domain.ErrCoverageNotRequested) {
		t.Errorf("ending nothing answered %v, want ErrCoverageNotRequested", err)
	}

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}

	// Pointing a standing request somewhere else is ending it and asking again, which is two
	// decisions and reads as two.
	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, sibling.ID, uuid.Nil, false); !errors.Is(
		err, domain.ErrCoverageAlreadySet) {
		t.Errorf("re-pointing a request answered %v, want ErrCoverageAlreadySet", err)
	}

	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); err != nil {
		t.Fatalf("cannot agree: %v", err)
	}
	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); !errors.Is(
		err, domain.ErrCoverageAlreadyAccepted) {
		t.Errorf("agreeing twice answered %v, want ErrCoverageAlreadyAccepted", err)
	}
}

// A covered cohort holds no teaching, and every path that could hand it some has to say so rather
// than quietly obliging. These are the regressions this feature risks.
func TestNothingGivesACoveredCohortTeachingBack(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}
	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); err != nil {
		t.Fatalf("cannot agree: %v", err)
	}

	hours := 2.0
	if _, err := f.demand.AddInstancePart(ctx, guest.ID, domain.PartKindLab, &hours); !errors.Is(
		err, domain.ErrInstanceCovered) {
		t.Errorf("adding a part to a covered cohort answered %v, want ErrInstanceCovered", err)
	}

	// Duplicating would produce a second cohort with no teaching and no explanation — the row
	// this whole mechanism exists to prevent.
	if _, err := f.demand.DuplicateCourseInstance(ctx, guest.ID, "B", "", uuid.Nil); !errors.Is(
		err, domain.ErrInstanceCovered) {
		t.Errorf("duplicating a covered cohort answered %v, want ErrInstanceCovered", err)
	}

	// The holder, on the other hand, may now be withdrawn: it hands the teaching over rather than
	// being refused. Asserted in full by TestWithdrawingTheHolderHandsTheTeachingOver; here only
	// that it is no longer a refusal, since that is what this test used to say.
	if err := f.demand.DeleteCourseInstance(ctx, host.ID); err != nil {
		t.Errorf("withdrawing the holder answered %v, want it to hand the teaching over", err)
	}
}

// The worst of the regressions, because it is silent: planDemand sends a group count for the
// cohort, the covered cohort holds no practical parts, and the reconciliation would helpfully
// insert some.
func TestPlanningDoesNotGiveACoveredCohortItsPartsBack(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}
	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); err != nil {
		t.Fatalf("cannot agree: %v", err)
	}

	plan, err := f.demand.PlanDemand(ctx, f.semester.Code,
		programmeID(t, f.schema, storetest.FixtureProgrammeB),
		[]domain.DemandEntry{planEntry(f.module, track("", 3))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("cannot plan the covered programme's demand: %v", err)
	}

	read, err := f.demand.CourseInstanceByID(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot re-read the guest: %v", err)
	}
	if len(read.Parts) != 0 {
		t.Errorf("planning gave the covered cohort %d parts back — the joint event's "+
			"laboratories now count twice", len(read.Parts))
	}

	// Reported, not skipped: somebody moved a stepper and is owed an answer.
	var told bool
	for _, r := range plan.Refused {
		if r.Code == "INSTANCE_COVERED" {
			told = true
		}
	}
	if !told {
		t.Error("planning silently ignored the group count for a covered cohort; a save that " +
			"does nothing and says nothing reads as a save that did not stick")
	}
}

// A copy carries the request and never the agreement: the other programme's lead agreed about
// *that* semester, and an agreement carried forward is a decision nobody made.
func TestCopyingASemesterAsksToBeCoveredAgain(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}
	if _, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil); err != nil {
		t.Fatalf("cannot agree: %v", err)
	}

	// The holding programme's demand has to exist in the target first, or there is nothing to
	// point at — which is the other half of this rule and is counted separately.
	hostCounts, err := f.demand.CopyDemand(ctx, f.semester, f.previous,
		programmeID(t, f.schema, storetest.FixtureProgrammeA), uuid.Nil)
	if err != nil {
		t.Fatalf("cannot copy the holding programme's demand: %v", err)
	}
	if hostCounts.Created == 0 {
		t.Fatal("the holding programme's demand was not copied")
	}

	counts, err := f.demand.CopyDemand(ctx, f.semester, f.previous,
		programmeID(t, f.schema, storetest.FixtureProgrammeB), uuid.Nil)
	if err != nil {
		t.Fatalf("cannot copy the covered programme's demand: %v", err)
	}
	if counts.CoverageRequested != 1 {
		t.Errorf("the copy asked to be covered %d times, want 1", counts.CoverageRequested)
	}

	copied, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.previous.Code, Programme: storetest.FixtureProgrammeB,
	})
	if err != nil {
		t.Fatalf("cannot read the copied demand: %v", err)
	}
	if len(copied) != 1 {
		t.Fatalf("the copy produced %d instances, want 1", len(copied))
	}
	if copied[0].CoveredBy == nil {
		t.Fatal("the copied cohort asks nobody to cover it, so its teaching silently reappeared")
	}
	if copied[0].CoveredBy.Accepted() {
		t.Error("the copy carried the agreement forward — that is the other programme's " +
			"decision about a semester nobody has planned yet")
	}
}

// The rule the faculty asked for: two programmes that need the same module hold it once, without
// anybody arranging it.
func TestPlanningTheSameModuleTwiceHoldsItOnce(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	if host.CoveredBy != nil {
		t.Fatal("the first declaration was held by somebody; there was nobody to hold it")
	}
	if len(host.Parts) != 2 {
		t.Fatalf("the first declaration holds %d parts, want 2", len(host.Parts))
	}

	// The second one is held with the first from the moment it is declared. Nobody asked, nobody
	// agreed, and nothing was taken from anybody: the cohort never had parts to lose.
	guest := f.declareIn(t, storetest.FixtureProgrammeB, "")
	if guest.CoveredBy == nil {
		t.Fatal("declaring beside another programme's declaration did not hold the two together")
	}
	if got := guest.CoveredBy.Instance.Programme.Code; got != storetest.FixtureProgrammeA {
		t.Errorf("it is held by %q, want %s", got, storetest.FixtureProgrammeA)
	}
	if !guest.CoveredBy.Accepted() {
		t.Error("the coupling is pending; declaring beside another programme is one act, not two")
	}
	if len(guest.Parts) != 0 {
		t.Errorf("the held cohort holds %d parts of its own", len(guest.Parts))
	}
	if got := guest.TeachingHours(); got != 0 {
		t.Errorf("the held cohort costs %v hours, want 0", got)
	}
	if len(guest.BorrowedParts) != 2 {
		t.Errorf("it attends %d parts, want the 2 the other programme holds",
			len(guest.BorrowedParts))
	}

	// The number this exists for.
	var total float64
	for _, instance := range f.allInstances(t) {
		total += instance.TeachingHours()
	}
	if total != 4 {
		t.Errorf("two programmes' demand for one 4-hour module costs %v hours, want 4", total)
	}
}

// Whoever planned first holds it — which is the order the leads themselves experience.
func TestTheFirstToPlanHoldsTheEvent(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)

	// B first this time, so the answer cannot come from the programme codes.
	first := f.declareIn(t, storetest.FixtureProgrammeB, "")
	second := f.declareIn(t, storetest.FixtureProgrammeA, "")

	if first.CoveredBy != nil {
		t.Error("the programme that planned first was made a guest of the one that came second")
	}
	if second.CoveredBy == nil {
		t.Fatal("the second declaration holds its own teaching")
	}
	if got := second.CoveredBy.Instance.Programme.Code; got != storetest.FixtureProgrammeB {
		t.Errorf("it is held by %q, want %s — whoever planned first holds",
			got, storetest.FixtureProgrammeB)
	}
}

// A second cohort of one programme holds its own, and that is the rule rather than a limitation.
//
// A covered cohort is that programme's whole participation in the module: it holds nothing and
// attends what is held elsewhere. Two of them side by side would mean two cohorts sitting in one
// event — and a programme that runs two cohorts runs them because one does not fit.
func TestASecondCohortOfTheSameProgrammeHoldsItsOwn(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)

	f.declareIn(t, storetest.FixtureProgrammeA, "")
	firstOfB := f.declareIn(t, storetest.FixtureProgrammeB, "A")
	secondOfB := f.declareIn(t, storetest.FixtureProgrammeB, "B")

	if firstOfB.CoveredBy == nil {
		t.Fatal("the first cohort of the second programme was not held with the other event")
	}
	if secondOfB.CoveredBy != nil {
		t.Error("both cohorts of one programme were held by one event — two cohorts exist " +
			"because one does not fit")
	}
	// And it is a proper cohort rather than an empty row: the partial unique index refuses the
	// second coupling, and the store falls back to teaching of its own rather than letting that
	// refusal surface as a unique violation out of a save.
	if len(secondOfB.Parts) != 2 {
		t.Errorf("the second cohort holds %d parts, want the 2 of the module's split",
			len(secondOfB.Parts))
	}
}

// The other way in keeps its handshake, and that is the point of keeping it.
//
// Declaring a fresh cohort beside another programme's takes nothing from anybody. Pointing a
// cohort that already holds parts — and possibly an assignment — at somebody else's event is a
// larger act, so the other programme still answers for it.
func TestCouplingAnExistingCohortStillNeedsTheOtherProgramme(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if len(guest.Parts) != 2 {
		t.Fatalf("the separately planned cohort holds %d parts, want 2", len(guest.Parts))
	}

	asked, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, host.ID, uuid.Nil, false)
	if err != nil {
		t.Fatalf("cannot ask: %v", err)
	}
	if asked.CoveredBy.Accepted() {
		t.Error("asking about an existing cohort counted as agreeing")
	}
	if len(asked.Parts) != 2 {
		t.Errorf("asking removed teaching the other programme has not agreed to hold yet")
	}
}

// A copy reproduces the arrangement of the semester it copies from and invents none.
//
// The automatic coupling is deliberately not folded into the insert both paths share: a copy that
// coupled because some other programme happens to have declared the module in the target semester
// would be making a decision nobody pressed a button for.
func TestCopyingDoesNotInventACoupling(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// Two programmes, planned separately on purpose, in the semester being copied from.
	f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")
	if guest.CoveredBy != nil {
		t.Fatal("the fixture did not manage to plan the two separately")
	}

	// The holding programme's demand reaches the target semester first, so a coupling would have
	// something to attach to if the copy invented one.
	if _, err := f.demand.CopyDemand(ctx, f.semester, f.previous,
		programmeID(t, f.schema, storetest.FixtureProgrammeA), uuid.Nil); err != nil {
		t.Fatalf("cannot copy the first programme: %v", err)
	}
	if _, err := f.demand.CopyDemand(ctx, f.semester, f.previous,
		programmeID(t, f.schema, storetest.FixtureProgrammeB), uuid.Nil); err != nil {
		t.Fatalf("cannot copy the second programme: %v", err)
	}

	copied, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.previous.Code, Programme: storetest.FixtureProgrammeB,
	})
	if err != nil {
		t.Fatalf("cannot read the copied demand: %v", err)
	}
	if len(copied) != 1 {
		t.Fatalf("the copy produced %d instances, want 1", len(copied))
	}
	if copied[0].CoveredBy != nil {
		t.Error("the copy coupled two cohorts that were planned separately — a copy reproduces " +
			"an arrangement, it does not make one")
	}
	if len(copied[0].Parts) != 2 {
		t.Errorf("the copied cohort holds %d parts, want the 2 it held", len(copied[0].Parts))
	}
}

// The save that couples a cohort must not also report it as impossible.
func TestAFreshlyCoupledCohortIsNotAlsoReportedAsRefused(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	f.declareIn(t, storetest.FixtureProgrammeA, "")

	// The second programme plans the module from its own table, groups and all — which is what a
	// lead actually does, and which sends a group count for a cohort that will hold no groups.
	plan, err := f.demand.PlanDemand(ctx, f.semester.Code,
		programmeID(t, f.schema, storetest.FixtureProgrammeB),
		[]domain.DemandEntry{planEntry(f.module, track("", 2))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("cannot plan: %v", err)
	}

	if len(plan.Coupled) != 1 {
		t.Fatalf("the plan reports %d coupled cohorts, want 1 — a cohort that arrives holding "+
			"nothing is the row this mechanism exists to explain", len(plan.Coupled))
	}
	// Named, like every other bucket. A report line that says "1 gemeinsam geplant" without
	// saying which module is a line nobody can act on.
	if plan.Coupled[0].ModuleName == "" {
		t.Error("the coupled cohort has no module name; nameModules skipped the bucket")
	}
	for _, r := range plan.Refused {
		if r.Code == "INSTANCE_COVERED" {
			t.Error("the same save reported the cohort as created and as impossible")
		}
	}
}

// Undoing a shared lecture must skip a sibling whose demand another programme holds.
//
// The loop that gives every sibling its own part back knew nothing about coverage. A covered
// sibling holds no teaching by construction, so handing it a lecture gives it parts of its own —
// the one cardinality no foreign key can refuse, and the state in which the joint event is
// counted twice in a figure that looks entirely reasonable.
//
// The set-up is fiddly because the bug is: SiblingInstanceIDs joins on the *same* programme, so a
// guest from another programme is not a sibling at all and never was at risk. What is at risk is a
// second cohort of *this* programme that happens to be held elsewhere — which the partial unique
// index expressly allows, since it bounds coverage to one cohort per programme rather than
// forbidding the others.
//
// Theoretical while coupling was arranged by hand. Ordinary now that declaring beside another
// programme couples on the spot, which is what turned this from a note into a bug.
func TestSplittingDoesNotGiveACoveredSiblingItsOwnPart(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	// The other programme plans first, so it holds.
	other := f.declareIn(t, storetest.FixtureProgrammeB, "")

	// This programme's first cohort would be held with it; planned separately, so that it has a
	// lecture of its own to share.
	trackA := f.declareSeparatelyIn(t, storetest.FixtureProgrammeA, "A")

	// Its second cohort is held by the other programme — allowed, and the case at issue.
	trackB := f.declareIn(t, storetest.FixtureProgrammeA, "B")
	if trackB.CoveredBy == nil {
		t.Fatalf("the second cohort holds its own teaching; expected it to be held by %s",
			other.Programme.Code)
	}

	// One lecture for both cohorts of this programme.
	lecture := partOfKind(t, trackA, domain.PartKindLecture)
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot hold one lecture for both cohorts: %v", err)
	}

	// Undoing it hands every sibling its own lecture back — except the one that holds nothing.
	if _, err := f.demand.SplitInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot split the shared lecture: %v", err)
	}

	read, err := f.demand.CourseInstanceByID(ctx, trackB.ID)
	if err != nil {
		t.Fatalf("cannot re-read the held cohort: %v", err)
	}
	if len(read.Parts) != 0 {
		t.Errorf("the held cohort was given %d parts of its own — the joint event is now "+
			"counted twice", len(read.Parts))
	}
	if got := read.TeachingHours(); got != 0 {
		t.Errorf("the held cohort costs %v hours, want 0", got)
	}
}

// Withdrawing the cohort that holds a joint event hands the teaching to one that attends it.
//
// The assertion that matters is the assignment: the parts are *moved*, not rebuilt, so whoever was
// teaching the event still is. Rebuilding them from the module's split would lose that — and,
// because assignment references instance_part ON DELETE RESTRICT, would refuse the withdrawal
// outright the moment anybody was teaching it.
func TestWithdrawingTheHolderHandsTheTeachingOver(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareIn(t, storetest.FixtureProgrammeB, "")
	if guest.CoveredBy == nil {
		t.Fatal("the second declaration was not held with the first")
	}

	// A second laboratory group, so that the group count has something to survive.
	hours := 2.0
	if _, err := f.demand.AddInstancePart(ctx, host.ID, domain.PartKindLab, &hours); err != nil {
		t.Fatalf("cannot add a second group: %v", err)
	}
	held, err := f.demand.CourseInstanceByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("cannot re-read the holder: %v", err)
	}
	before := held.TeachingHours()

	// Somebody is teaching the lecture.
	storetest.SeedPerson(t, f.schema, testdata.Eins, "LECTURER")
	lecture := partOfKind(t, held, domain.PartKindLecture)
	if _, err := f.schema.Pool.Exec(ctx,
		`INSERT INTO assignment (instance_part_id, person_id) VALUES ($1, $2)`,
		lecture.ID, testdata.Eins.ID()); err != nil {
		t.Fatalf("cannot fill the lecture: %v", err)
	}

	if err := f.demand.DeleteCourseInstance(ctx, host.ID); err != nil {
		t.Fatalf("cannot withdraw the holder: %v", err)
	}

	took, err := f.demand.CourseInstanceByID(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot read the cohort that took over: %v", err)
	}
	if took == nil {
		t.Fatal("the withdrawal took the other programme's declaration with it")
	}
	if took.CoveredBy != nil {
		t.Error("the cohort that took the teaching over still reports being held elsewhere")
	}
	if got := took.TeachingHours(); got != before {
		t.Errorf("it holds %v hours, want the %v the withdrawn cohort held — the group count "+
			"goes with the teaching", got, before)
	}

	// The part kept its id, which is what kept the assignment.
	if got := partOfKind(t, took, domain.PartKindLecture); got.ID != lecture.ID {
		t.Errorf("the lecture was rebuilt rather than handed over (%v became %v)", lecture.ID, got.ID)
	}
	var assignee string
	if err := f.schema.Pool.QueryRow(ctx,
		`SELECT p.mail FROM assignment a JOIN person p ON p.id = a.person_id
		  WHERE a.instance_part_id = $1`, lecture.ID).Scan(&assignee); err != nil {
		t.Fatalf("the assignment did not survive the handover: %v", err)
	}
	if assignee != testdata.Eins.Mail {
		t.Errorf("the lecture is held by %s, want %s", assignee, testdata.Eins.Mail)
	}

	// And the faculty pays exactly what it paid before.
	var total float64
	for _, instance := range f.allInstances(t) {
		total += instance.TeachingHours()
	}
	if total != before {
		t.Errorf("the faculty now pays %v hours, want the %v it paid before the withdrawal",
			total, before)
	}
}

// With three programmes, the ones that keep attending are pointed at whoever took over.
func TestWithdrawingTheHolderRepointsTheOtherGuests(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	first := f.declareIn(t, storetest.FixtureProgrammeB, "")
	second := f.declareIn(t, storetest.FixtureProgrammeZ, "")
	if first.CoveredBy == nil || second.CoveredBy == nil {
		t.Fatal("the two later declarations were not held with the first")
	}

	if err := f.demand.DeleteCourseInstance(ctx, host.ID); err != nil {
		t.Fatalf("cannot withdraw the holder: %v", err)
	}

	took, err := f.demand.CourseInstanceByID(ctx, first.ID)
	if err != nil {
		t.Fatalf("cannot read the successor: %v", err)
	}
	if took.CoveredBy != nil {
		t.Fatal("the longest-standing guest did not take the teaching over")
	}

	still, err := f.demand.CourseInstanceByID(ctx, second.ID)
	if err != nil {
		t.Fatalf("cannot read the remaining guest: %v", err)
	}
	if still.CoveredBy == nil {
		t.Fatal("the remaining cohort was left holding nothing and attending nothing")
	}
	if got := still.CoveredBy.Instance.ID; got != first.ID {
		t.Errorf("it attends %v, want the cohort that took over (%v)", got, first.ID)
	}
	if len(still.BorrowedParts) == 0 {
		t.Error("it attends no parts after the handover")
	}
}

// What the withdrawing programme held for its *own* cohorts is given back before the rows leave.
//
// serves_sibling_tracks means "held for the other cohorts of my programme". Carried into another
// programme it would go on saying that there: the withdrawing programme's second cohort would
// silently lose the lecture it was attending, and the successor's cohorts would gain one they
// never had.
func TestPromotionGivesTheHoldersOwnSiblingsTheirTeachingBack(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	trackA := f.declareIn(t, storetest.FixtureProgrammeA, "A")
	trackB := f.declareIn(t, storetest.FixtureProgrammeA, "B")
	lecture := partOfKind(t, trackA, domain.PartKindLecture)
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot hold one lecture for both cohorts: %v", err)
	}

	guest := f.declareIn(t, storetest.FixtureProgrammeB, "")
	if guest.CoveredBy == nil {
		t.Fatal("the other programme was not held with this one")
	}

	if err := f.demand.DeleteCourseInstance(ctx, trackA.ID); err != nil {
		t.Fatalf("cannot withdraw the holder: %v", err)
	}

	// The withdrawing programme's own second cohort has its lecture back.
	sibling, err := f.demand.CourseInstanceByID(ctx, trackB.ID)
	if err != nil {
		t.Fatalf("cannot read the sibling cohort: %v", err)
	}
	if !hasKind(sibling.Parts, domain.PartKindLecture) {
		t.Error("the sibling lost the lecture it was attending — the flag went to another " +
			"programme and took the teaching with it")
	}

	// And the cohort that took over holds a lecture that is nobody else's.
	took, err := f.demand.CourseInstanceByID(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot read the successor: %v", err)
	}
	for _, p := range took.Parts {
		if p.SharedAcrossTracks {
			t.Error("the handed-over lecture still claims to be held for sibling cohorts, " +
				"which now means the wrong programme's")
		}
	}
}

// hasKind reports whether a cohort holds a part of this kind.
func hasKind(parts []domain.InstancePart, kind domain.InstancePartKind) bool {
	for _, p := range parts {
		if p.Kind == kind {
			return true
		}
	}
	return false
}

// A holder somebody has registered interest in is still refused, and nothing moves.
//
// The handover cannot rescue it: wish.course_instance_id is ON DELETE RESTRICT, so the delete
// fails and the whole transaction rolls back with it. The refusal stays opaque, because naming it
// would be the wish oracle db/queries/wish.sql exists to prevent.
func TestAHolderWithWishesIsStillRefusedAndNothingMoved(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	host := f.declareIn(t, storetest.FixtureProgrammeA, "")
	guest := f.declareIn(t, storetest.FixtureProgrammeB, "")

	storetest.SeedPerson(t, f.schema, testdata.Eins, "LECTURER")
	if _, err := f.schema.Pool.Exec(ctx,
		`INSERT INTO wish (course_instance_id, person_id, priority) VALUES ($1, $2, 2)`,
		host.ID, testdata.Eins.ID()); err != nil {
		t.Fatalf("cannot register interest: %v", err)
	}

	if err := f.demand.DeleteCourseInstance(ctx, host.ID); !errors.Is(err, domain.ErrInstanceInUse) {
		t.Fatalf("withdrawing answered %v, want ErrInstanceInUse", err)
	}

	// Nothing moved: the handover is in the same transaction as the delete.
	stillHeld, err := f.demand.CourseInstanceByID(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot re-read the guest: %v", err)
	}
	if stillHeld.CoveredBy == nil {
		t.Error("the refused withdrawal handed the teaching over anyway")
	}
	if len(stillHeld.Parts) != 0 {
		t.Errorf("the guest holds %d parts after a refused withdrawal", len(stillHeld.Parts))
	}
	held, err := f.demand.CourseInstanceByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("cannot re-read the holder: %v", err)
	}
	if len(held.Parts) == 0 {
		t.Error("the refused withdrawal gave the holder's teaching away")
	}
}

// The note beside a row follows its cohorts the way the cohort year does: stated once for the
// module, written to every cohort, kept when the plan says nothing about it, cleared by the empty
// string, and carried by a cohort that is added to the row, a duplicate, and a copy — so that the
// reason four cohorts exist does not vanish on the fifth.
func TestANoteBesideTheRowFollowsItsCohorts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	withNote := func(entry domain.DemandEntry, note string) domain.DemandEntry {
		entry.Note = &note
		return entry
	}
	notes := func() []string {
		t.Helper()
		out := []string{}
		for _, i := range f.instances(t) {
			out = append(out, i.Note)
		}
		return out
	}
	expect := func(want ...string) {
		t.Helper()
		got := notes()
		if len(got) != len(want) {
			t.Fatalf("the notes are %q, want %q", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("the notes are %q, want %q", got, want)
			}
		}
	}

	// Two cohorts, one sentence.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{withNote(planEntry(f.module, track("A", 1), track("B", 1)),
			"IF4 (alt) und IF2 (neu)")}, uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}
	expect("IF4 (alt) und IF2 (neu)", "IF4 (alt) und IF2 (neu)")

	// A plan that says nothing about the note leaves it, and a cohort added to the row arrives
	// with what its siblings carry rather than as the one without.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1), track("B", 1), track("C", 1))},
		uuid.Nil, false); err != nil {
		t.Fatalf("adding a cohort gave %v", err)
	}
	expect("IF4 (alt) und IF2 (neu)", "IF4 (alt) und IF2 (neu)", "IF4 (alt) und IF2 (neu)")

	// A duplicate is the same row.
	instances := f.instances(t)
	if _, err := f.demand.DuplicateCourseInstance(ctx, instances[2].ID, "D", "", uuid.Nil); err != nil {
		t.Fatalf("duplicating gave %v", err)
	}
	expect("IF4 (alt) und IF2 (neu)", "IF4 (alt) und IF2 (neu)", "IF4 (alt) und IF2 (neu)",
		"IF4 (alt) und IF2 (neu)")

	// The empty string is a statement: it clears the note on every cohort.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{withNote(planEntry(f.module,
			track("A", 1), track("B", 1), track("C", 1), track("D", 1)), "")},
		uuid.Nil, false); err != nil {
		t.Fatalf("clearing the note gave %v", err)
	}
	expect("", "", "", "")

	// A dry run writes no note either.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{withNote(planEntry(f.module,
			track("A", 1), track("B", 1), track("C", 1), track("D", 1)), "nur geprüft")},
		uuid.Nil, true); err != nil {
		t.Fatalf("the dry run gave %v", err)
	}
	expect("", "", "", "")

	// And a copy from the previous semester brings the note along with the cohort year: it is a
	// proposal somebody reviews, and a sentence that is a year out of date and visible is better
	// than one that went missing in the copy.
	if _, err := f.demand.PlanDemand(ctx, f.previous.Code, f.programme,
		[]domain.DemandEntry{withNote(planEntry(f.module, track("", 1)), "einmalig doppelt")},
		uuid.Nil, false); err != nil {
		t.Fatalf("planning last semester gave %v", err)
	}
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module)}, uuid.Nil, false); err != nil {
		t.Fatalf("emptying this semester gave %v", err)
	}
	if _, err := f.demand.CopyDemand(ctx, f.previous, f.semester, f.programme, uuid.Nil); err != nil {
		t.Fatalf("copying gave %v", err)
	}
	expect("einmalig doppelt")
}

// How a cohort is taught follows it the way the note does — into a cohort added to the row, into
// a duplicate, into next year's copy — while the language stays a deviation from the catalogue
// rather than a copy of it.
func TestHowACohortIsTaughtFollowsItsCohorts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	type taught struct {
		delivery   domain.Delivery
		english    bool
		overridden bool
	}
	read := func() []taught {
		t.Helper()
		out := []taught{}
		for _, i := range f.instances(t) {
			out = append(out, taught{i.Delivery, i.TaughtInEnglish(), i.EnglishOverride != nil})
		}
		return out
	}
	expect := func(want ...taught) {
		t.Helper()
		if got := read(); !slices.Equal(got, want) {
			t.Fatalf("the cohorts are taught %+v, want %+v", got, want)
		}
	}
	weekly := taught{domain.DeliveryWeekly, false, false}
	blockInEnglish := taught{domain.DeliveryBlock, true, true}
	yes, no := true, false

	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1))}, uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}
	// Nobody said anything: across the semester, and German because the fixture's catalogue
	// says DE.
	expect(weekly)

	instances := f.instances(t)
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instances[0].ID, domain.DeliveryBlock,
		&yes); err != nil {
		t.Fatalf("setting the format gave %v", err)
	}
	expect(blockInEnglish)

	// A cohort added to the row arrives taught the way its sibling is.
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1), track("B", 1))},
		uuid.Nil, false); err != nil {
		t.Fatalf("adding a cohort gave %v", err)
	}
	expect(blockInEnglish, blockInEnglish)

	// So does a duplicate.
	if _, err := f.demand.DuplicateCourseInstance(ctx, f.instances(t)[1].ID, "C", "",
		uuid.Nil); err != nil {
		t.Fatalf("duplicating gave %v", err)
	}
	expect(blockInEnglish, blockInEnglish, blockInEnglish)

	// "German" for a module the catalogue already calls German is not a decision: it is stored
	// as none, so the cohort keeps following the catalogue.
	instances = f.instances(t)
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instances[2].ID, domain.DeliveryWeekly,
		&no); err != nil {
		t.Fatalf("resetting by value gave %v", err)
	}
	expect(blockInEnglish, blockInEnglish, weekly)

	// And when the catalogue changes, the cohorts that follow it change with it while the ones
	// somebody decided about keep the decision.
	if _, err := f.schema.Pool.Exec(ctx,
		`UPDATE module SET teaching_language = 'EN' WHERE id = $1`, f.module); err != nil {
		t.Fatalf("cannot change the catalogue: %v", err)
	}
	// The first two were decided while the catalogue said otherwise; that the catalogue now
	// agrees does not turn the decision back into a default.
	expect(blockInEnglish, blockInEnglish, taught{domain.DeliveryWeekly, true, false})
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instances[2].ID, domain.DeliveryWeekly,
		&no); err != nil {
		t.Fatalf("overriding the catalogue gave %v", err)
	}
	expect(blockInEnglish, blockInEnglish, taught{domain.DeliveryWeekly, false, true})

	// nil hands the language back to the catalogue.
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instances[2].ID, domain.DeliveryWeekly,
		nil); err != nil {
		t.Fatalf("handing back gave %v", err)
	}
	expect(blockInEnglish, blockInEnglish, taught{domain.DeliveryWeekly, true, false})

	// A copy from the previous semester brings both along.
	if _, err := f.schema.Pool.Exec(ctx,
		`UPDATE module SET teaching_language = 'DE' WHERE id = $1`, f.module); err != nil {
		t.Fatalf("cannot change the catalogue back: %v", err)
	}
	if _, err := f.demand.PlanDemand(ctx, f.previous.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("", 1))}, uuid.Nil, false); err != nil {
		t.Fatalf("planning last semester gave %v", err)
	}
	last, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.previous.Code, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil || len(last) != 1 {
		t.Fatalf("cannot read last semester: %v (%d)", err, len(last))
	}
	if _, err := f.demand.SetCourseInstanceFormat(ctx, last[0].ID, domain.DeliveryBlock,
		&yes); err != nil {
		t.Fatalf("setting last semester's format gave %v", err)
	}
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module)}, uuid.Nil, false); err != nil {
		t.Fatalf("emptying this semester gave %v", err)
	}
	if _, err := f.demand.CopyDemand(ctx, f.previous, f.semester, f.programme, uuid.Nil); err != nil {
		t.Fatalf("copying gave %v", err)
	}
	expect(blockInEnglish)
}

// A cohort listed as a course in English keeps the listing where the format goes too: into a
// cohort added to the row, into a duplicate, and into the copy from the previous semester. A new
// declaration is not listed.
func TestTheCiEListingFollowsItsCohorts(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	listed := func(semester string) []bool {
		t.Helper()
		instances, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
			SemesterCode: semester, Programme: storetest.FixtureProgrammeA,
		})
		if err != nil {
			t.Fatalf("cannot read the demand: %v", err)
		}
		out := []bool{}
		for _, i := range instances {
			// A course in English runs in English, however the cohort came by its listing.
			if i.CiE && !i.TaughtInEnglish() {
				t.Errorf("cohort %q of %s is listed but runs in German", i.Track, semester)
			}
			out = append(out, i.CiE)
		}
		return out
	}
	expect := func(semester string, want ...bool) {
		t.Helper()
		if got := listed(semester); !slices.Equal(got, want) {
			t.Fatalf("the cohorts of %s are listed %v, want %v", semester, got, want)
		}
	}

	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1))}, uuid.Nil, false); err != nil {
		t.Fatalf("planning gave %v", err)
	}
	expect(f.semester.Code, false)

	instance, err := f.demand.SetCourseInstanceCiE(ctx, f.instances(t)[0].ID, true)
	if err != nil {
		t.Fatalf("listing gave %v", err)
	}
	if !instance.CiE || !instance.TaughtInEnglish() || instance.EnglishOverride == nil {
		t.Errorf("the listing is CiE %v and English %v, want listed and switched to English",
			instance.CiE, instance.TaughtInEnglish())
	}
	expect(f.semester.Code, true)

	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1), track("B", 1))},
		uuid.Nil, false); err != nil {
		t.Fatalf("adding a cohort gave %v", err)
	}
	expect(f.semester.Code, true, true)

	if _, err := f.demand.DuplicateCourseInstance(ctx, f.instances(t)[1].ID, "C", "",
		uuid.Nil); err != nil {
		t.Fatalf("duplicating gave %v", err)
	}
	expect(f.semester.Code, true, true, true)

	if _, err := f.demand.SetCourseInstanceCiE(ctx, f.instances(t)[2].ID, false); err != nil {
		t.Fatalf("taking off the list gave %v", err)
	}
	expect(f.semester.Code, true, true, false)

	// The copy: last semester's listed cohort arrives listed.
	if _, err := f.demand.PlanDemand(ctx, f.previous.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("", 1))}, uuid.Nil, false); err != nil {
		t.Fatalf("planning last semester gave %v", err)
	}
	last, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.previous.Code, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil || len(last) != 1 {
		t.Fatalf("cannot read last semester: %v (%d)", err, len(last))
	}
	if _, err := f.demand.SetCourseInstanceCiE(ctx, last[0].ID, true); err != nil {
		t.Fatalf("listing last semester gave %v", err)
	}
	if _, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module)}, uuid.Nil, false); err != nil {
		t.Fatalf("emptying this semester gave %v", err)
	}
	if _, err := f.demand.CopyDemand(ctx, f.previous, f.semester, f.programme, uuid.Nil); err != nil {
		t.Fatalf("copying gave %v", err)
	}
	expect(f.semester.Code, true)
}

// A course in English runs in English, held by the statements themselves: listing switches the
// language the way the format stores it, taking a cohort off the list leaves the language, and the
// format statement does not write German onto a listed cohort even when the service's check was
// passed before the listing arrived.
func TestAListedCohortRunsInEnglish(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	instance := f.declareIn(t, storetest.FixtureProgrammeA, "")

	// Of an English module whose override says German: the override goes, the catalogue holds.
	if _, err := f.schema.Pool.Exec(ctx,
		`UPDATE module SET teaching_language = 'EN' WHERE id = $1`, f.module); err != nil {
		t.Fatalf("cannot make the module English: %v", err)
	}
	german := false
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instance.ID, domain.DeliveryWeekly,
		&german); err != nil {
		t.Fatalf("setting German gave %v", err)
	}
	listed, err := f.demand.SetCourseInstanceCiE(ctx, instance.ID, true)
	if err != nil {
		t.Fatalf("listing gave %v", err)
	}
	if !listed.TaughtInEnglish() || listed.EnglishOverride != nil {
		t.Errorf("listed under an English catalogue: English %v, override %v; want English as the "+
			"catalogue says", listed.TaughtInEnglish(), listed.EnglishOverride)
	}

	// German is not written onto a listed cohort, neither as false nor as the catalogue's German.
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instance.ID, domain.DeliveryBlock,
		&german); !errors.Is(err, domain.ErrCiENeedsEnglish) {
		t.Errorf("German on a listed cohort gave %v, want ErrCiENeedsEnglish", err)
	}
	if _, err := f.schema.Pool.Exec(ctx,
		`UPDATE module SET teaching_language = 'DE' WHERE id = $1`, f.module); err != nil {
		t.Fatalf("cannot make the module German: %v", err)
	}
	if _, err := f.demand.SetCourseInstanceCiE(ctx, instance.ID, true); err != nil {
		t.Fatalf("listing again gave %v", err)
	}
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instance.ID, domain.DeliveryBlock,
		nil); !errors.Is(err, domain.ErrCiENeedsEnglish) {
		t.Errorf("the German catalogue on a listed cohort gave %v, want ErrCiENeedsEnglish", err)
	}
	after, err := f.demand.CourseInstanceByID(ctx, instance.ID)
	if err != nil {
		t.Fatalf("cannot read the cohort: %v", err)
	}
	if after.Delivery != domain.DeliveryWeekly || !after.TaughtInEnglish() {
		t.Errorf("a refused format took effect: %s, English %v", after.Delivery, after.TaughtInEnglish())
	}

	// Off the list, the language stays, and German is possible again.
	off, err := f.demand.SetCourseInstanceCiE(ctx, instance.ID, false)
	if err != nil {
		t.Fatalf("taking off the list gave %v", err)
	}
	if off.CiE || !off.TaughtInEnglish() {
		t.Errorf("off the list: CiE %v, English %v; want off and still English", off.CiE,
			off.TaughtInEnglish())
	}
	if _, err := f.demand.SetCourseInstanceFormat(ctx, instance.ID, domain.DeliveryWeekly,
		nil); err != nil {
		t.Errorf("German off the list gave %v", err)
	}
}

// Who teaches a cohort, for the lecturer's half of the CiE rule: a part of it assigned to the
// person, or a lecture held on the parallel cohort for both. Nothing else — not a part of the
// parallel cohort that is its own, and not a part assigned to somebody else.
func TestWhoTeachesACohort(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	storetest.SeedPerson(t, f.schema, testdata.Eins, "LECTURER")
	storetest.SeedPerson(t, f.schema, testdata.Zwei, "LECTURER")

	trackA := f.declareIn(t, storetest.FixtureProgrammeA, "A")
	trackB := f.declareIn(t, storetest.FixtureProgrammeA, "B")
	assign := func(part uuid.UUID, who testdata.Persona) {
		t.Helper()
		if _, err := f.schema.Pool.Exec(ctx,
			`INSERT INTO assignment (instance_part_id, person_id) VALUES ($1, $2)`,
			part, who.ID()); err != nil {
			t.Fatalf("cannot assign %s: %v", who.Name, err)
		}
	}
	teaches := func(instance uuid.UUID, who testdata.Persona) bool {
		t.Helper()
		got, err := f.demand.TeachesCourseInstance(ctx, instance, who.ID())
		if err != nil {
			t.Fatalf("cannot read who teaches: %v", err)
		}
		return got
	}

	// Zwei holds the laboratory of A: A and not B.
	assign(partOfKind(t, trackA, domain.PartKindLab).ID, testdata.Zwei)
	if !teaches(trackA.ID, testdata.Zwei) || teaches(trackB.ID, testdata.Zwei) {
		t.Error("a laboratory group counts for the wrong cohort")
	}

	// Eins holds the lecture of A, before and after it is shared with B.
	lecture := partOfKind(t, trackA, domain.PartKindLecture)
	assign(lecture.ID, testdata.Eins)
	if teaches(trackB.ID, testdata.Eins) {
		t.Error("A's own lecture counts for B before it is shared")
	}
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot hold one lecture for both cohorts: %v", err)
	}
	if !teaches(trackA.ID, testdata.Eins) || !teaches(trackB.ID, testdata.Eins) {
		t.Error("the shared lecture does not count for both cohorts")
	}
	if teaches(trackB.ID, testdata.Zwei) {
		t.Error("sharing the lecture made A's laboratory count for B")
	}
}
