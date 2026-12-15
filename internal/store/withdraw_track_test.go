package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/store/storetest"
	"github.com/obcode/tallox.go/internal/testdata"
)

// Withdrawing one chosen track rather than the last one.
//
// The demand screen used to offer only "one track fewer", which takes the last letter away. A
// module with many tracks — seminars — needs to lose a track in the middle, and the others must
// keep their letter, their topic, their note and whoever holds them. withdrawCourseInstance could
// already do that; these tests pin it, and the lecture shared across tracks that the cascade used
// to take with the track that happened to carry it.

// planTracks plans the module in the given tracks and returns them by letter.
func (f demandFixture) planTracks(t *testing.T, letters ...string) map[string]domain.CourseInstance {
	t.Helper()

	tracks := make([]domain.DemandTrack, 0, len(letters))
	for _, l := range letters {
		tracks = append(tracks, track(l, 1))
	}
	plan, err := f.demand.PlanDemand(t.Context(), f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, tracks...)}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("cannot plan the tracks: %v", err)
	}
	if len(plan.Refused) != 0 {
		t.Fatalf("planning the tracks was refused: %+v", plan.Refused)
	}
	return f.byTrack(t)
}

func (f demandFixture) byTrack(t *testing.T) map[string]domain.CourseInstance {
	t.Helper()

	out := map[string]domain.CourseInstance{}
	for _, i := range f.instances(t) {
		out[i.Track] = i
	}
	return out
}

func (f demandFixture) heldBy(t *testing.T, part uuid.UUID) uuid.UUID {
	t.Helper()

	var who uuid.UUID
	if err := f.schema.Pool.QueryRow(t.Context(),
		`SELECT person_id FROM assignment WHERE instance_part_id = $1`, part).Scan(&who); err != nil {
		t.Fatalf("cannot read who holds the part: %v", err)
	}
	return who
}

func lettersOf(m map[string]domain.CourseInstance) []string {
	out := make([]string, 0, len(m))
	for l := range m {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// C goes out of A–D, and A, B and D keep everything: their parts, topic, assignment. The wish on C
// goes to A, as with "one track fewer". A later save asking for four tracks fills the gap with C
// again — the letters the GUI sends are the ones that exist plus the first free one.
func TestWithdrawingATrackInTheMiddleLeavesItsNeighboursAlone(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	before := f.planTracks(t, "A", "B", "C", "D")

	for _, l := range []string{"A", "B", "C", "D"} {
		topic := "Seminar " + l
		if _, err := f.demand.SetCourseInstanceTopic(ctx, before[l].ID, &topic); err != nil {
			t.Fatalf("cannot set the topic of %s: %v", l, err)
		}
	}
	f.staff(t, before["B"].Parts[0].ID, before["D"].Parts[1].ID)
	storetest.SeedPerson(t, f.schema, testdata.Eins, "LECTURER")
	f.wish(t, before["C"].ID, testdata.Eins, 1, "")

	if err := f.demand.DeleteCourseInstance(ctx, before["C"].ID); err != nil {
		t.Fatalf("withdrawing C answered %v", err)
	}

	after := f.byTrack(t)
	if got := lettersOf(after); !slices.Equal(got, []string{"A", "B", "D"}) {
		t.Fatalf("the tracks are %v after withdrawing C, want A, B, D — no letter moves", got)
	}
	for _, l := range []string{"A", "B", "D"} {
		if after[l].ID != before[l].ID {
			t.Errorf("track %s is a different row after the withdrawal", l)
		}
		if after[l].Topic != "Seminar "+l {
			t.Errorf("track %s has the topic %q, want %q", l, after[l].Topic, "Seminar "+l)
		}
		if len(after[l].Parts) != len(before[l].Parts) {
			t.Errorf("track %s holds %d parts, want %d", l, len(after[l].Parts), len(before[l].Parts))
		}
	}
	if got := f.heldBy(t, before["B"].Parts[0].ID); got != testdata.Drei.ID() {
		t.Errorf("B's lecture is held by %v, want unchanged", got)
	}
	if got := f.heldBy(t, before["D"].Parts[1].ID); got != testdata.Drei.ID() {
		t.Errorf("D's laboratory is held by %v, want unchanged", got)
	}
	if got := f.wishesOf(t, testdata.Eins); len(got) != 1 || got[0].instance != before["A"].ID {
		t.Errorf("the wish on C is %+v, want it handed to A", got)
	}

	// The gap is filled by the next track, and nothing else changes.
	plan, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1), track("B", 1), track("D", 1),
			track("C", 1))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("adding a track gave %v", err)
	}
	if len(plan.Created) != 1 || plan.Created[0].Track != "C" || len(plan.Withdrawn) != 0 {
		t.Errorf("adding a track reports created %+v, withdrawn %+v; want C created, nothing withdrawn",
			plan.Created, plan.Withdrawn)
	}
	again := f.byTrack(t)
	for _, l := range []string{"A", "B", "D"} {
		if again[l].ID != before[l].ID || again[l].Topic != "Seminar "+l {
			t.Errorf("track %s changed when C came back", l)
		}
	}
}

// The track that carries a lecture shared with its siblings is withdrawn, and the lecture stays:
// it moves to the track the wishes would go to, with its flag, hours and whoever holds it, and the
// remaining tracks go on attending it. Before, the cascade took it along and every sibling lost
// its lecture without a word — or, with somebody holding it, the withdrawal was refused.
func TestWithdrawingTheTrackThatCarriesASharedLectureKeepsTheLecture(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	before := f.planTracks(t, "A", "B", "C")

	lecture := before["A"].Parts[0]
	if lecture.Kind != domain.PartKindLecture {
		t.Fatalf("A's first part is %s, want the lecture", lecture.Kind)
	}
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}
	f.staff(t, lecture.ID)

	if err := f.demand.DeleteCourseInstance(ctx, before["A"].ID); err != nil {
		t.Fatalf("withdrawing A answered %v, want it withdrawn with the lecture handed on", err)
	}

	after := f.byTrack(t)
	if got := lettersOf(after); !slices.Equal(got, []string{"B", "C"}) {
		t.Fatalf("the tracks are %v, want B and C", got)
	}

	b := after["B"]
	var moved *domain.InstancePart
	for i := range b.Parts {
		if b.Parts[i].ID == lecture.ID {
			moved = &b.Parts[i]
		}
	}
	if moved == nil {
		t.Fatalf("B holds %v, want the shared lecture among its parts", kinds(b.Parts))
	}
	if !moved.SharedAcrossTracks || hoursOf(t, *moved) != 2 {
		t.Errorf("the lecture arrived shared=%v with %v hours, want shared with 2",
			moved.SharedAcrossTracks, hoursOf(t, *moved))
	}
	if got := f.heldBy(t, lecture.ID); got != testdata.Drei.ID() {
		t.Errorf("the lecture is held by %v after the withdrawal, want unchanged", got)
	}
	if b.TeachingHours() != 4 {
		t.Errorf("B costs %v hours, want 4: the lecture and its laboratory", b.TeachingHours())
	}

	c, err := f.demand.CourseInstanceByID(ctx, after["C"].ID)
	if err != nil {
		t.Fatalf("cannot read C: %v", err)
	}
	if len(c.BorrowedParts) != 1 || c.BorrowedParts[0].FromTrack != "B" {
		t.Errorf("C borrows %+v, want the lecture from B", c.BorrowedParts)
	}
	if c.TeachingHours() != 2 {
		t.Errorf("C costs %v hours, want its laboratory only", c.TeachingHours())
	}
}

// A shared lecture divided into pieces moves in one piece: part and pieces together, each with
// whoever holds it.
func TestADividedSharedLectureMovesWithItsPieces(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	before := f.planTracks(t, "A", "B")

	lecture := before["A"].Parts[0]
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, lecture.ID); err != nil {
		t.Fatalf("cannot share the lecture: %v", err)
	}
	divided, err := f.demand.DivideInstancePart(ctx, lecture.ID, 1)
	if err != nil {
		t.Fatalf("cannot divide the lecture: %v", err)
	}
	var piece uuid.UUID
	for _, p := range divided.Parts {
		if p.IsPiece() {
			piece = p.ID
		}
	}
	if piece == uuid.Nil {
		t.Fatal("dividing left no piece")
	}
	f.staff(t, piece)

	if err := f.demand.DeleteCourseInstance(ctx, before["A"].ID); err != nil {
		t.Fatalf("withdrawing A answered %v", err)
	}

	b, err := f.demand.CourseInstanceByID(ctx, before["B"].ID)
	if err != nil {
		t.Fatalf("cannot read B: %v", err)
	}
	ids := make([]uuid.UUID, 0, len(b.Parts))
	for _, p := range b.Parts {
		ids = append(ids, p.ID)
	}
	if !slices.Contains(ids, lecture.ID) || !slices.Contains(ids, piece) {
		t.Errorf("B holds %v, want the lecture and its piece", shape(t, b))
	}
	if got := f.heldBy(t, piece); got != testdata.Drei.ID() {
		t.Errorf("the piece is held by %v, want unchanged", got)
	}
}

// "One track fewer" goes through the same handover: B carries the shared lecture, the save asks
// for A only, and A keeps attending it — now as its holder.
func TestOneTrackFewerKeepsALectureTheLastTrackHeldForTheOthers(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	ctx := t.Context()
	before := f.planTracks(t, "A", "B")

	// Share B's lecture, which removes A's own.
	if _, err := f.demand.ShareInstancePartAcrossTracks(ctx, before["B"].Parts[0].ID); err != nil {
		t.Fatalf("cannot share B's lecture: %v", err)
	}
	f.staff(t, before["B"].Parts[0].ID)

	plan, err := f.demand.PlanDemand(ctx, f.semester.Code, f.programme,
		[]domain.DemandEntry{planEntry(f.module, track("A", 1))}, uuid.Nil, false)
	if err != nil {
		t.Fatalf("one track fewer gave %v", err)
	}
	if len(plan.Refused) != 0 || len(plan.Withdrawn) != 1 {
		t.Fatalf("one track fewer reports refused %+v, withdrawn %+v; want B withdrawn",
			plan.Refused, plan.Withdrawn)
	}

	a, err := f.demand.CourseInstanceByID(ctx, before["A"].ID)
	if err != nil {
		t.Fatalf("cannot read A: %v", err)
	}
	if !slices.Contains(kinds(a.Parts), domain.PartKindLecture) {
		t.Errorf("A holds %v after B went, want the lecture B held for it", kinds(a.Parts))
	}
	if got := f.heldBy(t, before["B"].Parts[0].ID); got != testdata.Drei.ID() {
		t.Errorf("the lecture is held by %v, want unchanged", got)
	}
}

// A track that somebody teaches in with a part of its own is still refused, and stays opaque.
func TestWithdrawingAStaffedTrackIsStillRefused(t *testing.T) {
	t.Parallel()

	f := newDemandFixture(t)
	before := f.planTracks(t, "A", "B", "C")
	f.staff(t, before["B"].Parts[1].ID)

	if err := f.demand.DeleteCourseInstance(t.Context(), before["B"].ID); !errors.Is(err,
		domain.ErrInstanceInUse) {
		t.Fatalf("withdrawing a staffed track answered %v, want ErrInstanceInUse", err)
	}
	if got := lettersOf(f.byTrack(t)); !slices.Equal(got, []string{"A", "B", "C"}) {
		t.Errorf("the tracks are %v after a refused withdrawal, want all three", got)
	}
}
