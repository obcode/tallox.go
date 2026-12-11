package domain

import "testing"

func TestTeacherKind(t *testing.T) {
	cases := []struct {
		name    string
		teacher Teacher
		want    TeacherKind
	}{
		{"professor of this faculty", Teacher{IsProfessor: true, Faculty: OwnFaculty}, TeacherKindOwnProfessor},
		{"faculty spelled loosely", Teacher{IsProfessor: true, Faculty: " fk07 "}, TeacherKindOwnProfessor},
		{"professor of another faculty", Teacher{IsProfessor: true, Faculty: "FK04"}, TeacherKindOtherFacultyProfessor},
		{"professor without a faculty", Teacher{IsProfessor: true}, TeacherKindProfessorFacultyUnknown},
		{"professor with a blank faculty", Teacher{IsProfessor: true, Faculty: "  "}, TeacherKindProfessorFacultyUnknown},
		{"lecturer on contract", Teacher{IsLecturerOnContract: true, Faculty: OwnFaculty}, TeacherKindLecturerOnContract},
		{"professor and on contract", Teacher{IsProfessor: true, IsLecturerOnContract: true, Faculty: OwnFaculty}, TeacherKindLecturerOnContract},
		{"honorary professor", Teacher{IsHonoraryProfessor: true}, TeacherKindHonoraryProfessor},
		{"honorary and on contract", Teacher{IsHonoraryProfessor: true, IsLecturerOnContract: true}, TeacherKindHonoraryProfessor},
		{"honorary and professor", Teacher{IsHonoraryProfessor: true, IsProfessor: true, Faculty: OwnFaculty}, TeacherKindHonoraryProfessor},
		{"staff only", Teacher{IsStaff: true, Faculty: OwnFaculty}, TeacherKindOther},
		{"no flags at all", Teacher{}, TeacherKindOther},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.teacher.Kind(); got != c.want {
				t.Errorf("Kind() = %s, want %s", got, c.want)
			}
		})
	}
}

// Every flag combination lands on exactly one of the kinds the schema names, so no teacher
// reaches the wire with a value the enum does not have.
func TestTeacherKindIsTotal(t *testing.T) {
	known := map[TeacherKind]bool{
		TeacherKindOwnProfessor: true, TeacherKindOtherFacultyProfessor: true,
		TeacherKindProfessorFacultyUnknown: true, TeacherKindHonoraryProfessor: true,
		TeacherKindLecturerOnContract: true, TeacherKindOther: true,
	}
	for bits := 0; bits < 16; bits++ {
		for _, faculty := range []string{"", OwnFaculty, "FK04"} {
			teacher := Teacher{
				IsProfessor:          bits&1 != 0,
				IsLecturerOnContract: bits&2 != 0,
				IsHonoraryProfessor:  bits&4 != 0,
				IsStaff:              bits&8 != 0,
				Faculty:              faculty,
			}
			if kind := teacher.Kind(); !known[kind] {
				t.Errorf("%+v: unknown kind %q", teacher, kind)
			}
		}
	}
}
