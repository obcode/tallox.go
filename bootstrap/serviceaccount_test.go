package bootstrap_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/obcode/tallox.go/bootstrap"
	"github.com/obcode/tallox.go/internal/auth"
	"github.com/obcode/tallox.go/internal/buildinfo"
	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/graphqltest"
	"github.com/obcode/tallox.go/internal/mail"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Service accounts and the export they exist for (2026-12-10), through the assembled handler.
//
// The claims: an administrator in a browser creates the account and its tokens, nobody else and
// nothing else does; the token reaches zpaExport and buildInfo and nothing at all besides; the
// export it reads is what any account reads — no assignment before publication; the account
// cannot sign in; switching it off or revoking the token stops it at once.

// exportHandler is the fixture's schema with every service the export and the administration
// need, wired the way Serve wires them.
func exportHandler(f assignmentAPIFixture) http.Handler {
	s := f.schema
	modules := store.NewModules(s.Pool)
	planning := domain.NewSemesterService(store.NewSemesters(s.Pool), nil)
	return bootstrap.Handler(bootstrap.Options{
		Build: buildinfo.Info{Version: "test", Commit: "abc"},
		Auth: auth.Config{
			Mode:   auth.ModeProxy,
			Users:  store.NewDirectory(s.Pool),
			Tokens: store.NewDirectory(s.Pool),
		},
		Tokens:        domain.NewTokenService(store.NewTokens(s.Pool), nil),
		Services:      domain.NewServiceAccountService(store.NewTokens(s.Pool), store.NewTokens(s.Pool), nil),
		People:        domain.NewPeopleService(store.NewPeople(s.Pool), nil),
		Planning:      planning,
		Catalogue:     domain.NewCatalogueService(modules, domain.ModuleHandbook{}),
		Demand:        domain.NewDemandService(store.NewDemand(s.Pool, modules), modules, planning),
		SubjectGroups: domain.NewSubjectGroupService(store.NewSubjectGroups(s.Pool)),
		Wishes:        domain.NewWishService(store.NewWishes(s.Pool), planning),
		Marks:         domain.NewPlanningMarkService(store.NewPlanningMarks(s.Pool), planning),
		Staffing:      domain.NewAssignmentService(store.NewAssignments(s.Pool), planning),
		Notifications: domain.NewNotificationService(store.NewNotifications(s.Pool)),
		Announcements: domain.NewAnnouncementService(store.NewNotifications(s.Pool),
			mail.NewRenderer("https://tallox.example.org"), nil),
	})
}

const (
	createServiceAccountMutation = `mutation($n: String!) {
		createServiceAccount(name: $n) { id name active tokens { id } }
	}`
	createServiceTokenMutation = `mutation($a: ID!, $d: String!, $days: Int) {
		createServiceAccountToken(account: $a, description: $d, expiresInDays: $days) {
			secret token { id scopes fullReach expiresAt }
		}
	}`
	zpaExportQuery = `query($s: String!) { zpaExport(semester: $s) }`
)

type exportDoc struct {
	Format    string
	Version   int
	Semester  string
	Server    struct{ Version, Commit string }
	Readiness []struct {
		Programme         string
		ReviewCompletedAt *string
		Ready             bool
	}
	Instances []struct {
		ID        string
		Programme string
		Module    struct {
			ZpaID  *string
			Source string
		}
		Parts []struct {
			ID         string
			Kind       string
			Assignment *struct {
				Name                 string
				Mail                 *string
				PersonID             *string
				TeacherID            *string
				ZpaID                *string
				IsLecturerOnContract *bool
				EnteredBy            *struct{ Name, Mail string }
				CreatedBy            *struct{ Name, Mail string }
				Confirmation         *struct{ State string }
			}
		}
	}
}

func readExport(t *testing.T, c *graphqltest.Client, semester string) (exportDoc, string) {
	t.Helper()
	resp := c.Do(t, zpaExportQuery, map[string]any{"s": semester})
	if resp.Failed() {
		t.Fatalf("zpaExport failed: %s", resp.Body)
	}
	var out struct{ ZpaExport exportDoc }
	resp.Decode(t, &out)
	return out.ZpaExport, resp.Body
}

// serviceAccount creates an account and a token for it as the administrator, and returns the
// account id and the token's plaintext.
func serviceAccount(t *testing.T, h http.Handler, name string) (string, string) {
	t.Helper()
	admin := graphqltest.New(h).AsUser(testdata.Sechs.Mail).On(graphqltest.Browser)

	var created struct{ CreateServiceAccount struct{ ID string } }
	admin.MustQuery(t, createServiceAccountMutation, map[string]any{"n": name}, &created)

	var minted struct {
		CreateServiceAccountToken struct {
			Secret string
			Token  struct {
				Scopes    []string
				FullReach bool
				ExpiresAt time.Time
			}
		}
	}
	admin.MustQuery(t, createServiceTokenMutation,
		map[string]any{"a": created.CreateServiceAccount.ID, "d": "zpa-test", "days": nil}, &minted)
	tok := minted.CreateServiceAccountToken
	if len(tok.Token.Scopes) != 1 || tok.Token.Scopes[0] != "EXPORT:READ" || tok.Token.FullReach {
		t.Fatalf("a service account token carries %v, fullReach=%v; want EXPORT:READ alone",
			tok.Token.Scopes, tok.Token.FullReach)
	}
	if !domain.NeverExpires(tok.Token.ExpiresAt) {
		t.Errorf("a service account token expires at %s by default, want never", tok.Token.ExpiresAt)
	}
	return created.CreateServiceAccount.ID, tok.Secret
}

func TestAServiceAccountReadsTheExportAsAnyAccountWould(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Drei, []string{"LECTURER", "SUBJECT_GROUP_LEAD"}},
		grants{testdata.Sechs, []string{"ADMIN"}},
	)
	f.leadGroup(t, testdata.Drei, f.group)
	h := exportHandler(f)
	_, secret := serviceAccount(t, h, "ZPA Stundenplanung")
	svc := graphqltest.New(h).WithToken(secret)

	// The lecture to somebody with an account, the lab to somebody without one.
	f.fill(t, testdata.Drei, f.lecture, testdata.Eins)
	notAdmitted := teacherIDOf(t, f.schema, storetest.FixtureTeacherNotAdmitted)
	graphqltest.New(h).AsUser(testdata.Drei.Mail).MustQuery(t,
		`mutation($p: ID!, $t: ID) { setAssignment(instancePartId: $p, teacherId: $t) { id } }`,
		map[string]any{"p": f.lab, "t": notAdmitted.String()}, nil)

	// Before publication: the demand, and nobody on it.
	doc, body := readExport(t, svc, f.semester)
	if doc.Format != "tallox-zpa-export" || doc.Version != 1 || doc.Semester != f.semester {
		t.Fatalf("not the export document: %s", body)
	}
	if doc.Server.Version != "test" || doc.Server.Commit != "abc" {
		t.Errorf("server = %+v, want the build stamp", doc.Server)
	}
	if len(doc.Instances) != 1 || len(doc.Instances[0].Parts) != 2 {
		t.Fatalf("want the one instance with its two parts: %s", body)
	}
	if zpa := doc.Instances[0].Module.ZpaID; zpa == nil || *zpa != "101" {
		t.Errorf("module zpaId = %v, want the catalogue's", zpa)
	}
	for _, p := range doc.Instances[0].Parts {
		if p.Assignment != nil {
			t.Errorf("before publication a service account reads the assignment of %s", p.Kind)
		}
	}
	graphqltest.AssertNoLeak(t, body, testdata.Eins.Mail, testdata.Eins.ID().String())
	if len(doc.Readiness) != 1 || doc.Readiness[0].Ready {
		t.Errorf("readiness = %+v, want one programme, not ready", doc.Readiness)
	}

	// Published and reviewed: both parts, with the examination office's ids, and ready.
	f.publish(t)
	if _, err := f.schema.Pool.Exec(t.Context(),
		`INSERT INTO review_completion (semester_id, programme_id)
		 SELECT s.id, p.id FROM semester s, programme p WHERE s.code = $1 AND p.code = $2`,
		f.semester, f.programme); err != nil {
		t.Fatalf("cannot record the review: %v", err)
	}
	doc, body = readExport(t, svc, f.semester)
	byKind := map[string]int{}
	for i, p := range doc.Instances[0].Parts {
		byKind[p.Kind] = i
	}
	lecture := doc.Instances[0].Parts[byKind["LECTURE"]].Assignment
	lab := doc.Instances[0].Parts[byKind["LAB"]].Assignment
	if lecture == nil || lab == nil {
		t.Fatalf("after publication both parts should be filled: %s", body)
	}
	if lecture.Mail == nil || *lecture.Mail != testdata.Eins.Mail || lecture.PersonID == nil {
		t.Errorf("lecture = %+v, want the account", lecture)
	}
	if lecture.ZpaID == nil || *lecture.ZpaID != "201" {
		t.Errorf("lecture zpaId = %v, want the teacher's id, found by the address", lecture.ZpaID)
	}
	if lab.TeacherID == nil || lab.ZpaID == nil || *lab.ZpaID != "203" {
		t.Errorf("lab = %+v, want the teacher with its zpaId", lab)
	}
	if lecture.Confirmation != nil {
		t.Error("a service account reads a confirmation, which needs full reach")
	}
	if !doc.Readiness[0].Ready || doc.Readiness[0].ReviewCompletedAt == nil {
		t.Errorf("readiness = %+v, want ready after review and publication", doc.Readiness[0])
	}
}

// The token reaches the export and the build stamp. Everything else is refused before a resolver
// runs — also what any account reads, also the caller's own profile.
func TestAServiceAccountReachesNothingButTheExport(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t, grants{testdata.Sechs, []string{"ADMIN"}})
	h := exportHandler(f)
	_, secret := serviceAccount(t, h, "ZPA")
	svc := graphqltest.New(h).WithToken(secret)

	svc.MustQuery(t, `{ buildInfo { version } }`, nil, nil)
	svc.MustQuery(t, zpaExportQuery, map[string]any{"s": f.semester}, nil)

	for _, q := range []string{
		`{ me { mail } }`,
		`{ semesters { code } }`,
		`query($s: String!) { courseInstances(semester: $s) { id } }`,
		`query($s: String!) { assignments(semester: $s) { id } }`,
		`query($s: String!) { wishes(semester: $s) { id } }`,
		`{ teachers { id } }`,
		`{ myTokens { id } }`,
		`{ serviceAccounts { id } }`,
		`mutation($p: ID!) { setAssignment(instancePartId: $p) { id } }`,
		`mutation { createPersonalAccessToken(description: "x") { secret } }`,
	} {
		vars := map[string]any{"s": f.semester, "p": f.lab}
		assertRefusal(t, svc.Do(t, q, vars), "INSUFFICIENT_SCOPE")
	}
}

// Nobody signs in as a service account — not even through the header a developer uses to look
// at the application as somebody else.
func TestAServiceAccountCannotSignIn(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t, grants{testdata.Sechs, []string{"ADMIN"}})
	h := exportHandler(f)
	id, _ := serviceAccount(t, h, "ZPA")

	var address string
	if err := f.schema.Pool.QueryRow(t.Context(),
		`SELECT mail FROM person WHERE id = $1`, id).Scan(&address); err != nil {
		t.Fatalf("cannot read the account's address: %v", err)
	}
	if !strings.HasSuffix(address, "@service.invalid") {
		t.Errorf("a service account's address is %q, want one under .invalid", address)
	}
	resp := graphqltest.New(h).AsUser(address).On(graphqltest.Browser).Do(t, `{ me { mail } }`, nil)
	if !resp.Failed() && resp.HTTPStatus == http.StatusOK && !strings.Contains(resp.Body, `"me":null`) {
		t.Errorf("a browser signed in as the service account: %s", resp.Body)
	}

	// And the account is no person on the administration screen.
	var people struct{ People []struct{ Mail string } }
	graphqltest.New(h).AsUser(testdata.Sechs.Mail).On(graphqltest.Browser).
		MustQuery(t, `{ people(includeInactive: true) { mail } }`, nil, &people)
	for _, p := range people.People {
		if strings.EqualFold(p.Mail, address) {
			t.Error("the service account is listed among the people")
		}
	}
}

// Administered by an administrator in a browser, and by nobody and nothing else.
func TestServiceAccountsAreAdministeredInTheBrowserByAnAdministrator(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Sechs, []string{"ADMIN"}},
		grants{testdata.Zwei, []string{"LECTURER"}},
	)
	h := exportHandler(f)
	id, _ := serviceAccount(t, h, "ZPA")

	colleague := graphqltest.New(h).AsUser(testdata.Zwei.Mail).On(graphqltest.Browser)
	assertRefusal(t, colleague.Do(t, `{ serviceAccounts { id } }`, nil), "FORBIDDEN")
	assertRefusal(t, colleague.Do(t, createServiceAccountMutation, map[string]any{"n": "X"}), "FORBIDDEN")
	assertRefusal(t, colleague.Do(t, createServiceTokenMutation,
		map[string]any{"a": id, "d": "x", "days": nil}), "FORBIDDEN")

	for name, c := range map[string]*graphqltest.Client{
		"plain token": graphqltest.New(h).WithToken(testdata.Sechs.Token),
		"full reach":  graphqltest.New(h).WithToken(fullReachToken(t, f.schema, testdata.Sechs)),
	} {
		t.Run(name, func(t *testing.T) {
			var out struct{ ServiceAccounts []struct{ ID string } }
			c.MustQuery(t, `{ serviceAccounts { id } }`, nil, &out)
			if out.ServiceAccounts != nil {
				t.Errorf("an administrator's token lists the service accounts: %v", out.ServiceAccounts)
			}
			assertRefusal(t, c.Do(t, createServiceTokenMutation,
				map[string]any{"a": id, "d": "x", "days": nil}), "INTERACTIVE_ONLY")
		})
	}

	admin := graphqltest.New(h).AsUser(testdata.Sechs.Mail).On(graphqltest.Browser)
	// A person's token keeps its ceiling; "never" is the service accounts' alone.
	assertRefusal(t, admin.Do(t, `mutation { createPersonalAccessToken(description: "x", expiresInDays: 366) { secret } }`, nil),
		"TOKEN_LIFETIME_OUT_OF_RANGE")

	assertRefusal(t, admin.Do(t, createServiceAccountMutation, map[string]any{"n": "zpa"}),
		"SERVICE_ACCOUNT_EXISTS")
	assertRefusal(t, admin.Do(t, createServiceAccountMutation, map[string]any{"n": "  "}),
		"SERVICE_ACCOUNT_NAME_REQUIRED")
	assertRefusal(t, admin.Do(t, createServiceTokenMutation,
		map[string]any{"a": testdata.Zwei.ID().String(), "d": "x", "days": nil}), "SERVICE_ACCOUNT_NOT_FOUND")
	assertRefusal(t, admin.Do(t, createServiceTokenMutation,
		map[string]any{"a": id, "d": "x", "days": 366}), "TOKEN_LIFETIME_OUT_OF_RANGE")

	// An end, when the administrator asks for one.
	var bounded struct {
		CreateServiceAccountToken struct{ Token struct{ ExpiresAt time.Time } }
	}
	admin.MustQuery(t, createServiceTokenMutation, map[string]any{"a": id, "d": "Probe", "days": 30}, &bounded)
	if days := time.Until(bounded.CreateServiceAccountToken.Token.ExpiresAt).Hours() / 24; days < 29 || days > 31 {
		t.Errorf("a 30-day service account token lives %.0f days", days)
	}

	var listed struct {
		ServiceAccounts []struct {
			Name   string
			Tokens []struct{ ID string }
		}
	}
	admin.MustQuery(t, `{ serviceAccounts { name tokens { id } } }`, nil, &listed)
	if len(listed.ServiceAccounts) != 1 || len(listed.ServiceAccounts[0].Tokens) != 2 {
		t.Errorf("serviceAccounts = %+v, want the one account with its two tokens", listed.ServiceAccounts)
	}
}

// Switching the account off stops its token at once; on again brings it back. Revoking ends it,
// and a person's token is not an administrator's to revoke here.
func TestAServiceAccountsTokenStopsWhenSwitchedOffOrRevoked(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t, grants{testdata.Sechs, []string{"ADMIN"}})
	h := exportHandler(f)
	id, secret := serviceAccount(t, h, "ZPA")
	svc := graphqltest.New(h).WithToken(secret)
	admin := graphqltest.New(h).AsUser(testdata.Sechs.Mail).On(graphqltest.Browser)
	vars := map[string]any{"s": f.semester}
	works := func() bool { return !svc.Do(t, zpaExportQuery, vars).Failed() }

	if !works() {
		t.Fatal("a fresh token does not work")
	}
	setActive := `mutation($id: ID!, $a: Boolean!) { setServiceAccountActive(id: $id, active: $a) { active } }`
	admin.MustQuery(t, setActive, map[string]any{"id": id, "a": false}, nil)
	if works() {
		t.Error("the token of a switched-off account still works")
	}
	admin.MustQuery(t, setActive, map[string]any{"id": id, "a": true}, nil)
	if !works() {
		t.Error("the token does not come back with its account")
	}

	parsed, err := auth.ParseToken(secret)
	if err != nil {
		t.Fatalf("the secret does not parse: %v", err)
	}
	own, err := auth.ParseToken(testdata.Sechs.Token)
	if err != nil {
		t.Fatalf("the fixture token does not parse: %v", err)
	}
	revoke := `mutation($id: ID!) { revokeServiceAccountToken(id: $id) { revokedAt } }`
	assertRefusal(t, admin.Do(t, revoke, map[string]any{"id": own.ID}), "TOKEN_NOT_FOUND")
	admin.MustQuery(t, revoke, map[string]any{"id": parsed.ID}, nil)
	if works() {
		t.Error("a revoked token still works")
	}
}

// The export is one rule through every door: a planner's browser and full-reach token read the
// unpublished assignment and the confirmation, the same planner's plain token neither.
func TestTheExportFollowsTheDoorItIsReadThrough(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Drei, []string{"LECTURER", "SUBJECT_GROUP_LEAD"}},
	)
	f.leadGroup(t, testdata.Drei, f.group)
	h := exportHandler(f)
	f.fill(t, testdata.Drei, f.lecture, testdata.Eins)

	assigned := func(doc exportDoc) bool {
		for _, p := range doc.Instances[0].Parts {
			if p.Assignment != nil {
				return true
			}
		}
		return false
	}
	browser := graphqltest.New(h).AsUser(testdata.Drei.Mail).On(graphqltest.Browser)
	full := graphqltest.New(h).WithToken(fullReachToken(t, f.schema, testdata.Drei))
	plain := graphqltest.New(h).WithToken(testdata.Drei.Token)

	for name, c := range map[string]*graphqltest.Client{"browser": browser, "full reach": full} {
		if doc, body := readExport(t, c, f.semester); !assigned(doc) {
			t.Errorf("via %s the lead does not read the assignment it made: %s", name, body)
		}
	}
	doc, body := readExport(t, plain, f.semester)
	if assigned(doc) {
		t.Errorf("a plain token reads an unpublished assignment: %s", body)
	}
	graphqltest.AssertNoLeak(t, body, testdata.Eins.Mail)

	// The decoded document is the format, byte for byte what a file would hold: no wrapping.
	var raw map[string]json.RawMessage
	resp := browser.Do(t, zpaExportQuery, map[string]any{"s": f.semester})
	if err := json.Unmarshal(resp.Data, &raw); err != nil {
		t.Fatalf("cannot decode: %v", err)
	}
	if !strings.HasPrefix(string(raw["zpaExport"]), `{"format":"tallox-zpa-export","version":1,`) {
		t.Errorf("zpaExport is not the document as it is: %.120s", raw["zpaExport"])
	}
}

// Who teaches on a contract, and whom to ask about somebody entered by hand (2026-12-17): the
// same answer through every door that reads the assignment — the service account once published,
// the lead's browser and full-reach token before. A plain token reads neither before publication.
func TestTheExportSaysWhoEnteredALecturerOnContract(t *testing.T) {
	t.Parallel()

	f := assignmentHandler(t,
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Drei, []string{"LECTURER", "SUBJECT_GROUP_LEAD"}},
		grants{testdata.Sechs, []string{"ADMIN"}},
	)
	f.leadGroup(t, testdata.Drei, f.group)
	h := exportHandler(f)
	_, secret := serviceAccount(t, h, "ZPA Stundenplanung")
	lead := graphqltest.New(h).AsUser(testdata.Drei.Mail).On(graphqltest.Browser)

	// The lead enters a lecturer on contract and gives them the lab; the lecture goes to an
	// account the ZPA lists.
	const contractMail = "lb.neun@example.org"
	var entered struct{ CreateLocalTeacher struct{ ID string } }
	lead.MustQuery(t, `mutation($in: LocalTeacherInput!) { createLocalTeacher(input: $in) { id } }`,
		map[string]any{"in": map[string]any{"surname": "Neun", "givenName": "Lehrauftrag",
			"mail": contractMail}}, &entered)
	lead.MustQuery(t,
		`mutation($p: ID!, $t: ID) { setAssignment(instancePartId: $p, teacherId: $t) { id } }`,
		map[string]any{"p": f.lab, "t": entered.CreateLocalTeacher.ID}, nil)
	f.fill(t, testdata.Drei, f.lecture, testdata.Eins)

	check := func(t *testing.T, doc exportDoc, body string) {
		t.Helper()
		var lecture, lab *struct {
			Name                 string
			Mail                 *string
			PersonID             *string
			TeacherID            *string
			ZpaID                *string
			IsLecturerOnContract *bool
			EnteredBy            *struct{ Name, Mail string }
			CreatedBy            *struct{ Name, Mail string }
			Confirmation         *struct{ State string }
		}
		for _, p := range doc.Instances[0].Parts {
			switch p.Kind {
			case "LECTURE":
				lecture = p.Assignment
			case "LAB":
				lab = p.Assignment
			}
		}
		if lecture == nil || lab == nil {
			t.Fatalf("both parts should be filled: %s", body)
		}
		if lab.IsLecturerOnContract == nil || !*lab.IsLecturerOnContract || lab.ZpaID != nil {
			t.Errorf("lab = %+v, want a lecturer on contract without a zpaId", lab)
		}
		if by := lab.EnteredBy; by == nil || by.Mail != testdata.Drei.Mail || by.Name == "" {
			t.Errorf("lab entered by %+v, want the lead who entered the lecturer", by)
		}
		if by := lab.CreatedBy; by == nil || *by != *lab.EnteredBy {
			t.Errorf("lab createdBy %+v, want the same as enteredBy", by)
		}
		if lecture.IsLecturerOnContract == nil || *lecture.IsLecturerOnContract ||
			lecture.EnteredBy != nil || lecture.CreatedBy != nil {
			t.Errorf("lecture = %+v, want the account's teacher row: no contract, entered by nobody",
				lecture)
		}
	}

	browser := lead
	full := graphqltest.New(h).WithToken(fullReachToken(t, f.schema, testdata.Drei))
	plain := graphqltest.New(h).WithToken(testdata.Drei.Token)
	svc := graphqltest.New(h).WithToken(secret)

	for name, c := range map[string]*graphqltest.Client{"browser": browser, "full reach": full} {
		t.Run(name, func(t *testing.T) {
			doc, body := readExport(t, c, f.semester)
			check(t, doc, body)
		})
	}
	// Before publication the assignment is not theirs to read, and neither is who entered it.
	for _, c := range []*graphqltest.Client{plain, svc} {
		_, body := readExport(t, c, f.semester)
		graphqltest.AssertNoLeak(t, body, contractMail, testdata.Drei.Mail)
	}

	f.publish(t)
	t.Run("service account after publication", func(t *testing.T) {
		doc, body := readExport(t, svc, f.semester)
		check(t, doc, body)
	})
}
