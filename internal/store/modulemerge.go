package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/obcode/tallox.go/internal/domain"
)

// MergeLocalModule moves everything hanging off a local course to a ZPA module.
//
// One transaction: both module rows are locked in id order first, so that two merges cannot
// deadlock and no instance is declared on either row meanwhile; then the collisions are read, and
// any collision ends it with nothing written. A dry run goes all the way and rolls back, so the
// preview is the merge itself rather than a second account of it.
func (d *Demand) MergeLocalModule(ctx context.Context, localID, targetID, by uuid.UUID,
	dryRun bool,
) (domain.ModuleMerge, error) {
	result := domain.ModuleMerge{DryRun: dryRun}

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return result, fmt.Errorf("cannot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)

	rows, err := q.LockModulesForMerge(ctx, []uuid.UUID{localID, targetID})
	if err != nil {
		return result, fmt.Errorf("cannot lock the modules: %w", err)
	}
	var local, target *LockModulesForMergeRow
	for i := range rows {
		switch rows[i].ID {
		case localID:
			local = &rows[i]
		case targetID:
			target = &rows[i]
		}
	}
	// Asked again under the lock: the service read both rows before it.
	switch {
	case local == nil || local.Source != string(domain.ModuleSourceLocal):
		return result, domain.ErrModuleNotFound
	case local.MergedIntoID.Valid:
		return result, domain.ErrModuleMerged
	case target == nil || target.Source != string(domain.ModuleSourceZPA) || !target.Active ||
		localID == targetID:
		return result, domain.ErrMergeTargetInvalid
	}

	collisions, err := q.ModuleMergeCollisions(ctx, ModuleMergeCollisionsParams{
		LocalID: localID, TargetID: targetID,
	})
	if err != nil {
		return result, fmt.Errorf("cannot read the colliding cohorts: %w", err)
	}

	// Read before anything moves, in a stable order: the preview names the same instances the
	// merge moves.
	moved, err := q.InstancesOfModule(ctx, localID)
	if err != nil {
		return result, fmt.Errorf("cannot read the course's instances: %w", err)
	}
	if len(collisions) == 0 {
		if err := mergeRows(ctx, q, localID, targetID, by); err != nil {
			return result, err
		}
		if !dryRun {
			if err := tx.Commit(ctx); err != nil {
				return result, fmt.Errorf("cannot commit: %w", err)
			}
			result.Merged = true
		}
	}
	if !result.Merged {
		if err := tx.Rollback(ctx); err != nil {
			return result, fmt.Errorf("cannot roll back: %w", err)
		}
	}

	// Read after the transaction: after a merge the instances under the ZPA module, after a dry
	// run or a refusal as they still are.
	for _, id := range moved {
		instance, err := d.CourseInstanceByID(ctx, id)
		if err != nil {
			return result, err
		}
		if instance != nil {
			result.Moved = append(result.Moved, *instance)
		}
	}
	for _, c := range collisions {
		l, err := d.CourseInstanceByID(ctx, c.LocalInstanceID)
		if err != nil {
			return result, err
		}
		e, err := d.CourseInstanceByID(ctx, c.ExistingInstanceID)
		if err != nil {
			return result, err
		}
		if l != nil && e != nil {
			result.Collisions = append(result.Collisions,
				domain.ModuleMergeCollision{Local: *l, Existing: *e})
		}
	}
	return result, nil
}

// mergeRows is the merge proper, inside the caller's transaction.
func mergeRows(ctx context.Context, q *Queries, localID, targetID, by uuid.UUID) error {
	if err := q.MergeInstances(ctx, MergeInstancesParams{LocalID: localID, TargetID: targetID}); err != nil {
		return fmt.Errorf("cannot move the instances: %w", err)
	}
	steps := []struct {
		what string
		run  func() error
	}{
		{"the instance history", func() error {
			return q.MergeInstanceHistory(ctx, MergeInstanceHistoryParams{LocalID: localID, TargetID: targetID})
		}},
		{"the competences", func() error {
			return q.MergeCompetences(ctx, MergeCompetencesParams{LocalID: localID, TargetID: targetID})
		}},
		{"the reservations", func() error {
			return q.MergeAdvanceWishes(ctx, MergeAdvanceWishesParams{LocalID: localID, TargetID: targetID})
		}},
		{"the wish limits", func() error {
			return q.MergeWishTrackLimits(ctx, MergeWishTrackLimitsParams{LocalID: localID, TargetID: targetID})
		}},
		{"the subscriptions", func() error {
			return q.MergeSubscriptions(ctx, MergeSubscriptionsParams{LocalID: localID, TargetID: targetID})
		}},
		{"the split", func() error {
			return q.MergeModuleSplit(ctx, MergeModuleSplitParams{LocalID: localID, TargetID: targetID})
		}},
		{"the subject group", func() error {
			return q.MergeModuleSubjectGroup(ctx, MergeModuleSubjectGroupParams{LocalID: localID, TargetID: targetID})
		}},
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			return fmt.Errorf("cannot move %s: %w", step.what, err)
		}
	}
	marked, err := q.MarkModuleMerged(ctx, MarkModuleMergedParams{
		LocalID: localID, TargetID: targetID, MergedBy: uuid.NullUUID{UUID: by, Valid: by != uuid.Nil},
	})
	if err != nil {
		return fmt.Errorf("cannot mark the course as merged: %w", err)
	}
	if marked == 0 {
		return domain.ErrModuleMerged
	}
	return nil
}

// ModuleMergedInto is where a merged local course went, or nil — also for an id no module has.
func (d *Demand) ModuleMergedInto(ctx context.Context, moduleID uuid.UUID) (*uuid.UUID, error) {
	into, err := New(d.pool).ModuleMergedInto(ctx, moduleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the merge of the module: %w", err)
	}
	if !into.Valid {
		return nil, nil
	}
	return &into.UUID, nil
}
