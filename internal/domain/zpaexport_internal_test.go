package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The fields that tell the ZPA who holds a part, for each kind of assignee: somebody the ZPA
// lists, somebody entered by hand (also after the ZPA took the row over), an account found by its
// address, and an account Tallox has no teacher row for.
func TestTheExportSaysWhoTeachesOnAContractAndWhoEnteredThem(t *testing.T) {
	t.Parallel()

	lead := &TeacherEnteredBy{Name: "Prof. Vier", Mail: "prof.vier@example.org"}
	zpa := Teacher{ID: uuid.New(), Mail: "prof.sieben@example.org", ZPAID: "203"}
	local := Teacher{ID: uuid.New(), Mail: "lb.neun@example.org", IsLecturerOnContract: true,
		EnteredByHand: true, EnteredBy: lead}
	adopted := Teacher{ID: uuid.New(), Mail: "lb.zehn@example.org", IsLecturerOnContract: true,
		ZPAID: "299", EnteredBy: lead}
	account := Teacher{ID: uuid.New(), Mail: "prof.eins@example.org", ZPAID: "201"}

	instance := CourseInstance{ID: uuid.New(), Programme: Programme{Code: "IF"}}
	var assignments []Assignment
	assignees := map[string]Assignee{
		"zpa":        {TeacherID: zpa.ID, Name: "Sieben", Mail: zpa.Mail},
		"local":      {TeacherID: local.ID, Name: "Neun", Mail: local.Mail},
		"adopted":    {TeacherID: adopted.ID, Name: "Zehn", Mail: adopted.Mail},
		"account":    {PersonID: uuid.New(), Name: "Eins", Mail: "Prof.Eins@example.org"},
		"no teacher": {PersonID: uuid.New(), Name: "Zwei", Mail: "prof.zwei@example.org"},
	}
	partOf := map[uuid.UUID]string{}
	position := 0
	for name, who := range assignees {
		part := InstancePart{ID: uuid.New(), Position: position}
		position++
		partOf[part.ID] = name
		instance.Parts = append(instance.Parts, part)
		assignments = append(assignments, Assignment{ID: uuid.New(), Part: part, Assignee: who})
	}

	doc := buildZPAExport(zpaExportInput{
		semester:    Semester{Code: "2027-SS"},
		instances:   []CourseInstance{instance},
		assignments: assignments,
		teachers:    []Teacher{zpa, local, adopted, account},
		now:         time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC),
	})

	type want struct {
		zpaID     string
		contract  *bool
		enteredBy *ZPAExportEnteredBy
	}
	yes, no := true, false
	by := &ZPAExportEnteredBy{Name: lead.Name, Mail: lead.Mail}
	wants := map[string]want{
		"zpa":        {zpaID: "203", contract: &no},
		"local":      {contract: &yes, enteredBy: by},
		"adopted":    {zpaID: "299", contract: &yes, enteredBy: by},
		"account":    {zpaID: "201", contract: &no},
		"no teacher": {},
	}
	for _, p := range doc.Instances[0].Parts {
		name := partOf[uuid.MustParse(p.ID)]
		w, a := wants[name], p.Assignment
		if a == nil {
			t.Fatalf("%s: no assignment", name)
		}
		if got := deref(a.ZpaID); got != w.zpaID {
			t.Errorf("%s: zpaId = %q, want %q", name, got, w.zpaID)
		}
		if (a.IsLecturerOnContract == nil) != (w.contract == nil) ||
			(w.contract != nil && *a.IsLecturerOnContract != *w.contract) {
			t.Errorf("%s: isLecturerOnContract = %v, want %v", name, a.IsLecturerOnContract, w.contract)
		}
		if (a.EnteredBy == nil) != (w.enteredBy == nil) ||
			(w.enteredBy != nil && *a.EnteredBy != *w.enteredBy) {
			t.Errorf("%s: enteredBy = %+v, want %+v", name, a.EnteredBy, w.enteredBy)
		}
		if (a.CreatedBy == nil) != (w.enteredBy == nil) ||
			(w.enteredBy != nil && *a.CreatedBy != *w.enteredBy) {
			t.Errorf("%s: createdBy = %+v, want %+v", name, a.CreatedBy, w.enteredBy)
		}
	}

	// On the wire, both keys are always there: null rather than missing, like every other key of
	// the format.
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"isLecturerOnContract":null`, `"enteredBy":null`,
		`"enteredBy":{"name":"Prof. Vier","mail":"prof.vier@example.org"}`, `"createdBy":null`,
		`"createdBy":{"name":"Prof. Vier","mail":"prof.vier@example.org"}`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("the document lacks %s", key)
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
