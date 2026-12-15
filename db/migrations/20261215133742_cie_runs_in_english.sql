-- Migration: a course in English runs in English.
--
-- Decided 2026-12-15: a cohort listed as a course in English (course_instance.cie) is taught in
-- English. From this release on, listing a cohort switches its language (UpdateCourseInstanceCiE,
-- AdoptCiEOffers), and a listed cohort's language cannot be set to German
-- (UpdateCourseInstanceFormat, CIE_NEEDS_ENGLISH). Cohorts listed before that may still run in
-- German; this switches them once, for every semester that is not finished, so that an evaluation
-- of the courses in English can read the listing alone.
--
-- Stored the way the write paths store it: a value equal to the catalogue's default is NULL, so a
-- cohort of an English module whose override said German loses the override. A finished semester
-- is left as it was recorded.
--
-- Data only. Nothing to undo on the way down: a language set here is indistinguishable from one set
-- by hand, and setting it back would undo decisions made since.

-- +goose Up

-- +goose StatementBegin
DO $$
DECLARE
    switched bigint;
BEGIN
    UPDATE course_instance ci
    SET taught_in_english = NULLIF(true, COALESCE(m.teaching_language = 'EN', false)),
        updated_at = now()
    FROM module m, semester sem
    WHERE m.id = ci.module_id
      AND sem.id = ci.semester_id
      AND sem.phase <> 'FINAL'
      AND ci.cie
      AND NOT COALESCE(ci.taught_in_english, m.teaching_language = 'EN', false);
    GET DIAGNOSTICS switched = ROW_COUNT;
    RAISE NOTICE 'cohorts listed as CiE switched to English: %', switched;
END
$$;
-- +goose StatementEnd

-- +goose Down

SELECT 1;
