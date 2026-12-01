package domain

import (
	"context"
	"errors"
	"sort"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// Big courses: the faculty council's rule that whoever teaches a lot over a study year also holds
// big compulsory or basket courses in it. Decided by the council, made checkable here on
// 2026-11-23:
//
//   - The hours are the teaching hours assigned in the planning, averaged over the winter and the
//     summer of a study year — not the deputat, which also carries theses and reductions.
//   - From BigCourseLoadForTwo hours on average the target is two big courses in the study year,
//     from BigCourseLoadForOne one, below that the rule does not apply.
//   - A course is one module in one programme in one semester, across the cohorts of that
//     programme. Held in the winter and again in the summer, or in two programmes, it counts
//     twice. (Changed on 2026-12-01, see below.)
//   - It is big when it is compulsory there or in a basket other than the FWP electives, and
//     either the professor holds at least BigCourseHours of it themselves, or it reaches the
//     whole cohort (a single cohort, or a lecture held once for all) and the professor holds that
//     lecture. A two-hour lecture with one laboratory group is the small course the rule is
//     drawn against.
//   - Professors only: neither honorary professors nor lecturers on contract.
//
// Refined with the faculty on 2026-11-28:
//
//   - Seminars are not big, like the FWP electives: neither a module the ZPA types as a seminar
//     nor a course where the professor holds seminar parts only. Their hours still count.
//   - Professors of this faculty only (OwnFaculty). One whose record names no faculty stays when
//     they are a colleague here (an account with LECTURER or a subject group).
//   - The overview can be read for one semester instead of the study year: that semester's hours
//     and big courses, the same thresholds. A study year whose winter is not planned yet would
//     otherwise halve everybody's average.
//
// Changed on 2026-12-01, as the faculty council's rule reads: the same module held by the same
// professor in the same semester is one course, however many programmes or cohorts it serves (a
// cohort mixed from two programmes, or a cohort of its own per programme). Its hours are summed
// over the programmes where it qualifies, and it is big when that sum reaches BigCourseHours or
// when it reaches the whole cohort of one of them with the professor holding the lecture —
// merging programmes never turns a big course small. Winter and summer still count twice.
//
// The status is advice for the planning and blocks nothing.

const (
	// BigCourseHours is how much of a course a professor holds themselves for it to be big by
	// hours.
	BigCourseHours = 6.0
	// BigCourseLoadForOne is the average teaching from which one big course is the target.
	BigCourseLoadForOne = 10.0
	// BigCourseLoadForTwo is the average teaching from which two big courses are the target.
	BigCourseLoadForTwo = 20.0
	// OwnFaculty is this faculty as the examination office's teacher records name it.
	OwnFaculty = "FK07"
)

// BigCourseReason is why a course counts as big.
type BigCourseReason string

const (
	// BigCourseByHours means the professor holds at least BigCourseHours of it.
	BigCourseByHours BigCourseReason = "BY_HOURS"
	// BigCourseByCohort means it reaches the whole cohort and the professor holds the lecture.
	BigCourseByCohort BigCourseReason = "BY_COHORT"
)

// BigCourseStatus is whether a professor meets the target.
type BigCourseStatus string

const (
	// BigCourseFulfilled means at least as many big courses as the target.
	BigCourseFulfilled BigCourseStatus = "FULFILLED"
	// BigCourseNotFulfilled means fewer.
	BigCourseNotFulfilled BigCourseStatus = "NOT_FULFILLED"
	// BigCourseNotApplicable means the average is below BigCourseLoadForOne.
	BigCourseNotApplicable BigCourseStatus = "NOT_APPLICABLE"
)

// BigCourseHolding is what one professor holds of one module in one programme in one semester,
// across the programme's cohorts of it. As the store reads it; Big decides.
type BigCourseHolding struct {
	TeacherID    uuid.UUID
	SemesterCode string
	ModuleID     uuid.UUID
	ModuleName   string
	Programme    Programme
	// Hours are the teaching hours of the professor's own parts.
	Hours float64
	// HoldsLecture: the professor holds a lecture part.
	HoldsLecture bool
	// SharedLecture: that lecture is held once for every cohort.
	SharedLecture bool
	// Cohorts is how many cohorts of the module the programme plans in the semester.
	Cohorts int
	// Eligible: compulsory in the programme, or in a basket other than the FWP electives.
	Eligible bool
}

// Big reports whether the holding is a big course, and why. Hours win over the cohort when both
// hold, because they are the stronger statement about the professor's own share.
func (h BigCourseHolding) Big() (BigCourseReason, bool) {
	switch {
	case !h.Eligible:
		return "", false
	case h.Hours >= BigCourseHours:
		return BigCourseByHours, true
	case h.HoldsLecture && (h.Cohorts <= 1 || h.SharedLecture):
		return BigCourseByCohort, true
	default:
		return "", false
	}
}

// BigCourse is one big course counted for a professor: one module in one semester.
type BigCourse struct {
	SemesterCode string
	ModuleID     uuid.UUID
	ModuleName   string
	// Programmes are the ones it qualifies in, by code. Never empty.
	Programmes []Programme
	// Hours are the professor's hours of it, summed over Programmes.
	Hours  float64
	Reason BigCourseReason
}

// bigCourseOf decides whether the holdings of one module in one semester — one per programme — make
// a big course. Only the programmes where it qualifies count: their hours are summed, and the
// whole cohort of any one of them is enough. Hours win over the cohort, as in Big.
func bigCourseOf(holdings []BigCourseHolding) (BigCourse, bool) {
	var (
		course   BigCourse
		byCohort bool
	)
	for _, h := range holdings {
		if !h.Eligible {
			continue
		}
		if course.Programmes == nil {
			course.SemesterCode, course.ModuleID, course.ModuleName =
				h.SemesterCode, h.ModuleID, h.ModuleName
		}
		course.Programmes = append(course.Programmes, h.Programme)
		course.Hours += h.Hours
		if reason, big := h.Big(); big && reason == BigCourseByCohort {
			byCohort = true
		}
	}
	switch {
	case len(course.Programmes) == 0:
		return BigCourse{}, false
	case course.Hours >= BigCourseHours:
		course.Reason = BigCourseByHours
	case byCohort:
		course.Reason = BigCourseByCohort
	default:
		return BigCourse{}, false
	}
	sort.SliceStable(course.Programmes, func(i, j int) bool {
		return course.Programmes[i].Code < course.Programmes[j].Code
	})
	return course, true
}

// BigCourseProfessor is one professor of the roster, as the store reads it.
type BigCourseProfessor struct {
	// Holder names the professor: the account where there is one, and the teacher record always.
	Holder        Assignee
	SubjectGroups []SubjectGroupRef
}

// BigCourseRow is one professor's study year, or one semester of it.
type BigCourseRow struct {
	BigCourseProfessor
	// Term is the basis: empty for the study year, else the one semester read.
	Term        Term
	WinterHours float64
	SummerHours float64
	Courses     []BigCourse
}

// AverageHours is the mean of the two semesters, or the one semester's hours when the row is
// read for a term.
func (r BigCourseRow) AverageHours() float64 {
	switch r.Term {
	case TermWinter:
		return r.WinterHours
	case TermSummer:
		return r.SummerHours
	default:
		return (r.WinterHours + r.SummerHours) / 2
	}
}

// Target is how many big courses the rule asks of this professor.
func (r BigCourseRow) Target() int {
	switch avg := r.AverageHours(); {
	case avg >= BigCourseLoadForTwo:
		return 2
	case avg >= BigCourseLoadForOne:
		return 1
	default:
		return 0
	}
}

// Actual is how many big courses were counted.
func (r BigCourseRow) Actual() int { return len(r.Courses) }

// Status is whether the target is met.
func (r BigCourseRow) Status() BigCourseStatus {
	switch target := r.Target(); {
	case target == 0:
		return BigCourseNotApplicable
	case r.Actual() >= target:
		return BigCourseFulfilled
	default:
		return BigCourseNotFulfilled
	}
}

// BigCourseOverview is a study year's overview.
type BigCourseOverview struct {
	StudyYear int
	// Term is the basis: empty for the study year, else the one semester read.
	Term Term
	// Provisional is true while a semester of the basis has not reached the assignment: the
	// figures then stand on a planning that is still being made.
	Provisional bool
	// WinterPlanned and SummerPlanned say whether the semester has any course instance at all.
	WinterPlanned bool
	SummerPlanned bool
	Rows          []BigCourseRow
}

// BigCourseRead is what one overview reads: the semesters (one of them empty when the overview
// is for a term) and the faculty whose professors are listed.
type BigCourseRead struct {
	Winter  string
	Summer  string
	Faculty string
}

// BigCourseStore is what the overview needs from persistence. Part of AssignmentStore.
type BigCourseStore interface {
	// BigCourseRoster lists the professors of the study year the filter allows.
	BigCourseRoster(ctx context.Context, read BigCourseRead, filter policy.BigCourseFilter,
	) ([]BigCourseProfessor, error)
	// BigCourseHoldings lists what they hold, one entry per semester, module and programme.
	BigCourseHoldings(ctx context.Context, read BigCourseRead, filter policy.BigCourseFilter,
	) ([]BigCourseHolding, error)
	// SemesterHasInstances says whether any course instance is declared in the semester.
	SemesterHasInstances(ctx context.Context, code string) (bool, error)
}

// ErrUnknownTerm is a term that is neither the winter nor the summer.
var ErrUnknownTerm = errors.New("a term is WS or SS")

// BigCourseOverview builds the overview of one study year for this actor: every professor for the
// dean's office and the leads, one's own row for everybody else (policy.BigCourseVisibility).
// With a term, of that semester alone; an empty term means the whole study year.
func (s *AssignmentService) BigCourseOverview(ctx context.Context, actor principal.Actor,
	studyYear int, term Term,
) (*BigCourseOverview, error) {
	if !actor.Authenticated() {
		return nil, ErrNotAuthenticated
	}
	if term != "" && term != TermWinter && term != TermSummer {
		return nil, ErrUnknownTerm
	}
	winter, err := s.semesters.ByCode(ctx, actor, SemesterCode(studyYear, TermWinter))
	if err != nil {
		return nil, err
	}
	summer, err := s.semesters.ByCode(ctx, actor, SemesterCode(studyYear+1, TermSummer))
	if err != nil {
		return nil, err
	}
	winterPlanned, err := s.store.SemesterHasInstances(ctx, winter.Code)
	if err != nil {
		return nil, err
	}
	summerPlanned, err := s.store.SemesterHasInstances(ctx, summer.Code)
	if err != nil {
		return nil, err
	}

	read := BigCourseRead{Winter: winter.Code, Summer: summer.Code, Faculty: OwnFaculty}
	provisional := winter.Phase.Before(policy.PhaseAssignment) ||
		summer.Phase.Before(policy.PhaseAssignment)
	switch term {
	case TermWinter:
		read.Summer = ""
		provisional = winter.Phase.Before(policy.PhaseAssignment)
	case TermSummer:
		read.Winter = ""
		provisional = summer.Phase.Before(policy.PhaseAssignment)
	}

	filter := policy.BigCourseVisibility(actor)
	roster, err := s.store.BigCourseRoster(ctx, read, filter)
	if err != nil {
		return nil, err
	}
	holdings, err := s.store.BigCourseHoldings(ctx, read, filter)
	if err != nil {
		return nil, err
	}
	return &BigCourseOverview{
		StudyYear:     studyYear,
		Term:          term,
		Provisional:   provisional,
		WinterPlanned: winterPlanned,
		SummerPlanned: summerPlanned,
		Rows:          bigCourseRows(roster, holdings, winter.Code, term),
	}, nil
}

// bigCourseRows puts holdings onto the roster, in the roster's order. A holding of somebody not on
// the roster is dropped: both reads carry the same filter, so that is a professor who left the
// roster between the two, and showing hours without a row would be worse than waiting a reload.
func bigCourseRows(roster []BigCourseProfessor, holdings []BigCourseHolding, winter string,
	term Term,
) []BigCourseRow {
	rows := make([]BigCourseRow, len(roster))
	byTeacher := make(map[uuid.UUID]*BigCourseRow, len(roster))
	for i, p := range roster {
		rows[i] = BigCourseRow{BigCourseProfessor: p, Term: term, Courses: []BigCourse{}}
		byTeacher[p.Holder.TeacherID] = &rows[i]
	}
	// The holdings of one module in one semester, in the order they first appear, so the courses
	// keep the store's order: winter first.
	type courseKey struct {
		teacher  uuid.UUID
		semester string
		module   uuid.UUID
	}
	var order []courseKey
	grouped := make(map[courseKey][]BigCourseHolding)
	for _, h := range holdings {
		row, ok := byTeacher[h.TeacherID]
		if !ok {
			continue
		}
		if h.SemesterCode == winter {
			row.WinterHours += h.Hours
		} else {
			row.SummerHours += h.Hours
		}
		k := courseKey{h.TeacherID, h.SemesterCode, h.ModuleID}
		if _, seen := grouped[k]; !seen {
			order = append(order, k)
		}
		grouped[k] = append(grouped[k], h)
	}
	for _, k := range order {
		if course, big := bigCourseOf(grouped[k]); big {
			row := byTeacher[k.teacher]
			row.Courses = append(row.Courses, course)
		}
	}
	return rows
}
