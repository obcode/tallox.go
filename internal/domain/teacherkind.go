package domain

import "strings"

// TeacherKind is what kind of teacher somebody is, from the timetabling office's point of view:
// a professor of this faculty, of another one, a lecturer on contract.
//
// Folded from the source's flags and faculty on every read, never stored — the same reason
// Teacher.IsUser is derived: there is nothing to keep in step.
type TeacherKind string

const (
	// TeacherKindOwnProfessor is a professor whose record names this faculty (OwnFaculty).
	TeacherKindOwnProfessor TeacherKind = "OWN_PROFESSOR"
	// TeacherKindOtherFacultyProfessor is a professor whose record names another faculty.
	TeacherKindOtherFacultyProfessor TeacherKind = "OTHER_FACULTY_PROFESSOR"
	// TeacherKindProfessorFacultyUnknown is a professor whose record names no faculty, which is
	// more than half of them. Deliberately not guessed: an interface shows it as unknown.
	TeacherKindProfessorFacultyUnknown TeacherKind = "PROFESSOR_FACULTY_UNKNOWN"
	// TeacherKindHonoraryProfessor is an honorary professor.
	TeacherKindHonoraryProfessor TeacherKind = "HONORARY_PROFESSOR"
	// TeacherKindLecturerOnContract is a lecturer on contract.
	TeacherKindLecturerOnContract TeacherKind = "LECTURER_ON_CONTRACT"
	// TeacherKindOther is staff, or a record without any of the flags.
	TeacherKindOther TeacherKind = "OTHER"
)

// Kind folds the flags and the faculty into one TeacherKind.
//
// An honorary professorship outranks a contract, and both outrank a professorship: somebody the
// source flags as professor and as lecturer on contract teaches here on the contract. That is the
// reading the big-courses rule takes, where a professor is a professor and neither of the other
// two. The faculty is compared without regard to case or surrounding space.
func (t Teacher) Kind() TeacherKind {
	switch {
	case t.IsHonoraryProfessor:
		return TeacherKindHonoraryProfessor
	case t.IsLecturerOnContract:
		return TeacherKindLecturerOnContract
	case !t.IsProfessor:
		return TeacherKindOther
	}
	faculty := strings.TrimSpace(t.Faculty)
	switch {
	case faculty == "":
		return TeacherKindProfessorFacultyUnknown
	case strings.EqualFold(faculty, OwnFaculty):
		return TeacherKindOwnProfessor
	default:
		return TeacherKindOtherFacultyProfessor
	}
}
