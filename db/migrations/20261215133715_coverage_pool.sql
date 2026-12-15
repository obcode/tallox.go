-- Migration: coverage by every cohort of the holding programme — the pool.
--
-- Decided 2026-12-15. Coverage (migration 19) links one cohort of one programme to one cohort of
-- another. Seminars and electives are often a pool instead: the guest programme's students choose
-- freely among all of the holder's parallel cohorts of the module, and no single cohort is "the one
-- that holds it". So a covered cohort may now say *all cohorts of the holder*.
--
-- ANCHOR AND FLAG, NOT A NEW TABLE
--
-- covered_by_instance_id still names one cohort of the holder — the anchor — and the composite
-- foreign key keeps asserting all four of its invariants against it: same module, same semester,
-- another programme, not itself covered. covers_all_tracks says the link means every cohort of the
-- anchor's programme for that module and semester that is not itself covered, including the ones
-- the holder declares later. The anchor is an implementation detail: withdrawing it moves the link
-- to a remaining cohort in the same transaction (internal/store, repointPoolGuests), and only when
-- the holder's last cohort goes does the ordinary promotion of migration 20 apply.
--
-- A second table listing the covered cohorts would have to be kept in step with every cohort the
-- holder adds or withdraws, which is exactly the kind of state that drifts. The flag cannot.
--
-- The guest still holds no parts, so every sum stays right by construction, as before.
--
-- The timetable snapshot names a pool by the holding programme rather than by the anchor, so that
-- the anchor moving is not a change the timetabling office is told about: the pool did not change.
-- No stored snapshot names a pool yet, so replacing the view changes no existing comparison.

-- +goose Up

ALTER TABLE course_instance
    ADD COLUMN covers_all_tracks boolean NOT NULL DEFAULT false,
    -- A pool is a kind of coverage, never a thing of its own: the flag means nothing without the
    -- link, and clearing the link (ReleaseInstanceCoverage) has to clear it too.
    ADD CONSTRAINT course_instance_pool_is_a_coverage CHECK (
        NOT covers_all_tracks OR covered_by_instance_id IS NOT NULL);

CREATE OR REPLACE VIEW timetable_snapshot AS
SELECT ci.id AS course_instance_id,
       ci.semester_id,
       jsonb_build_object(
           'track', ci.track,
           'topic', ci.topic,
           'delivery', ci.delivery,
           'cie', ci.cie,
           'language', COALESCE(ci.taught_in_english, m.teaching_language = 'EN', false),
           'coverage', CASE WHEN ci.covers_all_tracks
                            THEN to_jsonb('pool:' || ci.covered_by_programme_id::text)
                            ELSE to_jsonb(ci.covered_by_instance_id) END,
           'parts', COALESCE((
               SELECT jsonb_agg(jsonb_build_array(ip.id, ip.kind, ip.serves_sibling_tracks,
                                                  ip.divided_from_id, ip.taught_by)
                                ORDER BY ip.position, ip.id)
                 FROM instance_part ip
                WHERE ip.course_instance_id = ci.id), '[]'::jsonb),
           'hours', COALESCE((
               SELECT jsonb_agg(jsonb_build_array(ip.id, ip.teaching_hours)
                                ORDER BY ip.position, ip.id)
                 FROM instance_part ip
                WHERE ip.course_instance_id = ci.id), '[]'::jsonb),
           'assignees', COALESCE((
               SELECT jsonb_agg(jsonb_build_array(ip.id, COALESCE(a.person_id, a.teacher_id))
                                ORDER BY ip.position, ip.id)
                 FROM instance_part ip
                 JOIN assignment a ON a.instance_part_id = ip.id
                WHERE ip.course_instance_id = ci.id), '[]'::jsonb)
       ) AS snapshot
FROM course_instance ci
JOIN module m ON m.id = ci.module_id;

-- +goose Down

CREATE OR REPLACE VIEW timetable_snapshot AS
SELECT ci.id AS course_instance_id,
       ci.semester_id,
       jsonb_build_object(
           'track', ci.track,
           'topic', ci.topic,
           'delivery', ci.delivery,
           'cie', ci.cie,
           'language', COALESCE(ci.taught_in_english, m.teaching_language = 'EN', false),
           'coverage', ci.covered_by_instance_id,
           'parts', COALESCE((
               SELECT jsonb_agg(jsonb_build_array(ip.id, ip.kind, ip.serves_sibling_tracks,
                                                  ip.divided_from_id, ip.taught_by)
                                ORDER BY ip.position, ip.id)
                 FROM instance_part ip
                WHERE ip.course_instance_id = ci.id), '[]'::jsonb),
           'hours', COALESCE((
               SELECT jsonb_agg(jsonb_build_array(ip.id, ip.teaching_hours)
                                ORDER BY ip.position, ip.id)
                 FROM instance_part ip
                WHERE ip.course_instance_id = ci.id), '[]'::jsonb),
           'assignees', COALESCE((
               SELECT jsonb_agg(jsonb_build_array(ip.id, COALESCE(a.person_id, a.teacher_id))
                                ORDER BY ip.position, ip.id)
                 FROM instance_part ip
                 JOIN assignment a ON a.instance_part_id = ip.id
                WHERE ip.course_instance_id = ci.id), '[]'::jsonb)
       ) AS snapshot
FROM course_instance ci
JOIN module m ON m.id = ci.module_id;

ALTER TABLE course_instance
    DROP CONSTRAINT IF EXISTS course_instance_pool_is_a_coverage,
    DROP COLUMN IF EXISTS covers_all_tracks;
