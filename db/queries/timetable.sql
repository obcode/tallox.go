-- The timetabling office's mark "transferred to the examination office" (migration 20261129120000).
--
-- Whether a mark is still current is derived here and nowhere else: the stored snapshot against
-- the view timetable_snapshot, one aspect (jsonb key) at a time. Both come from the same view, so
-- the comparison cannot drift from the write.
--
-- No visibility filter in this file: the whole view is behind policy.MayReadTimetable, and the
-- domain asks nothing here for anybody else.

-- name: MarkTimetableTransferred :one
-- Record the instance as transferred, as it is right now. Marking again after a change replaces
-- the snapshot, which is how "changed since transfer" is acknowledged. No row back means the
-- instance is not one of this semester's.
INSERT INTO timetable_transfer (course_instance_id, transferred_by, snapshot)
SELECT s.course_instance_id, sqlc.arg(person_id)::uuid, s.snapshot
  FROM timetable_snapshot s
 WHERE s.course_instance_id = sqlc.arg(course_instance_id)::uuid
   AND s.semester_id = sqlc.arg(semester_id)::uuid
ON CONFLICT (course_instance_id) DO UPDATE
   SET snapshot = EXCLUDED.snapshot,
       transferred_by = EXCLUDED.transferred_by,
       transferred_at = now()
RETURNING course_instance_id;

-- name: ClearTimetableTransfer :one
-- Take the mark back. Answers whether the instance is one of this semester's, marked or not, so
-- that clearing an unmarked instance is not an error and an unknown one is.
WITH gone AS (
    DELETE FROM timetable_transfer t
     USING course_instance ci
     WHERE t.course_instance_id = ci.id
       AND ci.id = sqlc.arg(course_instance_id)::uuid
       AND ci.semester_id = sqlc.arg(semester_id)::uuid
    RETURNING t.course_instance_id
)
SELECT EXISTS (
    SELECT 1 FROM course_instance ci
     WHERE ci.id = sqlc.arg(course_instance_id)::uuid
       AND ci.semester_id = sqlc.arg(semester_id)::uuid
)::boolean AS found;

-- name: TimetableTransfersOfSemester :many
-- Every mark of a semester, with who set it and which aspects have changed since: the keys whose
-- value now differs from the snapshot, sorted. An empty list is a mark that still holds.
SELECT t.course_instance_id,
       t.transferred_at,
       p.name AS transferred_by_name,
       ARRAY(
           SELECT k.key
             FROM jsonb_object_keys(s.snapshot || t.snapshot) AS k (key)
            WHERE s.snapshot -> k.key IS DISTINCT FROM t.snapshot -> k.key
            ORDER BY k.key
       )::text[] AS changes
  FROM timetable_transfer t
  JOIN timetable_snapshot s ON s.course_instance_id = t.course_instance_id
  LEFT JOIN person p ON p.id = t.transferred_by
 WHERE s.semester_id = sqlc.arg(semester_id)::uuid
 ORDER BY t.course_instance_id;

-- name: TimetableReviewProgress :one
-- How far the review is: the study programmes with demand in the semester, and how many of them
-- have announced their review as done. The view is "vorläufig" until the two are equal.
SELECT count(DISTINCT ci.programme_id)::int AS programmes,
       count(DISTINCT rc.programme_id)::int AS reviewed
  FROM course_instance ci
  LEFT JOIN review_completion rc
         ON rc.semester_id = ci.semester_id AND rc.programme_id = ci.programme_id
 WHERE ci.semester_id = sqlc.arg(semester_id)::uuid;

-- name: TimetableNotesOfSemester :many
-- Every note of a semester (migration 20261129180000). Behind policy.MayReadTimetable like the rest
-- of the view.
SELECT n.course_instance_id, n.body, n.done, n.updated_at, p.name AS updated_by_name
  FROM timetable_note n
  JOIN course_instance ci ON ci.id = n.course_instance_id
  LEFT JOIN person p ON p.id = n.updated_by
 WHERE ci.semester_id = sqlc.arg(semester_id)::uuid
 ORDER BY n.course_instance_id;

-- name: SetTimetableNote :one
-- Write the note of one instance of the semester. No row back means the instance is not one of
-- the semester's.
INSERT INTO timetable_note (course_instance_id, body, done, updated_by)
SELECT ci.id, sqlc.arg(body)::text, sqlc.arg(done)::boolean, sqlc.arg(person_id)::uuid
  FROM course_instance ci
 WHERE ci.id = sqlc.arg(course_instance_id)::uuid
   AND ci.semester_id = sqlc.arg(semester_id)::uuid
ON CONFLICT (course_instance_id) DO UPDATE
   SET body = EXCLUDED.body,
       done = EXCLUDED.done,
       updated_by = EXCLUDED.updated_by,
       updated_at = now()
RETURNING course_instance_id, updated_at;

-- name: DeleteTimetableNote :one
-- Remove the note of one instance. Answers whether the instance is one of the semester's, with a
-- note or without.
WITH gone AS (
    DELETE FROM timetable_note n
     USING course_instance ci
     WHERE n.course_instance_id = ci.id
       AND ci.id = sqlc.arg(course_instance_id)::uuid
       AND ci.semester_id = sqlc.arg(semester_id)::uuid
    RETURNING n.course_instance_id
)
SELECT EXISTS (
    SELECT 1 FROM course_instance ci
     WHERE ci.id = sqlc.arg(course_instance_id)::uuid
       AND ci.semester_id = sqlc.arg(semester_id)::uuid
)::boolean AS found;
