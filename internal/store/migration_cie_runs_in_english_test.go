package store_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
)

// The cohorts listed as CiE before a course in English had to run in English are switched once:
// in every semester that is not finished, stored the way the write paths store it.
func TestMigrationSwitchesListedCohortsToEnglish(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	declare := func(semester, module uuid.UUID, track string) uuid.UUID {
		t.Helper()
		instance, err := f.demand.CreateCourseInstance(ctx, domain.NewCourseInstance{
			SemesterID: semester, ModuleID: module, ProgrammeID: f.programme, Track: track,
		})
		if err != nil {
			t.Fatalf("cannot declare cohort %s: %v", track, err)
		}
		return instance.ID
	}
	englishModule := moduleID(t, f.schema, storetest.FixtureModuleTwoSlots)
	if _, err := store.NewModules(f.schema.Pool).SetModuleComponents(ctx, englishModule,
		[]domain.ModuleComponent{{Kind: domain.PartKindLecture, TeachingHours: 2, Position: 0}},
		uuid.Nil); err != nil {
		t.Fatalf("cannot state the second module's split: %v", err)
	}

	germanListed := declare(f.semester.ID, f.module, "A")
	germanUnlisted := declare(f.semester.ID, f.module, "B")
	englishListed := declare(f.semester.ID, f.module, "C")
	overriddenGerman := declare(f.semester.ID, englishModule, "")
	finished := declare(f.previous.ID, f.module, "A")

	if err := store.MigrateDownTo(ctx, f.schema.DB, 20261210140000); err != nil {
		t.Fatalf("cannot roll back to before the migration: %v", err)
	}

	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE module SET teaching_language = 'DE' WHERE id = $1`, []any{f.module}},
		{`UPDATE module SET teaching_language = 'EN' WHERE id = $1`, []any{englishModule}},
		{`UPDATE course_instance SET cie = true WHERE id = ANY($1)`,
			[]any{[]uuid.UUID{germanListed, englishListed, overriddenGerman, finished}}},
		{`UPDATE course_instance SET taught_in_english = true WHERE id = $1`, []any{englishListed}},
		{`UPDATE course_instance SET taught_in_english = false WHERE id = $1`, []any{overriddenGerman}},
		{`UPDATE semester SET phase = 'FINAL' WHERE id = $1`, []any{f.previous.ID}},
	} {
		if _, err := f.schema.Pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("cannot write the old shape (%s): %v", stmt.sql, err)
		}
	}

	if _, err := store.Migrate(ctx, f.schema.DB); err != nil {
		t.Fatalf("cannot migrate up again: %v", err)
	}

	stored := func(id uuid.UUID) *bool {
		t.Helper()
		var v *bool
		if err := f.schema.Pool.QueryRow(ctx,
			`SELECT taught_in_english FROM course_instance WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatalf("cannot read the cohort: %v", err)
		}
		return v
	}
	show := func(v *bool) string {
		if v == nil {
			return "NULL"
		}
		if *v {
			return "true"
		}
		return "false"
	}
	for _, c := range []struct {
		name string
		id   uuid.UUID
		want string
	}{
		{"a listed cohort of a German module", germanListed, "true"},
		{"an unlisted cohort", germanUnlisted, "NULL"},
		{"a listed cohort that already runs in English", englishListed, "true"},
		{"a listed cohort of an English module overridden to German", overriddenGerman, "NULL"},
		{"a listed cohort of a finished semester", finished, "NULL"},
	} {
		if got := show(stored(c.id)); got != c.want {
			t.Errorf("%s stores taught_in_english %s, want %s", c.name, got, c.want)
		}
	}
}
