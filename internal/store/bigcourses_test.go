package store_test

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/principal"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Every query in big_courses.sql sums assignments per person, so every one carries the filter.
func TestEveryBigCourseQueryIsFiltered(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../db/queries/big_courses.sql")
	if err != nil {
		t.Fatalf("cannot read the queries: %v", err)
	}
	sql := string(raw)
	blocks := regexp.MustCompile(`(?m)^-- name: (\w+) :(\w+)$`).FindAllStringSubmatchIndex(sql, -1)
	if len(blocks) == 0 {
		t.Fatal("no query in the file — this test checked nothing")
	}
	for i, block := range blocks {
		name := sql[block[2]:block[3]]
		end := len(sql)
		if i+1 < len(blocks) {
			end = blocks[i+1][0]
		}
		body := sql[block[0]:end]
		for _, required := range []string{
			`sqlc.arg('scope')::text = 'all'`,
			`sqlc.arg('scope')::text = 'own'`,
			`= sqlc.arg(owner_id)::uuid`,
		} {
			if !strings.Contains(body, required) {
				t.Errorf("the query %s sums assignments without %q", name, required)
			}
		}
	}
}

// bigCourseFixture is a study year (2027-WS, 2028-SS) with the cases the faculty council's rule
// turns on. Eins and Zwei are professors with accounts, Drei an honorary professor, Vier a lecturer
// on contract, a sixth professor has no account, a seventh no account and nothing to teach, and
// Fuenf has an account but no record in the examination office's list. Eins and the professors
// without an account belong to this faculty by their record; Zwei's record names no faculty, and
// Zwei stays as a colleague here. Two professors hold big courses and are not listed: one of
// another faculty, and one whose record names no faculty and who has no account.
type bigCourseFixture struct {
	schema    *storetest.Schema
	service   *domain.AssignmentService
	noAccount uuid.UUID
	idle      uuid.UUID
}

func newBigCourseFixture(t *testing.T) bigCourseFixture {
	t.Helper()

	s := storetest.New(t)
	ctx := t.Context()
	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := s.Pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("cannot run %q: %v", sql, err)
		}
		return id
	}

	for _, p := range []testdata.Persona{testdata.Eins, testdata.Zwei, testdata.Drei, testdata.Vier,
		testdata.Fuenf} {
		storetest.SeedPerson(t, s, p, "LECTURER")
	}
	ref := 900
	teacher := func(mail, short, faculty string, prof, honorary, contract bool) uuid.UUID {
		ref++
		var m, fk any
		if mail != "" {
			m = mail
		}
		if faculty != "" {
			fk = faculty
		}
		return one(`INSERT INTO teacher (mail, full_name, short_name, faculty, is_professor,
			is_honorary_professor, is_lecturer_on_contract, zpa_teacher_ref)
			VALUES ($1, $2, $2, $3, $4, $5, $6, $7) RETURNING id`,
			m, short, fk, prof, honorary, contract, ref)
	}
	teacher(testdata.Eins.Mail, "Eins, Prof", domain.OwnFaculty, true, false, false)
	teacher(testdata.Zwei.Mail, "Zwei, Prof", "", true, false, false)
	teacher(testdata.Drei.Mail, "Drei, Hon", domain.OwnFaculty, true, true, false)
	teacher(testdata.Vier.Mail, "Vier, Lba", domain.OwnFaculty, false, false, true)
	noAccount := teacher("prof.ohne.konto@example.org", "Ohnekonto, Prof", domain.OwnFaculty, true, false, false)
	idle := teacher("prof.ruhend@example.org", "Ruhend, Prof", domain.OwnFaculty, true, false, false)
	elsewhere := teacher("prof.fremd@example.org", "Fremd, Prof", "FK04", true, false, false)
	unknown := teacher("prof.ohne.fk@example.org", "Ohnefk, Prof", "", true, false, false)

	pa := one(`INSERT INTO programme (code) VALUES ('PA') RETURNING id`)
	pb := one(`INSERT INTO programme (code) VALUES ('PB') RETURNING id`)
	spoA := one(`INSERT INTO spo (programme_id, version) VALUES ($1, 2025) RETURNING id`, pa)
	spoB := one(`INSERT INTO spo (programme_id, version) VALUES ($1, 2025) RETURNING id`, pb)
	winter := one(`INSERT INTO semester (code, phase) VALUES ('2027-WS', 'ASSIGNMENT') RETURNING id`)
	summer := one(`INSERT INTO semester (code) VALUES ('2028-SS') RETURNING id`)

	typedModule := func(name, courseType string, spo uuid.UUID, duty bool, baskets ...string) uuid.UUID {
		id := one(`INSERT INTO module (home_programme_id, name, course_type) VALUES ($1, $2, $3)
			RETURNING id`, pa, name, courseType)
		if baskets == nil {
			baskets = []string{}
		}
		one(`INSERT INTO module_offering (module_id, spo_id, is_duty, baskets) VALUES ($1, $2, $3, $4)
			RETURNING id`, id, spo, duty, baskets)
		return id
	}
	module := func(name string, spo uuid.UUID, duty bool, baskets ...string) uuid.UUID {
		return typedModule(name, "DEPENDS_ON_SUBJECT", spo, duty, baskets...)
	}
	instance := func(semester, module, programme uuid.UUID, track string) uuid.UUID {
		return one(`INSERT INTO course_instance (semester_id, module_id, programme_id, track)
			VALUES ($1, $2, $3, $4) RETURNING id`, semester, module, programme, track)
	}
	part := func(instance uuid.UUID, kind string, hours float64, shared bool) uuid.UUID {
		return one(`INSERT INTO instance_part (course_instance_id, kind, teaching_hours, serves_sibling_tracks)
			VALUES ($1, $2, $3, $4) RETURNING id`, instance, kind, hours, shared)
	}
	byPerson := func(part uuid.UUID, p testdata.Persona) {
		one(`INSERT INTO assignment (instance_part_id, person_id) VALUES ($1, $2) RETURNING id`, part, p.ID())
	}
	byTeacher := func(part, teacher uuid.UUID) {
		one(`INSERT INTO assignment (instance_part_id, teacher_id) VALUES ($1, $2) RETURNING id`, part, teacher)
	}

	// A lecture held once for both cohorts: Eins holds it, two hours, big by cohort.
	shared := module("Geteilt", spoA, true)
	sharedA, sharedB := instance(winter, shared, pa, "A"), instance(winter, shared, pa, "B")
	byPerson(part(sharedA, "LECTURE", 2, true), testdata.Eins)
	part(sharedA, "LAB", 2, false)
	part(sharedB, "LAB", 2, false)

	// Two cohorts with a lecture each: Zwei holds lecture and laboratory of A, four hours, small.
	// The lecturer on contract and the honorary professor hold B.
	small := module("Klein", spoA, true)
	smallA, smallB := instance(winter, small, pa, "A"), instance(winter, small, pa, "B")
	byPerson(part(smallA, "LECTURE", 2, false), testdata.Zwei)
	byPerson(part(smallA, "LAB", 2, false), testdata.Zwei)
	byPerson(part(smallB, "LECTURE", 2, false), testdata.Vier)
	byPerson(part(smallB, "LAB", 2, false), testdata.Drei)

	// A single cohort in another programme: the lecturer's course is big, the laboratory's is not.
	master := module("Master", spoB, true)
	masterI := instance(winter, master, pb, "")
	byPerson(part(masterI, "LECTURE", 4, false), testdata.Eins)
	byPerson(part(masterI, "LAB", 2, false), testdata.Zwei)

	// A basket course, eight hours held by a professor without an account: big by hours.
	basket := module("Korb", spoA, false, "PA: Vertiefung")
	basketI := instance(winter, basket, pa, "")
	byTeacher(part(basketI, "LECTURE", 4, false), noAccount)
	byTeacher(part(basketI, "LAB", 2, false), noAccount)
	byTeacher(part(basketI, "LAB", 2, false), noAccount)

	// An FWP elective: eight hours and a single cohort, and still not big. Counts as hours.
	fwp := module("Wahlfach", spoA, false, "FWP")
	fwpI := instance(winter, fwp, pa, "")
	byPerson(part(fwpI, "LECTURE", 4, false), testdata.Eins)
	byPerson(part(fwpI, "LAB", 4, false), testdata.Eins)

	// Seminars are electives like the FWP: a compulsory module the ZPA types as a seminar, six
	// hours of a single cohort, and a compulsory module of which Eins holds three seminar groups.
	// Neither is big; both count as hours.
	seminar := typedModule("Seminar", "SEMINAR", spoA, true)
	seminarI := instance(winter, seminar, pa, "")
	byPerson(part(seminarI, "LECTURE", 6, false), testdata.Eins)
	groups := module("Seminargruppen", spoA, true)
	groupsI := instance(winter, groups, pa, "")
	for range 3 {
		byPerson(part(groupsI, "SEMINAR", 2, false), testdata.Eins)
	}

	// Big courses of professors the faculty's rule does not bind: another faculty's, and one whose
	// record names no faculty and who is no colleague here.
	foreign := module("Fremd", spoA, true)
	foreignI := instance(winter, foreign, pa, "")
	byTeacher(part(foreignI, "LECTURE", 8, false), elsewhere)
	byTeacher(part(foreignI, "LECTURE", 8, false), unknown)

	// The summer: a compulsory course with eight hours, and the shared course again — twice.
	summerDuty := module("Sommer", spoA, true)
	summerI := instance(summer, summerDuty, pa, "")
	byPerson(part(summerI, "LECTURE", 4, false), testdata.Eins)
	byPerson(part(summerI, "LAB", 4, false), testdata.Eins)
	sharedSummer := instance(summer, shared, pa, "")
	byPerson(part(sharedSummer, "LECTURE", 2, false), testdata.Eins)
	byPerson(part(sharedSummer, "LAB", 2, false), testdata.Eins)
	// Another faculty's part counts for nobody.
	if _, err := s.Pool.Exec(ctx, `INSERT INTO instance_part (course_instance_id, kind, teaching_hours, taught_by)
		VALUES ($1, 'LAB', 4, 'FK 04')`, sharedSummer); err != nil {
		t.Fatalf("cannot hand a part to another faculty: %v", err)
	}

	return bigCourseFixture{
		schema: s,
		service: domain.NewAssignmentService(store.NewAssignments(s.Pool),
			domain.NewSemesterService(store.NewSemesters(s.Pool), nil)),
		noAccount: noAccount,
		idle:      idle,
	}
}

func (f bigCourseFixture) rows(t *testing.T, actor principal.Actor) (*domain.BigCourseOverview,
	map[string]domain.BigCourseRow) {
	t.Helper()
	return f.rowsOf(t, actor, 2027, "")
}

func (f bigCourseFixture) rowsOf(t *testing.T, actor principal.Actor, studyYear int, term domain.Term,
) (*domain.BigCourseOverview, map[string]domain.BigCourseRow) {
	t.Helper()
	o, err := f.service.BigCourseOverview(t.Context(), actor, studyYear, term)
	if err != nil {
		t.Fatalf("cannot read the overview: %v", err)
	}
	out := map[string]domain.BigCourseRow{}
	for _, r := range o.Rows {
		out[r.Holder.Name] = r
	}
	return o, out
}

func TestTheBigCourseOverviewCountsTheCouncilsCases(t *testing.T) {
	t.Parallel()

	f := newBigCourseFixture(t)
	deans := testdata.Fuenf.Actor(principal.KindInteractive, "DEANS_OFFICE")
	o, rows := f.rows(t, deans)

	if !o.Provisional {
		t.Error("the summer has not reached the assignment, and the overview is not provisional")
	}
	if len(rows) != 3 {
		t.Fatalf("the overview lists %d professors, want Eins, Zwei and the one without an account: %v",
			len(rows), rows)
	}

	eins, ok := rows["Prof Eins"]
	if !ok {
		t.Fatalf("Eins is missing: %v", rows)
	}
	if eins.Holder.PersonID != testdata.Eins.ID() {
		t.Errorf("Eins's row names account %s", eins.Holder.PersonID)
	}
	if eins.WinterHours != 26 || eins.SummerHours != 12 || eins.AverageHours() != 19 {
		t.Errorf("Eins holds %v + %v hours, want 26 + 12 (seminars counted, the other faculty's "+
			"part not)",
			eins.WinterHours, eins.SummerHours)
	}
	got := []string{}
	for _, c := range eins.Courses {
		got = append(got, c.SemesterCode+" "+programmeCodes(c)+" "+c.ModuleName+" "+string(c.Reason))
	}
	want := []string{
		"2027-WS PA Geteilt BY_COHORT",
		"2027-WS PB Master BY_COHORT",
		"2028-SS PA Geteilt BY_COHORT",
		"2028-SS PA Sommer BY_HOURS",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Eins's big courses are\n  %v\nwant\n  %v", got, want)
	}
	if eins.Target() != 1 || eins.Status() != domain.BigCourseFulfilled {
		t.Errorf("Eins: target %d, status %s; want 1, FULFILLED", eins.Target(), eins.Status())
	}

	zwei := rows["Prof Zwei"]
	if zwei.WinterHours != 6 || len(zwei.Courses) != 0 || zwei.Status() != domain.BigCourseNotApplicable {
		t.Errorf("Zwei: %v hours, %d big courses, %s; want 6, none (two cohorts with own lectures, "+
			"a laboratory only), NOT_APPLICABLE", zwei.WinterHours, len(zwei.Courses), zwei.Status())
	}

	other := rows["Prof Ohnekonto"]
	if other.Holder.TeacherID != f.noAccount || other.Holder.PersonID != uuid.Nil {
		t.Errorf("the professor without an account reads as %+v", other.Holder)
	}
	if other.WinterHours != 8 || len(other.Courses) != 1 || other.Courses[0].Reason != domain.BigCourseByHours {
		t.Errorf("the professor without an account: %v hours, courses %+v; want 8 and the basket by hours",
			other.WinterHours, other.Courses)
	}
	if _, listed := rows["Prof Ruhend"]; listed {
		t.Error("a professor with no account and nothing to teach is listed")
	}
	if _, listed := rows["Prof Fremd"]; listed {
		t.Error("a professor of another faculty is listed")
	}
	if _, listed := rows["Prof Ohnefk"]; listed {
		t.Error("a professor whose record names no faculty and who is no colleague here is listed")
	}
}

// One semester as the basis: its hours, its big courses, its phase, the same thresholds — and
// whether a semester is planned at all, which is what makes a client suggest it.
func TestTheBigCourseOverviewOfOneTerm(t *testing.T) {
	t.Parallel()

	f := newBigCourseFixture(t)
	deans := testdata.Fuenf.Actor(principal.KindInteractive, "DEANS_OFFICE")

	o, rows := f.rowsOf(t, deans, 2027, domain.TermSummer)
	if o.Term != domain.TermSummer || !o.Provisional {
		t.Errorf("the summer reads as term %q, provisional %v; want SS, provisional", o.Term, o.Provisional)
	}
	if !o.WinterPlanned || !o.SummerPlanned {
		t.Errorf("planned: winter %v, summer %v; want both", o.WinterPlanned, o.SummerPlanned)
	}
	eins := rows["Prof Eins"]
	if eins.WinterHours != 0 || eins.SummerHours != 12 || eins.AverageHours() != 12 {
		t.Errorf("Eins in the summer: %v + %v, basis %v; want 0 + 12, basis 12",
			eins.WinterHours, eins.SummerHours, eins.AverageHours())
	}
	if len(eins.Courses) != 2 || eins.Target() != 1 || eins.Status() != domain.BigCourseFulfilled {
		t.Errorf("Eins in the summer: %d big courses, target %d, %s; want 2, 1, FULFILLED",
			len(eins.Courses), eins.Target(), eins.Status())
	}
	if _, listed := rows["Prof Ohnekonto"]; listed {
		t.Error("a professor without an account who teaches only in the winter is listed for the summer")
	}

	o, rows = f.rowsOf(t, deans, 2027, domain.TermWinter)
	if o.Provisional {
		t.Error("the winter has reached the assignment, and its overview is provisional")
	}
	eins = rows["Prof Eins"]
	if eins.SummerHours != 0 || eins.AverageHours() != 26 || eins.Target() != 2 || len(eins.Courses) != 2 {
		t.Errorf("Eins in the winter: summer %v, basis %v, target %d, %d big courses; "+
			"want 0, 26, 2, 2", eins.SummerHours, eins.AverageHours(), eins.Target(), len(eins.Courses))
	}

	o, _ = f.rowsOf(t, deans, 2028, "")
	if o.WinterPlanned || o.SummerPlanned {
		t.Errorf("a study year nobody planned reads as planned: winter %v, summer %v",
			o.WinterPlanned, o.SummerPlanned)
	}

	if _, err := f.service.BigCourseOverview(t.Context(), deans, 2027, "XS"); !errors.Is(err, domain.ErrUnknownTerm) {
		t.Errorf("an unknown term answers %v, want ErrUnknownTerm", err)
	}
}

// Who reads which rows: the leads and the dean's office everybody's, everybody else their own —
// and the hours of the others reach them neither as a row nor inside their own.
func TestTheBigCourseOverviewIsFiltered(t *testing.T) {
	t.Parallel()

	f := newBigCourseFixture(t)
	for _, tc := range []struct {
		name  string
		actor principal.Actor
		want  []string
	}{
		{"a colleague", testdata.Zwei.Actor(principal.KindInteractive, "LECTURER"), []string{"Prof Zwei"}},
		{"the dean's office by plain token", testdata.Eins.Actor(principal.KindToken, "DEANS_OFFICE"),
			[]string{"Prof Eins"}},
		{"somebody who is not a professor", testdata.Fuenf.Actor(principal.KindInteractive, "LECTURER"), nil},
		{"the honorary professor", testdata.Drei.Actor(principal.KindInteractive, "LECTURER"), nil},
		{"the dean's office", testdata.Fuenf.Actor(principal.KindInteractive, "DEANS_OFFICE"),
			[]string{"Prof Eins", "Prof Ohnekonto", "Prof Zwei"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o, _ := f.rows(t, tc.actor)
			got := []string{}
			for _, r := range o.Rows {
				got = append(got, r.Holder.Name)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("reads %v, want %v", got, tc.want)
			}
		})
	}

	// The own row of a colleague carries their own hours and nothing of anybody else's.
	o, _ := f.rows(t, testdata.Zwei.Actor(principal.KindToken, "LECTURER"))
	if len(o.Rows) != 1 || o.Rows[0].WinterHours != 6 {
		t.Errorf("Zwei by token reads %+v, want their own 6 hours", o.Rows)
	}
}

func programmeCodes(c domain.BigCourse) string {
	codes := make([]string, 0, len(c.Programmes))
	for _, p := range c.Programmes {
		codes = append(codes, p.Code)
	}
	return strings.Join(codes, ",")
}

// The same module held by the same professor in the same semester for two programmes is one
// course: a cohort of its own per programme, big by the cohort of one of them; and laboratories
// in two programmes, small in each, big by the hours summed over both. Held for a programme where
// it is an FWP elective, it adds neither a programme nor hours to the course.
func TestABigCourseCountsOnceAcrossProgrammes(t *testing.T) {
	t.Parallel()

	f := newBigCourseFixture(t)
	ctx := t.Context()
	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := f.schema.Pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("cannot run %q: %v", sql, err)
		}
		return id
	}
	pa := one(`SELECT id FROM programme WHERE code = 'PA'`)
	pb := one(`SELECT id FROM programme WHERE code = 'PB'`)
	pc := one(`INSERT INTO programme (code) VALUES ('PC') RETURNING id`)
	spo := func(programme uuid.UUID) uuid.UUID {
		return one(`SELECT id FROM spo WHERE programme_id = $1`, programme)
	}
	spoC := one(`INSERT INTO spo (programme_id, version) VALUES ($1, 2025) RETURNING id`, pc)
	summer := one(`SELECT id FROM semester WHERE code = '2028-SS'`)
	module := func(name string) uuid.UUID {
		id := one(`INSERT INTO module (home_programme_id, name) VALUES ($1, $2) RETURNING id`, pa, name)
		for _, s := range []uuid.UUID{spo(pa), spo(pb)} {
			one(`INSERT INTO module_offering (module_id, spo_id, is_duty, baskets)
				VALUES ($1, $2, true, '{}') RETURNING id`, id, s)
		}
		one(`INSERT INTO module_offering (module_id, spo_id, is_duty, baskets)
			VALUES ($1, $2, false, '{FWP}') RETURNING id`, id, spoC)
		return id
	}
	instance := func(module, programme uuid.UUID, track string) uuid.UUID {
		return one(`INSERT INTO course_instance (semester_id, module_id, programme_id, track)
			VALUES ($1, $2, $3, $4) RETURNING id`, summer, module, programme, track)
	}
	held := func(instance uuid.UUID, kind string, hours float64) {
		part := one(`INSERT INTO instance_part (course_instance_id, kind, teaching_hours)
			VALUES ($1, $2, $3) RETURNING id`, instance, kind, hours)
		one(`INSERT INTO assignment (instance_part_id, person_id) VALUES ($1, $2) RETURNING id`,
			part, testdata.Zwei.ID())
	}

	// A single cohort in each of PA and PB, Zwei holding both lectures: once, by cohort. The FWP
	// elective of PC adds nothing to the course and counts as hours only.
	mixed := module("Gemischt")
	held(instance(mixed, pa, ""), "LECTURE", 2)
	held(instance(mixed, pb, ""), "LECTURE", 2)
	held(instance(mixed, pc, ""), "LECTURE", 2)
	// Two cohorts in each programme with lectures of their own, Zwei holding a three-hour
	// laboratory in each programme: small in each, six hours together.
	labs := module("Verteilt")
	for _, p := range []uuid.UUID{pa, pb} {
		a := instance(labs, p, "A")
		instance(labs, p, "B")
		held(a, "LAB", 3)
	}

	_, rows := f.rows(t, testdata.Fuenf.Actor(principal.KindInteractive, "DEANS_OFFICE"))
	zwei := rows["Prof Zwei"]
	if zwei.SummerHours != 12 {
		t.Errorf("Zwei holds %v hours in the summer, want 12: every programme counts as hours", zwei.SummerHours)
	}
	got := []string{}
	for _, c := range zwei.Courses {
		got = append(got, c.SemesterCode+" "+programmeCodes(c)+" "+c.ModuleName+" "+
			string(c.Reason)+" "+strconv.FormatFloat(c.Hours, 'f', -1, 64))
	}
	want := []string{
		"2028-SS PA,PB Gemischt BY_COHORT 4",
		"2028-SS PA,PB Verteilt BY_HOURS 6",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Zwei's big courses are\n  %v\nwant\n  %v", got, want)
	}
}
