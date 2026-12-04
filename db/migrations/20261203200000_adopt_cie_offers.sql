-- Migration: adopt the CiE offers of the assignments already published.
--
-- Decided 2026-12-03: whoever holds a part of a cohort and offered it as a course in English (CiE)
-- with the wish gets the cohort listed as CiE, from the publication of the assignments on
-- (AdoptCiEOffers in db/queries/assignment.sql, which carries the reasoning). A semester published
-- before this release would not have it: publication adopts only the first time. This catches it
-- up once, with the same statement, for every semester whose assignments are published and that
-- is not finished. It only ever sets the listing, never clears one.
--
-- Data only. Nothing to undo on the way down: a listing set here is indistinguishable from one set
-- by hand, and taking it off again would undo decisions made since.

-- +goose Up

UPDATE course_instance ci
SET cie = true,
    updated_at = now()
FROM module m, semester sem
WHERE m.id = ci.module_id
  AND sem.id = ci.semester_id
  AND sem.assignments_published_at IS NOT NULL
  AND sem.phase <> 'FINAL'
  AND NOT ci.cie
  AND (m.source = 'LOCAL' OR m.teaching_language = 'EN' OR m.other_language = 'EN')
  AND EXISTS (
      SELECT 1
      FROM wish w
      JOIN course_instance holder
        ON holder.semester_id = ci.semester_id
       AND holder.module_id = ci.module_id
       AND holder.programme_id = ci.programme_id
      JOIN instance_part ip
        ON ip.course_instance_id = holder.id
       AND (holder.id = ci.id OR ip.serves_sibling_tracks)
      JOIN assignment a
        ON a.instance_part_id = ip.id
       AND a.person_id = w.person_id
      WHERE w.course_instance_id = ci.id
        AND w.cie
  );

-- +goose Down

SELECT 1;
