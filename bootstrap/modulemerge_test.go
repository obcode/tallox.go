package bootstrap_test

import (
	"testing"

	"github.com/obcode/tallox.go/internal/graphqltest"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// mergeLocalModule through the API.
//
// The rows are tested in internal/store; here it is who may, at which door, and what the answer
// says: the instances that move and the cohorts in the way, nothing else.

const mergeMutation = `mutation($l: ID!, $z: ID!, $dry: Boolean!) {
	mergeLocalModule(localModuleId: $l, zpaModuleId: $z, dryRun: $dry) {
		dryRun merged
		moved { id module { id } }
		collisions { local { id } existing { id } }
	}
}`

type mergeOut struct {
	MergeLocalModule struct {
		DryRun bool
		Merged bool
		Moved  []struct {
			ID     string
			Module struct{ ID string }
		}
		Collisions []struct {
			Local    struct{ ID string }
			Existing struct{ ID string }
		}
	}
}

func TestMergingALocalCourseThroughTheAPI(t *testing.T) {
	t.Parallel()

	f := demandHandler(t,
		map[string][]string{
			testdata.Vier.Mail: {storetest.FixtureProgrammeA},
			testdata.Drei.Mail: {storetest.FixtureProgrammeB},
		},
		grants{testdata.Vier, []string{"LECTURER", "PROGRAMME_LEAD"}},
		grants{testdata.Drei, []string{"LECTURER", "PROGRAMME_LEAD"}},
		grants{testdata.Eins, []string{"LECTURER"}},
		grants{testdata.Fuenf, []string{"LECTURER", "DEANS_OFFICE"}})

	browser := func(who testdata.Persona) *graphqltest.Client {
		return graphqltest.New(f.handler).AsUser(who.Mail).On(graphqltest.Browser)
	}
	lead := browser(testdata.Vier)
	full := graphqltest.New(f.handler).WithToken(fullReachToken(t, f.schema, testdata.Vier))
	plain := graphqltest.New(f.handler).WithToken(testdata.Vier.Token)

	var created localModuleResult
	lead.MustQuery(t, createLocalMutation,
		localInput(storetest.FixtureProgrammeA, "Neues Wahlpflichtfach", "MODULE"), &created)
	local := created.CreateLocalModule.ID

	declare := func(module string) string {
		t.Helper()
		var out struct{ DeclareCourseInstance struct{ ID string } }
		lead.MustQuery(t, declareMutation, map[string]any{"in": map[string]any{
			"semester": "2027-SS", "programme": storetest.FixtureProgrammeA,
			"moduleId": module, "track": "",
		}}, &out)
		return out.DeclareCourseInstance.ID
	}
	instance := declare(local)

	args := func(target string, dry bool) map[string]any {
		return map[string]any{"l": local, "z": target, "dry": dry}
	}
	zpa := f.module.String()

	t.Run("a lecturer may not", func(t *testing.T) {
		if code := errorCode(t, browser(testdata.Eins).Do(t, mergeMutation, args(zpa, true))); code != "NOT_YOUR_MODULE" {
			t.Errorf("a lecturer was told %s, want NOT_YOUR_MODULE", code)
		}
	})

	t.Run("nor the lead of another programme", func(t *testing.T) {
		if code := errorCode(t, browser(testdata.Drei).Do(t, mergeMutation, args(zpa, true))); code != "NOT_YOUR_MODULE" {
			t.Errorf("the lead of another programme was told %s, want NOT_YOUR_MODULE", code)
		}
	})

	t.Run("not through a plain token", func(t *testing.T) {
		if code := errorCode(t, plain.Do(t, mergeMutation, args(zpa, true))); code != "FULL_REACH_REQUIRED" {
			t.Errorf("through a plain token it was answered with %s, want FULL_REACH_REQUIRED", code)
		}
	})

	t.Run("only into a module from the ZPA", func(t *testing.T) {
		if code := errorCode(t, lead.Do(t, mergeMutation, args(local, true))); code != "MODULE_MERGE_TARGET_INVALID" {
			t.Errorf("merging into itself was answered with %s, want MODULE_MERGE_TARGET_INVALID", code)
		}
	})

	// The ZPA module already has the cohort: nothing is written, and the answer names the pair.
	t.Run("a colliding cohort stops it, at both doors alike", func(t *testing.T) {
		existing := declare(zpa)
		for _, c := range []*graphqltest.Client{lead, full} {
			var out mergeOut
			c.MustQuery(t, mergeMutation, args(zpa, false), &out)
			got := out.MergeLocalModule
			if got.Merged || len(got.Collisions) != 1 || got.Collisions[0].Local.ID != instance ||
				got.Collisions[0].Existing.ID != existing {
				t.Errorf("at %v the answer is %+v, want one collision and nothing written", c.Door(), got)
			}
		}
		var withdrawn struct{ WithdrawCourseInstance string }
		lead.MustQuery(t, `mutation($id: ID!) { withdrawCourseInstance(id: $id) }`,
			map[string]any{"id": existing}, &withdrawn)
	})

	t.Run("the dry run writes nothing", func(t *testing.T) {
		var out mergeOut
		full.MustQuery(t, mergeMutation, args(zpa, true), &out)
		got := out.MergeLocalModule
		if !got.DryRun || got.Merged || len(got.Moved) != 1 || got.Moved[0].Module.ID != local {
			t.Errorf("the preview is %+v, want the instance, still at the local course", got)
		}
	})

	t.Run("with full reach it merges, and the course points at the ZPA module", func(t *testing.T) {
		var out mergeOut
		full.MustQuery(t, mergeMutation, args(zpa, false), &out)
		got := out.MergeLocalModule
		if !got.Merged || len(got.Moved) != 1 || got.Moved[0].ID != instance ||
			got.Moved[0].Module.ID != zpa {
			t.Fatalf("the merge is %+v, want the instance under the ZPA module", got)
		}

		var read struct {
			Module struct {
				Active     bool
				MergedInto *struct{ ID string }
			}
		}
		plain.MustQuery(t, `query($id: ID!) { module(id: $id) { active mergedInto { id } } }`,
			map[string]any{"id": local}, &read)
		if read.Module.Active || read.Module.MergedInto == nil || read.Module.MergedInto.ID != zpa {
			t.Errorf("the local course reads %+v, want it inactive and pointing at the ZPA module",
				read.Module)
		}

		if code := errorCode(t, lead.Do(t, mergeMutation, args(zpa, false))); code != "MODULE_MERGED" {
			t.Errorf("merging twice was answered with %s, want MODULE_MERGED", code)
		}
	})
}
