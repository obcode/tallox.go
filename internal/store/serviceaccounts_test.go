package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/store"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Service accounts are person rows that must never behave like people. The rules are in the
// database (migration 20261210100000) as well as in the code, and these tests hold the database to
// them: a policy that forgot one would still be stopped here.

func newServiceAccount(t *testing.T, s *storetest.Schema, name string) domain.ServiceAccount {
	t.Helper()
	account, err := store.NewTokens(s.Pool).CreateServiceAccount(t.Context(), uuid.New(), name)
	if err != nil {
		t.Fatalf("cannot create the service account: %v", err)
	}
	return account
}

func TestAServiceAccountIsGivenNothingAPersonCanBeGiven(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()
	account := newServiceAccount(t, s, "ZPA")

	var group uuid.UUID
	if err := s.Pool.QueryRow(ctx,
		`INSERT INTO subject_group (code, name) VALUES ('SA', 'Gruppe') RETURNING id`).Scan(&group); err != nil {
		t.Fatalf("cannot create a group: %v", err)
	}

	for name, stmt := range map[string]string{
		"a role":         `INSERT INTO person_role (person_id, role) VALUES ($1, 'LECTURER')`,
		"a membership":   `INSERT INTO person_subject_group (person_id, subject_group_id) VALUES ($1, '` + group.String() + `')`,
		"a real address": `UPDATE person SET mail = 'zpa@example.org' WHERE id = $1`,
	} {
		if _, err := s.Pool.Exec(ctx, stmt, account.ID); err == nil {
			t.Errorf("the database gave a service account %s", name)
		}
	}

	// And the other way round: no person is given an address under .invalid.
	if _, err := s.Pool.Exec(ctx,
		`INSERT INTO person (mail, name) VALUES ('someone@service.invalid', 'Jemand')`); err == nil {
		t.Error("a person was given a service account's address")
	}

	if _, err := store.NewTokens(s.Pool).CreateServiceAccount(ctx, uuid.New(), "zpa"); !errors.Is(err, domain.ErrServiceAccountExists) {
		t.Errorf("a second account of the same name: err = %v, want ErrServiceAccountExists", err)
	}
}

func TestAServiceAccountsTokenReadsTheExportOnly(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()
	account := newServiceAccount(t, s, "ZPA")
	tokens := store.NewTokens(s.Pool)
	hash := make([]byte, 32)
	later := time.Now().AddDate(0, 0, 30)

	for name, c := range map[string]struct {
		scopes    []string
		fullReach bool
	}{
		"no scope":         {[]string{}, false},
		"a planning scope": {[]string{"PLANNING:READ"}, false},
		"export and more":  {[]string{"EXPORT:READ", "PLANNING:READ"}, false},
		"full reach":       {[]string{"EXPORT:READ"}, true},
	} {
		if _, err := tokens.CreateToken(ctx, "T"+uuid.NewString()[:15], account.ID, hash, name,
			c.scopes, c.fullReach, later); err == nil {
			t.Errorf("the database stored a service account token with %s", name)
		}
	}
	if _, err := tokens.CreateToken(ctx, "EXPORTEXPORTEXP0", account.ID, hash, "zpa-test",
		[]string{"EXPORT:READ"}, false, later); err != nil {
		t.Errorf("the one allowed token was refused: %v", err)
	}
}

// Every list of people leaves a service account out: administration, announcements, assignment.
func TestAServiceAccountIsNoPersonInAnyList(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()
	storetest.SeedPerson(t, s, testdata.Eins, string(policy.RoleLecturer))
	account := newServiceAccount(t, s, "ZPA")
	q := s.Queries()

	people, err := q.ListPeople(ctx, store.ListPeopleParams{IncludeInactive: true})
	if err != nil {
		t.Fatalf("ListPeople: %v", err)
	}
	for _, p := range people {
		if p.ID == account.ID {
			t.Error("ListPeople lists the service account")
		}
	}
	if _, err := q.PersonByID(ctx, account.ID); err == nil {
		t.Error("PersonByID finds the service account, so the people administration could change it")
	}

	recipients, err := q.AnnouncementRecipients(ctx, store.AnnouncementRecipientsParams{Kind: "ALL_ACCOUNTS"})
	if err != nil {
		t.Fatalf("AnnouncementRecipients: %v", err)
	}
	if len(recipients) != 1 || recipients[0] != testdata.Eins.ID() {
		t.Errorf("an announcement to all accounts reaches %v, want Eins alone", recipients)
	}

	assignable, err := q.AssignablePersonExists(ctx, account.ID)
	if err != nil {
		t.Fatalf("AssignablePersonExists: %v", err)
	}
	if assignable {
		t.Error("a service account is assignable")
	}
}

// The nightly summary lists a valid service account token, and not one that is revoked.
func TestTheSummaryListsServiceAccountTokens(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()
	account := newServiceAccount(t, s, "ZPA Stundenplanung")
	tokens := store.NewTokens(s.Pool)
	hash := make([]byte, 32)
	later := time.Now().AddDate(1, 0, -1)
	for _, id := range []string{"VALIDVALIDVALID0", "REVOKEDREVOKED00"} {
		if _, err := tokens.CreateToken(ctx, id, account.ID, hash, "Betrieb",
			[]string{"EXPORT:READ"}, false, later); err != nil {
			t.Fatalf("cannot store a token: %v", err)
		}
	}
	if _, err := tokens.RevokeServiceAccountToken(ctx, "REVOKEDREVOKED00"); err != nil {
		t.Fatalf("cannot revoke: %v", err)
	}

	summary, err := store.NewAccess(s.Pool).Summary(ctx, time.Now().Add(-24*time.Hour), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if len(summary.ServiceAccountTokens) != 1 {
		t.Fatalf("service account tokens = %+v, want the valid one alone", summary.ServiceAccountTokens)
	}
	tok := summary.ServiceAccountTokens[0]
	if tok.TokenID != "VALIDVALIDVALID0" || tok.Account != "ZPA Stundenplanung" || !tok.Active ||
		tok.Description != "Betrieb" {
		t.Errorf("service account token = %+v", tok)
	}
}

// "Never" is a service account's alone: the database refuses a person's token past 365 days,
// whatever path writes it, and accepts a service account's that does not expire.
func TestOnlyAServiceAccountsTokenRunsWithoutAnEnd(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()
	storetest.SeedPerson(t, s, testdata.Eins, string(policy.RoleLecturer))
	account := newServiceAccount(t, s, "ZPA")
	tokens := store.NewTokens(s.Pool)
	hash := make([]byte, 32)

	if _, err := tokens.CreateToken(ctx, "PERSONNEVER00000", testdata.Eins.ID(), hash, "x",
		[]string{}, false, domain.NoExpiry); err == nil {
		t.Error("the database stored a person's token that does not expire")
	}
	if _, err := tokens.CreateToken(ctx, "PERSONYEAR000000", testdata.Eins.ID(), hash, "x",
		[]string{}, false, time.Now().AddDate(0, 0, 365)); err != nil {
		t.Errorf("a person's token for 365 days was refused: %v", err)
	}
	if _, err := tokens.CreateToken(ctx, "SERVICENEVER0000", account.ID, hash, "Betrieb",
		[]string{"EXPORT:READ"}, false, domain.NoExpiry); err != nil {
		t.Errorf("a service account's token without an end was refused: %v", err)
	}
}
