-- Merging a course the faculty entered itself into the ZPA module it turned out to be.
--
-- Every statement runs inside one transaction opened by store.Demand.MergeLocalModule, after both
-- module rows are locked. Rows that can exist on both sides at once — a competence of the same
-- person, a reservation, a split, a subject group — keep the ZPA module's, which is the row the
-- import keeps up to date; the local course's leftovers are removed where they would otherwise
-- stay visible on an inactive row.

-- name: LockModulesForMerge :many
-- Both rows, in id order, so that two merges touching the same pair cannot deadlock. FOR UPDATE
-- also holds back an instance being declared on either row until the merge is done.
SELECT id, source, active, merged_into_id
FROM module
WHERE id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY id
FOR UPDATE;

-- name: ModuleMergeCollisions :many
-- Cohorts of the local course that the ZPA module already has in the same semester and programme:
-- the same track, or — the one-covered-cohort rule — a covered cohort on both sides.
SELECT l.id AS local_instance_id, z.id AS existing_instance_id
FROM course_instance l
JOIN course_instance z
  ON z.module_id = sqlc.arg(target_id)::uuid
 AND z.semester_id = l.semester_id
 AND z.programme_id = l.programme_id
 AND (z.track = l.track
      OR (z.covered_by_instance_id IS NOT NULL AND l.covered_by_instance_id IS NOT NULL))
WHERE l.module_id = sqlc.arg(local_id)::uuid
ORDER BY l.semester_id, l.programme_id, l.track, z.track;

-- name: MergeInstances :exec
-- One statement for all instances, so that a covered cohort and the cohort covering it move
-- together and the coverage key (which names the module) holds at the end of the statement.
UPDATE course_instance
SET module_id = sqlc.arg(target_id)::uuid
WHERE module_id = sqlc.arg(local_id)::uuid;

-- name: MergeInstanceHistory :exec
-- Rows that only remember which module an instance belonged to, and have no uniqueness over it.
WITH announced AS (
    UPDATE announced_instance SET module_id = sqlc.arg(target_id)::uuid
    WHERE module_id = sqlc.arg(local_id)::uuid
), events AS (
    UPDATE notification_event SET module_id = sqlc.arg(target_id)::uuid
    WHERE module_id = sqlc.arg(local_id)::uuid
)
UPDATE lapsed_wish SET module_id = sqlc.arg(target_id)::uuid
WHERE module_id = sqlc.arg(local_id)::uuid;

-- name: MergeCompetences :exec
-- A person or teacher with a competence on both rows keeps the ZPA module's.
WITH moved AS (
    UPDATE competence c SET module_id = sqlc.arg(target_id)::uuid
    WHERE c.module_id = sqlc.arg(local_id)::uuid
      AND NOT EXISTS (SELECT 1 FROM competence z
                      WHERE z.module_id = sqlc.arg(target_id)::uuid
                        AND (z.person_id = c.person_id OR z.teacher_id = c.teacher_id))
    RETURNING c.id
)
DELETE FROM competence
WHERE module_id = sqlc.arg(local_id)::uuid
  AND id NOT IN (SELECT id FROM moved);

-- name: MergeAdvanceWishes :exec
-- A reservation on both rows for the same person, semester and programme: the ZPA module's row
-- stays and takes the higher of the two priorities (1 is the highest), so nobody's reservation
-- gets weaker by a merge; its note is kept unless it has none.
WITH dup AS (
    SELECT z.id AS keep_id, l.id AS drop_id, l.priority, l.note
    FROM advance_wish l
    JOIN advance_wish z
      ON z.module_id = sqlc.arg(target_id)::uuid
     AND z.person_id = l.person_id
     AND z.semester_code = l.semester_code
     AND z.programme_id = l.programme_id
    WHERE l.module_id = sqlc.arg(local_id)::uuid
), strengthened AS (
    UPDATE advance_wish a
    SET priority = LEAST(a.priority, dup.priority),
        note = CASE WHEN a.note = '' THEN dup.note ELSE a.note END,
        updated_at = now()
    FROM dup
    WHERE a.id = dup.keep_id
), dropped AS (
    DELETE FROM advance_wish WHERE id IN (SELECT drop_id FROM dup)
)
UPDATE advance_wish SET module_id = sqlc.arg(target_id)::uuid
WHERE module_id = sqlc.arg(local_id)::uuid
  AND id NOT IN (SELECT drop_id FROM dup);

-- name: MergeWishTrackLimits :exec
WITH moved AS (
    UPDATE wish_track_limit l SET module_id = sqlc.arg(target_id)::uuid
    WHERE l.module_id = sqlc.arg(local_id)::uuid
      AND NOT EXISTS (SELECT 1 FROM wish_track_limit z
                      WHERE z.module_id = sqlc.arg(target_id)::uuid
                        AND z.person_id = l.person_id
                        AND z.semester_id = l.semester_id
                        AND z.programme_id = l.programme_id)
    RETURNING l.person_id, l.semester_id, l.programme_id
)
DELETE FROM wish_track_limit d
WHERE d.module_id = sqlc.arg(local_id)::uuid
  AND NOT EXISTS (SELECT 1 FROM moved m
                  WHERE m.person_id = d.person_id AND m.semester_id = d.semester_id
                    AND m.programme_id = d.programme_id);

-- name: MergeSubscriptions :exec
WITH moved AS (
    UPDATE notification_subscription s SET module_id = sqlc.arg(target_id)::uuid
    WHERE s.module_id = sqlc.arg(local_id)::uuid
      AND NOT EXISTS (SELECT 1 FROM notification_subscription z
                      WHERE z.module_id = sqlc.arg(target_id)::uuid
                        AND z.person_id = s.person_id
                        AND z.kind = s.kind
                        AND z.semester_code IS NOT DISTINCT FROM s.semester_code
                        AND z.programme_id IS NOT DISTINCT FROM s.programme_id
                        AND z.subject_group_id IS NOT DISTINCT FROM s.subject_group_id
                        AND z.target_set IS NOT DISTINCT FROM s.target_set)
    RETURNING s.id
)
DELETE FROM notification_subscription
WHERE module_id = sqlc.arg(local_id)::uuid
  AND id NOT IN (SELECT id FROM moved);

-- name: MergeModuleSplit :exec
-- All or nothing: a split is one statement about a module, so a ZPA module that has one keeps it
-- whole, and the local course's stays with the inactive row.
UPDATE module_component SET module_id = sqlc.arg(target_id)::uuid
WHERE module_id = sqlc.arg(local_id)::uuid
  AND NOT EXISTS (SELECT 1 FROM module_component
                  WHERE module_id = sqlc.arg(target_id)::uuid);

-- name: MergeModuleSubjectGroup :exec
-- The ZPA module keeps its subject group if it has one; otherwise it takes the local course's.
WITH moved AS (
    UPDATE module_subject_group SET module_id = sqlc.arg(target_id)::uuid
    WHERE module_id = sqlc.arg(local_id)::uuid
      AND NOT EXISTS (SELECT 1 FROM module_subject_group
                      WHERE module_id = sqlc.arg(target_id)::uuid)
    RETURNING module_id
)
DELETE FROM module_subject_group
WHERE module_id = sqlc.arg(local_id)::uuid
  AND NOT EXISTS (SELECT 1 FROM moved);

-- name: MarkModuleMerged :execrows
UPDATE module
SET active = false,
    merged_into_id = sqlc.arg(target_id)::uuid,
    merged_at = now(),
    merged_by = sqlc.narg(merged_by)::uuid,
    updated_at = now()
WHERE id = sqlc.arg(local_id)::uuid AND source = 'LOCAL' AND merged_into_id IS NULL;

-- name: ModuleMergedInto :one
-- Where a merged local course went; NULL for every other row.
SELECT merged_into_id FROM module WHERE id = sqlc.arg(id)::uuid;

-- name: InstancesOfModule :many
SELECT id FROM course_instance
WHERE module_id = sqlc.arg(module_id)::uuid
ORDER BY semester_id, programme_id, track;
