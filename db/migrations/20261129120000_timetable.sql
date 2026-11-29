-- Migration: the timetabling office, and its mark "transferred to the examination office".
--
-- Decided 2026-11-29. The people who build the timetable get a role of their own, TIMETABLER, and
-- a view of every course instance of a semester with its parts and who holds them. Nothing is
-- pushed into the examination office's system: they enter it by hand and tick off each instance
-- they have transferred. What the role may read and write is internal/policy's timetable.go.
--
-- Unscoped and permanent, so person_programme_scope and the expiry constraints are untouched.
--
-- THE MARK, AND WHY ITS STATE IS NEVER STORED
--
-- The planning stays open until the end of the semester, so an instance may change after it was
-- transferred. A stored "still current" flag would have to be reset by every writer that touches
-- an instance, a part or an assignment, and the one that forgot would leave a tick standing over a
-- plan that is no longer what the examination office holds. Instead the mark keeps a snapshot of
-- what was transferred, and "changed since transfer" — with which aspects changed — is computed on
-- every read by comparing the snapshot with the view timetable_snapshot below. The same view
-- writes the snapshot and computes the comparison, so the two cannot drift; the same arrangement
-- as assignment_confirmation.
--
-- The snapshot holds ids, never names: who holds a part is the person's or teacher's id, so a
-- name corrected in the register is not a change of the timetable.
--
-- The role list is the one policy.AllRoles() returns, and store.TestDatabaseAndPolicyAgreeOnRoles
-- compares the two.

-- +goose Up

ALTER TABLE person_role DROP CONSTRAINT person_role_role_known;
ALTER TABLE person_role ADD CONSTRAINT person_role_role_known CHECK (role IN (
    'LECTURER',
    'SUBJECT_GROUP_LEAD',
    'PROGRAMME_LEAD',
    'DEANS_OFFICE',
    'PARTNER_READER',
    'OBSERVER',
    'TIMETABLER',
    'ADMIN'
));

-- What the timetable needs to know about one course instance, as one jsonb object with one key per
-- aspect. A key whose value differs between the stored snapshot and this view is an aspect that
-- changed; the keys are the values of the GraphQL enum TimetableChange, lower-cased.
--
-- 'assignees' lists only the parts somebody holds, so a lab group added without anybody on it is a
-- change of the parts (and of the hours it brings), not of who teaches.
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

CREATE TABLE IF NOT EXISTS timetable_transfer (
    -- One mark per instance. An instance that is withdrawn takes its mark with it.
    course_instance_id uuid PRIMARY KEY REFERENCES course_instance (id) ON DELETE CASCADE,
    transferred_at timestamptz NOT NULL DEFAULT now(),
    transferred_by uuid REFERENCES person (id) ON DELETE SET NULL,
    -- What was transferred, from timetable_snapshot. Compared, never shown.
    snapshot jsonb NOT NULL
);

-- +goose Down

DROP TABLE IF EXISTS timetable_transfer;
DROP VIEW IF EXISTS timetable_snapshot;
-- A grant the old binary cannot read would be a grant of nothing to it; removing it says so.
DELETE FROM person_role WHERE role = 'TIMETABLER';
ALTER TABLE person_role DROP CONSTRAINT person_role_role_known;
ALTER TABLE person_role ADD CONSTRAINT person_role_role_known CHECK (role IN (
    'LECTURER',
    'SUBJECT_GROUP_LEAD',
    'PROGRAMME_LEAD',
    'DEANS_OFFICE',
    'PARTNER_READER',
    'OBSERVER',
    'ADMIN'
));
