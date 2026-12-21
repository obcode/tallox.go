package policy_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
	"github.com/obcode/tallox.go/internal/testdata"
)

// A merge needs the split rule on both rows: leading one of the two is not enough, because the
// merge moves rows from one into the other's reach.
func TestALocalModuleIsMergedByWhoeverPlansBothRows(t *testing.T) {
	t.Parallel()

	type side struct{ group, programme uuid.UUID }
	cases := []struct {
		name          string
		actor         principal.Actor
		local, target side
		want          bool
	}{
		{"the lead of the home programme of both",
			leadOf(testdata.Vier, principal.KindInteractive, programmeOne),
			side{uuid.Nil, programmeOne}, side{groupOne, programmeOne}, true},
		{"the lead of the local course's programme only",
			leadOf(testdata.Vier, principal.KindInteractive, programmeOne),
			side{uuid.Nil, programmeOne}, side{groupOne, programmeTwo}, false},
		{"the lead of the ZPA module's programme only",
			leadOf(testdata.Vier, principal.KindInteractive, programmeTwo),
			side{uuid.Nil, programmeOne}, side{groupOne, programmeTwo}, false},
		{"the subject group lead of both",
			headOf(testdata.Drei, principal.KindInteractive, groupOne),
			side{groupOne, programmeOne}, side{groupOne, programmeTwo}, true},
		{"the subject group lead of the ZPA module, for a course in no group",
			headOf(testdata.Drei, principal.KindInteractive, groupOne),
			side{uuid.Nil, programmeOne}, side{groupOne, programmeTwo}, false},
		{"the programme lead of the local course and the subject group lead of the ZPA module",
			bothLeads(), side{uuid.Nil, programmeOne}, side{groupOne, programmeTwo}, true},
		{"the dean's office",
			testdata.Fuenf.Actor(principal.KindInteractive, string(policy.RoleDeansOffice)),
			side{uuid.Nil, programmeOne}, side{groupTwo, programmeTwo}, true},
		{"the lead of both, through a plain token",
			leadOf(testdata.Vier, principal.KindToken, programmeOne),
			side{uuid.Nil, programmeOne}, side{groupOne, programmeOne}, false},
		{"an administrator",
			testdata.Fuenf.Actor(principal.KindInteractive, string(policy.RoleAdmin)),
			side{groupOne, programmeOne}, side{groupOne, programmeOne}, false},
		{"a member of the subject group",
			memberOf(testdata.Eins, principal.KindInteractive),
			side{groupOne, programmeOne}, side{groupOne, programmeOne}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := policy.MayMergeLocalModule(tc.actor, tc.local.group, tc.local.programme,
				tc.target.group, tc.target.programme)
			if got != tc.want {
				t.Errorf("MayMergeLocalModule = %v, want %v", got, tc.want)
			}
		})
	}
}

// bothLeads leads programmeOne and groupOne at once: each side of a merge may be reached on a
// different axis.
func bothLeads() principal.Actor {
	actor := leadOf(testdata.Vier, principal.KindInteractive, programmeOne)
	actor.Roles = append(actor.Roles, string(policy.RoleSubjectGroupLead))
	actor.RoleScopes = append(actor.RoleScopes, principal.RoleScope{
		Role: string(policy.RoleSubjectGroupLead), SubjectGroupID: groupOne,
	})
	return actor
}
