package store_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Teachers the ZPA folded into another account, named in that account's merged_ids.

// mergeSchema is the fixture catalogue, projected, with the people who may enter teachers.
func mergeSchema(t *testing.T) *storetest.Schema {
	t.Helper()

	s := storetest.New(t)
	storetest.SeedPerson(t, s, testdata.Vier, string(policy.RoleSubjectGroupLead))
	storetest.SeedZPACatalogue(t, s)
	project(t, s)
	return s
}

// seedSourceTeacher writes one teacher object the way the sync caches it. extra is merged into
// the payload, which is how a test adds merged_ids.
func seedSourceTeacher(t *testing.T, s *storetest.Schema, ref int64, mail, surname string, extra map[string]any) {
	t.Helper()

	payload := map[string]any{
		"person_id": ref, "email": mail,
		"person_fullname": "Lehrauftrag " + surname, "person_shortname": surname + ", Lehrauftrag",
		"is_prof": false, "is_lba": true, "is_profhc": false, "is_staff": false,
		"is_active": true, "fk": "FK07", "last_semester": "2026 WS",
	}
	for k, v := range extra {
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(t.Context(), `
		INSERT INTO zpa_object (kind, zpa_id, payload) VALUES ('TEACHER', $1, $2)
		ON CONFLICT (kind, zpa_id) DO UPDATE SET payload = EXCLUDED.payload, gone_at = NULL`,
		ref, raw); err != nil {
		t.Fatalf("cannot seed the source's teacher %d: %v", ref, err)
	}
}

// sourceDrops marks a teacher object as no longer returned by the source.
func sourceDrops(t *testing.T, s *storetest.Schema, ref int64) {
	t.Helper()

	if _, err := s.Pool.Exec(t.Context(),
		`UPDATE zpa_object SET gone_at = now() WHERE kind = 'TEACHER' AND zpa_id = $1`, ref); err != nil {
		t.Fatal(err)
	}
}

// partOf creates an instance of the module in a fresh semester and returns its one part.
func partOf(t *testing.T, s *storetest.Schema, module uuid.UUID) uuid.UUID {
	t.Helper()

	var part uuid.UUID
	if err := s.Pool.QueryRow(t.Context(), `
		WITH sem AS (
			INSERT INTO semester (code, phase) VALUES ('2027-SS', 'ASSIGNMENT')
			ON CONFLICT (code) DO UPDATE SET code = EXCLUDED.code RETURNING id
		), inst AS (
			INSERT INTO course_instance (semester_id, module_id, programme_id, track)
			SELECT sem.id, m.id, m.home_programme_id, '' FROM sem, module m WHERE m.id = $1
			RETURNING id
		)
		INSERT INTO instance_part (course_instance_id, kind, teaching_hours)
		SELECT inst.id, 'LECTURE', 2 FROM inst RETURNING id`, module).Scan(&part); err != nil {
		t.Fatalf("cannot create a part to assign: %v", err)
	}
	return part
}

type competenceRow struct {
	level, note string
}

func competencesOf(t *testing.T, s *storetest.Schema, teacher uuid.UUID) map[uuid.UUID]competenceRow {
	t.Helper()

	rows, err := s.Pool.Query(t.Context(),
		`SELECT module_id, level, note FROM competence WHERE teacher_id = $1`, teacher)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[uuid.UUID]competenceRow{}
	for rows.Next() {
		var module uuid.UUID
		var c competenceRow
		if err := rows.Scan(&module, &c.level, &c.note); err != nil {
			t.Fatal(err)
		}
		got[module] = c
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheImportFollowsATeacherMergeTheSourceReports(t *testing.T) {
	t.Parallel()

	s := mergeSchema(t)
	ctx := t.Context()

	// Two accounts for one human, both listed. The newer one was entered by hand and taken over
	// by its address, so it remembers who brought the person in.
	const oldRef, survivingRef = 310, 311
	seedSourceTeacher(t, s, oldRef, "lb.zehn.privat@example.org", "Zehn", nil)
	seedSourceTeacher(t, s, survivingRef, "lb.zehn@example.org", "Zehn", nil)
	project(t, s)
	old, surviving := teacherID(t, s, oldRef), teacherID(t, s, survivingRef)
	if _, err := s.Pool.Exec(ctx, `UPDATE teacher SET created_by = $1 WHERE id = $2`,
		testdata.Vier.ID(), old); err != nil {
		t.Fatal(err)
	}

	ordinary := moduleID(t, s, storetest.FixtureModuleOrdinary)
	other := moduleID(t, s, storetest.FixtureModuleTwoSlots)
	part := partOf(t, s, ordinary)
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO assignment (instance_part_id, teacher_id) VALUES ($1, $2)`, part, old); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		teacher, module uuid.UUID
		level, note     string
	}{
		{old, ordinary, "CAN_TEACH", "nur die Übung"},
		{surviving, ordinary, "WOULD_LIKE", "gern"},
		{old, other, "WOULD_LIKE", ""},
	} {
		if _, err := s.Pool.Exec(ctx,
			`INSERT INTO competence (module_id, teacher_id, level, note) VALUES ($1, $2, $3, $4)`,
			c.module, c.teacher, c.level, c.note); err != nil {
			t.Fatal(err)
		}
	}

	// The ZPA folds the newer account into the older one. A stray entry that is not a number and
	// an id the source still lists are not merges.
	sourceDrops(t, s, oldRef)
	seedSourceTeacher(t, s, survivingRef, "lb.zehn@example.org", "Zehn", map[string]any{
		"merged_ids": []any{oldRef, "kein-id", storetest.FixtureTeacherNotAdmitted},
	})

	result := project(t, s)
	n := note(result, domain.NoteTeacherMerged)
	if n == nil || n.Count != 1 || len(n.Sample) != 1 || n.Sample[0] != "310 → 311" {
		t.Fatalf("TEACHER_MERGED = %+v, want the one fold, sampled by the source's ids", n)
	}

	var assignee uuid.UUID
	if err := s.Pool.QueryRow(ctx,
		`SELECT teacher_id FROM assignment WHERE instance_part_id = $1`, part).Scan(&assignee); err != nil {
		t.Fatal(err)
	}
	if assignee != surviving {
		t.Errorf("the assignment is held by %s, want the surviving row %s", assignee, surviving)
	}

	if left := competencesOf(t, s, old); len(left) != 0 {
		t.Errorf("the folded row still holds competences: %+v", left)
	}
	got := competencesOf(t, s, surviving)
	want := map[uuid.UUID]competenceRow{
		ordinary: {"CAN_TEACH", "gern · nur die Übung"},
		other:    {"WOULD_LIKE", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("the surviving row holds %+v, want %+v", got, want)
	}
	for module, w := range want {
		if got[module] != w {
			t.Errorf("competence on %s = %+v, want %+v", module, got[module], w)
		}
	}

	var (
		active    bool
		mergedID  *uuid.UUID
		createdBy *uuid.UUID
	)
	if err := s.Pool.QueryRow(ctx,
		`SELECT active, merged_into_id FROM teacher WHERE id = $1`, old).Scan(&active, &mergedID); err != nil {
		t.Fatal(err)
	}
	if active || mergedID == nil || *mergedID != surviving {
		t.Errorf("the folded row: active = %v, merged into %v; want inactive, pointing at %s",
			active, mergedID, surviving)
	}
	if err := s.Pool.QueryRow(ctx,
		`SELECT created_by FROM teacher WHERE id = $1`, surviving).Scan(&createdBy); err != nil {
		t.Fatal(err)
	}
	if createdBy == nil || *createdBy != testdata.Vier.ID() {
		t.Errorf("the surviving row was entered by %v, want who brought the person in", createdBy)
	}

	still := teacherID(t, s, storetest.FixtureTeacherNotAdmitted)
	var stillMerged bool
	if err := s.Pool.QueryRow(ctx,
		`SELECT merged_into_id IS NOT NULL FROM teacher WHERE id = $1`, still).Scan(&stillMerged); err != nil {
		t.Fatal(err)
	}
	if stillMerged {
		t.Error("a teacher the source still lists was folded because another payload named it")
	}

	// The next night has nothing to report, and the source's is_active on the gone account does
	// not bring the folded row back.
	again := project(t, s)
	if note(again, domain.NoteTeacherMerged) != nil {
		t.Error("the second night reports the fold again")
	}
	if err := s.Pool.QueryRow(ctx, `SELECT active FROM teacher WHERE id = $1`, old).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active {
		t.Error("the second night made the folded row active again")
	}
}

// Two folds into one account in one night, with the ids as strings.
func TestTwoTeacherMergesIntoOneAccount(t *testing.T) {
	t.Parallel()

	s := mergeSchema(t)
	ctx := t.Context()

	const a, b, c = 320, 321, 322
	seedSourceTeacher(t, s, a, "lb.a@example.org", "Elf", nil)
	seedSourceTeacher(t, s, b, "lb.b@example.org", "Elf", nil)
	seedSourceTeacher(t, s, c, "lb.c@example.org", "Elf", nil)
	project(t, s)
	idA, idC := teacherID(t, s, a), teacherID(t, s, c)
	part := partOf(t, s, moduleID(t, s, storetest.FixtureModuleOrdinary))
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO assignment (instance_part_id, teacher_id) VALUES ($1, $2)`, part, idA); err != nil {
		t.Fatal(err)
	}

	// A went into B, and later B into C. Only a present account's list counts, so the source
	// names both on C — as strings this time, one with stray spaces.
	sourceDrops(t, s, a)
	sourceDrops(t, s, b)
	if _, err := s.Pool.Exec(ctx, `UPDATE zpa_object
		SET payload = payload || jsonb_build_object('merged_ids', jsonb_build_array('321', ' 320 '))
		WHERE kind = 'TEACHER' AND zpa_id = $1`, c); err != nil {
		t.Fatal(err)
	}

	result := project(t, s)
	if n := note(result, domain.NoteTeacherMerged); n == nil || n.Count != 2 {
		t.Fatalf("TEACHER_MERGED = %+v, want both folds", n)
	}
	var assignee uuid.UUID
	if err := s.Pool.QueryRow(ctx,
		`SELECT teacher_id FROM assignment WHERE instance_part_id = $1`, part).Scan(&assignee); err != nil {
		t.Fatal(err)
	}
	if assignee != idC {
		t.Errorf("the assignment ended at %s, want the last account %s", assignee, idC)
	}
	var unmerged int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM teacher
		WHERE zpa_teacher_ref IN (320, 321) AND merged_into_id IS NULL`).Scan(&unmerged); err != nil {
		t.Fatal(err)
	}
	if unmerged != 0 {
		t.Errorf("%d of the two folded accounts are not marked", unmerged)
	}
}

// The constraints, not the statements, keep a merge complete and acyclic in the small.
func TestATeacherMergeIsCompleteAndNeverIntoItself(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()
	var id uuid.UUID
	if err := s.Pool.QueryRow(ctx,
		`INSERT INTO teacher (mail, source) VALUES ('x@example.org', 'LOCAL') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{
		"into itself":       `UPDATE teacher SET merged_into_id = id, merged_at = now(), active = false WHERE id = $1`,
		"without a time":    `UPDATE teacher SET merged_into_id = gen_random_uuid() WHERE id = $1`,
		"a time, no target": `UPDATE teacher SET merged_at = now() WHERE id = $1`,
	} {
		if _, err := s.Pool.Exec(ctx, sql, id); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
