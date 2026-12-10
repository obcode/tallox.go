package bootstrap_test

import (
	"strings"
	"testing"
	"time"

	"github.com/obcode/tallox.go/bootstrap"
	"github.com/obcode/tallox.go/internal/domain"
)

func reportWith(refused []domain.RefusedSignIn, mutations []domain.MutationCount) domain.AccessReport {
	now := time.Date(2026, 8, 24, 3, 45, 0, 0, time.Local)
	return domain.AccessReport{
		Summary: domain.AccessSummary{
			From:  now.Add(-24 * time.Hour),
			Until: now,
			Counts: domain.AccessCounts{
				Total: 412, Interactive: 400, Token: 12,
				Mutations: 9, Errors: 1, RefusedAuth: int64(len(refused)), People: 17,
			},
			Roles:     []domain.AccessRoleCount{{Role: "LECTURER", Operations: 380}},
			Refused:   refused,
			Mutations: mutations,
		},
		Pruned: 1204,
		Cutoff: now.Add(-domain.AccessLogRetention),
	}
}

// TestTheNightlyReportNamesWhoWasTurnedAway.
//
// The figures are volumes and the refusals are events. An administrator scanning this at
// breakfast has to be able to see the second without reading the first, which is why they are a
// block of their own with a heading rather than another counter.
func TestTheNightlyReportNamesWhoWasTurnedAway(t *testing.T) {
	t.Parallel()

	report := reportWith([]domain.RefusedSignIn{{
		Mail: "niemand@example.org", Reason: "UNKNOWN_USER",
		Door: domain.AccessDoorInteractive, Attempts: 3,
		LastAt: time.Date(2026, 8, 24, 2, 15, 0, 0, time.Local),
	}}, nil)

	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	text := out.String()

	for _, want := range []string{
		"niemand@example.org",
		"UNKNOWN_USER",
		"ABGEWIESENE ANMELDUNGEN",
		"/verwaltung/zugriffe",
		"90 Tage",
		"1204",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not mention %q:\n%s", want, text)
		}
	}
}

// A self-granted role that reads wishes is named, with its end — the one way the administrator's
// look into unpublished wishes reaches somebody other than the administrator.
func TestTheNightlyReportNamesSelfGrantedRoles(t *testing.T) {
	t.Parallel()

	report := reportWith(nil, nil)
	report.Summary.SelfGrants = []domain.SelfGrant{{
		Mail: "prof.sechs@example.org", Role: "DEANS_OFFICE",
		GrantedAt: time.Date(2026, 8, 23, 20, 0, 0, 0, time.Local),
		ExpiresAt: time.Date(2026, 8, 30, 20, 0, 0, 0, time.Local),
	}}

	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	text := out.String()
	for _, want := range []string{"SELBST VERGEBENE ROLLEN", "prof.sechs@example.org", "DEANS_OFFICE",
		"bis 2026-08-30 20:00", "Berichtenswert: ja"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not mention %q:\n%s", want, text)
		}
	}
}

// TestTheNightlyReportCarriesNoRawEntries.
//
// The decision this pins: the mail carries figures and events, and the entries stay behind the
// VPN and a signed-in session. A nightly mail listing every operation of every colleague is a
// movement profile leaving the system into a mailbox, and it is the thing this report must not
// quietly grow into.
func TestTheNightlyReportCarriesNoRawEntries(t *testing.T) {
	t.Parallel()

	report := reportWith(nil, []domain.MutationCount{{
		Mail: "admin@example.org", Field: "setPersonRoles", Calls: 2,
		LastAt: time.Date(2026, 8, 24, 1, 5, 0, 0, time.Local),
	}})

	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	text := out.String()

	// A change is named — who, which root field, how often. That is the audit half.
	for _, want := range []string{"ÄNDERUNGEN", "admin@example.org", "setPersonRoles"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not mention %q:\n%s", want, text)
		}
	}

	// Length is the crude but honest guard: this report is bounded by the number of PEOPLE and
	// FIELDS, never by the number of operations. 412 operations must not be 412 lines.
	if lines := strings.Count(text, "\n"); lines > 40 {
		t.Errorf("the report is %d lines for 412 operations — has it started listing entries?\n%s",
			lines, text)
	}
}

// TestTheReportSaysWhetherItIsWorthReading.
//
// The last line is the only part a machine reads: the cron wrapper greps it to decide whether
// to send mail on a quiet night. A marker line rather than an exit code, because a nonzero exit
// is how cron itself decides to mail and the two would fight.
func TestTheReportSaysWhetherItIsWorthReading(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		report domain.AccessReport
		want   string
	}{
		{"a quiet night", reportWith(nil, nil), "Berichtenswert: nein"},
		{"somebody was turned away", reportWith([]domain.RefusedSignIn{{
			Mail: "niemand@example.org", Reason: "UNKNOWN_USER", Attempts: 1,
		}}, nil), "Berichtenswert: ja"},
		{"something was changed", reportWith(nil, []domain.MutationCount{{
			Mail: "admin@example.org", Field: "setPersonRoles", Calls: 1,
		}}), "Berichtenswert: ja"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			bootstrap.PrintAccessReportForTest(&out, tc.report, 24*time.Hour)

			lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
			if got := lines[len(lines)-1]; got != tc.want {
				t.Errorf("last line = %q, want %q", got, tc.want)
			}
		})
	}
}

// A valid full-reach token is named every night while it holds, with what it did.
func TestTheNightlyReportNamesFullReachTokens(t *testing.T) {
	t.Parallel()

	report := reportWith(nil, nil)
	report.Summary.FullReachTokens = []domain.FullReachToken{{
		Mail: "prof.vier@example.org", TokenID: "AAAAAAAAAAAAAAAA",
		CreatedAt:  time.Date(2026, 10, 28, 9, 0, 0, 0, time.Local),
		ExpiresAt:  time.Date(2027, 1, 26, 9, 0, 0, 0, time.Local),
		Operations: 12, Changes: 3,
	}}

	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	text := out.String()
	for _, want := range []string{"PLANUNGS-TOKENS MIT VOLLER REICHWEITE", "prof.vier@example.org",
		"AAAAAAAAAAAAAAAA", "bis 2027-01-26", "12 Zugriffe, 3 Änderungen", "Berichtenswert: ja"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not mention %q:\n%s", want, text)
		}
	}
}

// An observer is named with its end and who granted it — listed, but not a reason on its own to
// send the mail.
func TestTheNightlyReportListsObservers(t *testing.T) {
	t.Parallel()

	report := reportWith(nil, nil)
	report.Summary.ObserverGrants = []domain.ObserverGrant{{
		Mail: "prof.zwei@example.org", GrantedBy: "prof.sechs@example.org",
		GrantedAt: time.Date(2026, 8, 1, 9, 0, 0, 0, time.Local),
		ExpiresAt: time.Date(2027, 1, 31, 9, 0, 0, 0, time.Local),
	}}

	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	text := out.String()
	for _, want := range []string{"ROLLE EINSICHT", "prof.zwei@example.org", "bis 2027-01-31 09:00",
		"vergeben von prof.sechs@example.org", "Berichtenswert: nein"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not mention %q:\n%s", want, text)
		}
	}
}

// The mail figures sit above the marker line, which stays the last one, and say nothing but
// figures.
func TestTheNightlyReportCountsMail(t *testing.T) {
	t.Parallel()

	var out strings.Builder
	bootstrap.PrintAccessReportWithMailForTest(&out, reportWith(nil, nil), 24*time.Hour, domain.MailCounts{
		Sent: 12, Failed: 1, Pending: 3, AnnouncementMails: 9,
		LastSentAt: time.Date(2026, 11, 10, 7, 10, 0, 0, time.Local),
	})
	text := out.String()
	for _, want := range []string{"MAIL\n", "verschickt 12, fehlgeschlagen 1, in der Warteschlange 3, davon aus Rundmails 9",
		"zuletzt verschickt: 2026-11-10 07:10"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if got := lines[len(lines)-1]; !strings.HasPrefix(got, "Berichtenswert: ") {
		t.Errorf("last line = %q, want the marker", got)
	}
}

// A service account's token is listed every night with its account, its end and its use — and is
// not on its own a reason to send the mail: it lives a year and reads only the export.
func TestTheNightlyReportListsServiceAccountTokens(t *testing.T) {
	t.Parallel()

	report := reportWith(nil, nil)
	report.Summary.ServiceAccountTokens = []domain.ServiceAccountToken{{
		Account: "ZPA Stundenplanung", Active: true, TokenID: "BBBBBBBBBBBBBBBB",
		Description: "Betrieb", ExpiresAt: time.Date(2027, 12, 10, 9, 0, 0, 0, time.Local),
		Operations: 4,
	}}

	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	text := out.String()
	for _, want := range []string{"TECHNISCHE KONTEN", "ZPA Stundenplanung", "BBBBBBBBBBBBBBBB",
		"bis 2027-12-10", "4 Zugriffe", "Betrieb", "Berichtenswert: nein"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report does not mention %q:\n%s", want, text)
		}
	}
}

// A token without an end says so rather than printing the year 9999.
func TestTheNightlyReportCallsANeverEndingTokenUnbefristet(t *testing.T) {
	t.Parallel()

	report := reportWith(nil, nil)
	report.Summary.ServiceAccountTokens = []domain.ServiceAccountToken{{
		Account: "ZPA Stundenplanung", Active: true, TokenID: "CCCCCCCCCCCCCCCC",
		Description: "Betrieb", ExpiresAt: domain.NoExpiry,
	}}
	var out strings.Builder
	bootstrap.PrintAccessReportForTest(&out, report, 24*time.Hour)
	if text := out.String(); !strings.Contains(text, "unbefristet") || strings.Contains(text, "9999") {
		t.Errorf("the report does not say unbefristet:\n%s", text)
	}
}
