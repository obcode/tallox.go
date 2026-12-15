package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/store/storetest"
)

// Coverage by every cohort of the holding programme — a pool. The guest's students choose among
// all of the holder's parallel cohorts, so the link names one of them (the anchor) and means all.

// poolFixture declares the module for PA in the given cohorts and a separately planned PB cohort
// that asks for the pool, anchored at the cohort named by anchor, and has it agreed.
func (f demandFixture) poolFixture(t *testing.T, anchor string, tracks ...string) (
	map[string]*domain.CourseInstance, *domain.CourseInstance,
) {
	t.Helper()
	ctx := t.Context()

	hosts := make(map[string]*domain.CourseInstance, len(tracks))
	for _, track := range tracks {
		hosts[track] = f.declareIn(t, storetest.FixtureProgrammeA, track)
	}
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	asked, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, hosts[anchor].ID, uuid.Nil, true)
	if err != nil {
		t.Fatalf("cannot ask for the pool: %v", err)
	}
	if asked.CoveredBy == nil || !asked.CoveredBy.AllTracks {
		t.Fatal("the request was not recorded as a pool")
	}
	if asked.CoveredBy.Accepted() || len(asked.Parts) == 0 {
		t.Fatal("asking for a pool changed something before anybody agreed")
	}

	agreed, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil)
	if err != nil {
		t.Fatalf("cannot agree to the pool: %v", err)
	}
	return hosts, agreed
}

func TestAPoolSpansEveryCohortOfTheHolder(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	hosts, guest := f.poolFixture(t, "B", "A", "B", "C")

	if !guest.CoveredBy.Accepted() || !guest.CoveredBy.AllTracks {
		t.Fatal("the pool is not agreed")
	}
	if want := []string{"A", "B", "C"}; !slices.Equal(guest.CoveredBy.Tracks, want) {
		t.Errorf("the pool spans %v, want %v", guest.CoveredBy.Tracks, want)
	}
	if len(guest.Parts) != 0 {
		t.Errorf("the guest still holds %d parts of its own", len(guest.Parts))
	}
	// It attends every cohort's teaching: two parts each, three cohorts.
	if len(guest.BorrowedParts) != 6 {
		t.Errorf("the guest attends %d parts, want the 6 of all three cohorts", len(guest.BorrowedParts))
	}

	// Every cohort of the holder says so, not only the anchor.
	for track, host := range hosts {
		got := f.reread(t, host.ID)
		if len(got.Covers) != 1 || got.Covers[0].Instance.ID != guest.ID {
			t.Errorf("cohort %s does not list the pool it holds: %+v", track, got.Covers)
			continue
		}
		if !got.Covers[0].AllTracks || !slices.Equal(got.Covers[0].Tracks, []string{"A", "B", "C"}) {
			t.Errorf("cohort %s lists the pool as %v / %v", track, got.Covers[0].AllTracks, got.Covers[0].Tracks)
		}
	}

	// A cohort the holder declares later is in the pool without anybody asking again.
	later := f.declareIn(t, storetest.FixtureProgrammeA, "D")
	if got := f.reread(t, later.ID); len(got.Covers) != 1 || !got.Covers[0].AllTracks {
		t.Errorf("the later cohort does not hold the pool: %+v", got.Covers)
	}
	if got := f.reread(t, guest.ID); !slices.Equal(got.CoveredBy.Tracks, []string{"A", "B", "C", "D"}) {
		t.Errorf("after a fourth cohort the pool spans %v", got.CoveredBy.Tracks)
	}

	// The guest costs nothing and is still a demand; the holder pays for its own cohorts only.
	loads := f.teachingLoad(t)
	if pb := loadOf(t, loads, storetest.FixtureProgrammeB); pb.TeachingHours() != 0 || pb.Instances() != 1 {
		t.Errorf("the pool guest costs PB %v hours in %d instances, want 0 and 1",
			pb.TeachingHours(), pb.Instances())
	}
	if pa := loadOf(t, loads, storetest.FixtureProgrammeA); pa.TeachingHours() != 16 {
		t.Errorf("four cohorts of a 4-hour module cost PA %v hours, want 16", pa.TeachingHours())
	}
}

// An ordinary link reports the one cohort it spans, and nothing else about it changes.
func TestAnOrdinaryLinkSpansOneCohort(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	f.declareIn(t, storetest.FixtureProgrammeA, "A")
	b := f.declareIn(t, storetest.FixtureProgrammeA, "B")
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeB, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, b.ID, uuid.Nil, false); err != nil {
		t.Fatalf("cannot ask: %v", err)
	}
	agreed, err := f.demand.AcceptInstanceCoverage(ctx, guest.ID, uuid.Nil)
	if err != nil {
		t.Fatalf("cannot agree: %v", err)
	}
	if agreed.CoveredBy.AllTracks || !slices.Equal(agreed.CoveredBy.Tracks, []string{"B"}) {
		t.Errorf("an ordinary link reads as pool=%v spanning %v", agreed.CoveredBy.AllTracks, agreed.CoveredBy.Tracks)
	}
	if len(agreed.BorrowedParts) != 2 {
		t.Errorf("an ordinary guest attends %d parts, want its host's 2", len(agreed.BorrowedParts))
	}
	cohorts, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.semester.Code, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("cannot read the demand: %v", err)
	}
	for _, c := range cohorts {
		switch {
		case c.Track == "A" && len(c.Covers) != 0:
			t.Error("the other cohort lists a link that is not its own")
		case c.Track == "B" && (len(c.Covers) != 1 || c.Covers[0].AllTracks):
			t.Errorf("the host lists %+v", c.Covers)
		}
	}
}

// Withdrawing the anchor moves the reference; the pool is not promoted while the holder has
// another cohort.
func TestWithdrawingAPoolsAnchorMovesIt(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	hosts, guest := f.poolFixture(t, "A", "A", "B", "C")
	acceptedAt := *guest.CoveredBy.AcceptedAt

	if err := f.demand.DeleteCourseInstance(ctx, hosts["A"].ID); err != nil {
		t.Fatalf("cannot withdraw the anchor: %v", err)
	}

	after := f.reread(t, guest.ID)
	if after.CoveredBy == nil || !after.CoveredBy.AllTracks || !after.CoveredBy.Accepted() {
		t.Fatalf("the pool did not survive its anchor: %+v", after.CoveredBy)
	}
	if after.CoveredBy.Instance.ID != hosts["B"].ID {
		t.Errorf("the pool is anchored at %s, want the next cohort by letter (B)", after.CoveredBy.Instance.Track)
	}
	if !after.CoveredBy.AcceptedAt.Equal(acceptedAt) {
		t.Error("moving the anchor rewrote the agreement")
	}
	if !slices.Equal(after.CoveredBy.Tracks, []string{"B", "C"}) {
		t.Errorf("the pool spans %v, want [B C]", after.CoveredBy.Tracks)
	}
	if len(after.Parts) != 0 {
		t.Error("the guest was promoted although the holder still has cohorts")
	}
	if b := f.reread(t, hosts["B"].ID); len(b.Parts) != 2 || b.CoveredBy != nil {
		t.Errorf("the new anchor lost its teaching: %d parts, covered %v", len(b.Parts), b.CoveredBy != nil)
	}
}

// When the holder's last cohort goes, the ordinary promotion applies, and the guest stops being a
// pool along with stopping being a guest.
func TestWithdrawingTheHoldersLastCohortPromotesThePool(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	hosts, guest := f.poolFixture(t, "A", "A")

	if err := f.demand.DeleteCourseInstance(t.Context(), hosts["A"].ID); err != nil {
		t.Fatalf("cannot withdraw the last cohort: %v", err)
	}
	took := f.reread(t, guest.ID)
	if took.CoveredBy != nil {
		t.Fatal("the pool guest did not take the teaching over")
	}
	if len(took.Parts) != 2 {
		t.Errorf("the guest that took over holds %d parts, want 2", len(took.Parts))
	}
}

// A pool cannot be anchored at a cohort that is itself covered, the same rule as ever.
func TestAPoolCannotChain(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()

	f.declareIn(t, storetest.FixtureProgrammeA, "")
	covered := f.declareIn(t, storetest.FixtureProgrammeB, "")
	if covered.CoveredBy == nil {
		t.Fatal("the fixture expected the second programme to be held with the first")
	}
	guest := f.declareSeparatelyIn(t, storetest.FixtureProgrammeZ, "")

	if _, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, covered.ID, uuid.Nil, true); !errors.Is(err, domain.ErrCoverageWouldChain) {
		t.Errorf("a pool anchored at a covered cohort: %v, want %v", err, domain.ErrCoverageWouldChain)
	}
}

// Releasing a pool ends it like any coverage, and the guest gets its teaching back.
func TestReleasingAPoolClearsIt(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	hosts, guest := f.poolFixture(t, "B", "A", "B")

	released, err := f.demand.ReleaseInstanceCoverage(ctx, guest.ID)
	if err != nil {
		t.Fatalf("cannot release the pool: %v", err)
	}
	if released.CoveredBy != nil || len(released.Parts) == 0 {
		t.Errorf("after release: covered %v, %d parts", released.CoveredBy != nil, len(released.Parts))
	}
	for track, host := range hosts {
		if got := f.reread(t, host.ID); len(got.Covers) != 0 {
			t.Errorf("cohort %s still lists the released pool", track)
		}
	}

	// Asking again without the flag is an ordinary link: nothing of the pool is left behind.
	asked, err := f.demand.RequestInstanceCoverage(ctx, guest.ID, hosts["A"].ID, uuid.Nil, false)
	if err != nil {
		t.Fatalf("cannot ask again: %v", err)
	}
	if asked.CoveredBy.AllTracks {
		t.Error("the released pool's flag came back with an ordinary request")
	}
}

// Copying carries the request and the flag, never the agreement — and finds an anchor even where
// last year's anchor cohort is not declared in the target.
func TestCopyingASemesterAsksForThePoolAgain(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	f.poolFixture(t, "B", "A", "B")

	if _, err := f.demand.CopyDemand(ctx, f.semester, f.previous,
		programmeID(t, f.schema, storetest.FixtureProgrammeA), uuid.Nil); err != nil {
		t.Fatalf("cannot copy the holder's demand: %v", err)
	}
	// Last year's anchor is not offered in the target.
	target, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.previous.Code, Programme: storetest.FixtureProgrammeA,
	})
	if err != nil {
		t.Fatalf("cannot read the copied holder: %v", err)
	}
	var keptA uuid.UUID
	for _, c := range target {
		switch c.Track {
		case "B":
			if err := f.demand.DeleteCourseInstance(ctx, c.ID); err != nil {
				t.Fatalf("cannot withdraw the copied anchor cohort: %v", err)
			}
		case "A":
			keptA = c.ID
		}
	}

	counts, err := f.demand.CopyDemand(ctx, f.semester, f.previous,
		programmeID(t, f.schema, storetest.FixtureProgrammeB), uuid.Nil)
	if err != nil {
		t.Fatalf("cannot copy the guest's demand: %v", err)
	}
	if counts.CoverageRequested != 1 || counts.CoverageNotPossible != 0 {
		t.Errorf("the copy asked %d times and gave up %d times, want 1 and 0",
			counts.CoverageRequested, counts.CoverageNotPossible)
	}
	copied, err := f.demand.CourseInstances(ctx, domain.DemandFilter{Reach: everyProgramme,
		SemesterCode: f.previous.Code, Programme: storetest.FixtureProgrammeB,
	})
	if err != nil || len(copied) != 1 {
		t.Fatalf("the copy produced %d instances (%v), want 1", len(copied), err)
	}
	c := copied[0].CoveredBy
	if c == nil || !c.AllTracks {
		t.Fatal("the copy did not ask for the pool again")
	}
	if c.Accepted() {
		t.Error("the copy carried the agreement forward")
	}
	if c.Instance.ID != keptA {
		t.Errorf("the copied pool is anchored at %v, want the remaining cohort %v", c.Instance.ID, keptA)
	}
}

// Moving the anchor is not a change of the timetable: the snapshot names a pool by its holder.
func TestMovingAPoolsAnchorIsNoTimetableChange(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	hosts, guest := f.poolFixture(t, "A", "A", "B")

	snapshot := func() string {
		t.Helper()
		var coverage string
		if err := f.schema.Pool.QueryRow(ctx,
			`SELECT snapshot->>'coverage' FROM timetable_snapshot WHERE course_instance_id = $1`,
			guest.ID).Scan(&coverage); err != nil {
			t.Fatalf("cannot read the snapshot: %v", err)
		}
		return coverage
	}

	before := snapshot()
	if err := f.demand.DeleteCourseInstance(ctx, hosts["A"].ID); err != nil {
		t.Fatalf("cannot withdraw the anchor: %v", err)
	}
	if after := snapshot(); after != before {
		t.Errorf("the snapshot changed from %q to %q although the pool did not", before, after)
	}
}
