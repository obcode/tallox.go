-- Migration: the timetabling office's notes per course instance, and a mail when a transferred
-- instance changes.
--
-- Steps 2 and 3 of the timetabling view (20261129120000).
--
-- THE NOTE
--
-- One per course instance: a free text and whether it is done — "Raum klären", "Blocktermine noch
-- offen". Shared by everybody with the role, because the timetable is made by a team that works off
-- one list. Written by TIMETABLER alone, read by whoever reads the view (TIMETABLER, DEANS_OFFICE),
-- with full reach only. A text about an instance, never about a person: there is no person column
-- to attach it to, and the instance's rows are already behind @fullReach.
--
-- An instance that is withdrawn takes its note with it, like its mark.
--
-- THE MAIL
--
-- A new kind of notification, TIMETABLE_CHANGED: a course instance marked as transferred has
-- changed since. Detected like every other kind (db/queries/notifications.sql), by comparing what
-- stands — the view timetable_snapshot against the mark's snapshot — with what has been announced.
-- What the mail names is what the timetabling view shows: the module, the cohort, and which aspects
-- changed. Never who: the aspect is "ASSIGNEES", not the name.
--
-- Only TIMETABLER and DEANS_OFFICE may subscribe to it, and the fan-out checks the role again at
-- the moment it sends: before the assignments are published, "the people on this instance changed"
-- is confidential to the planning, and a subscription must not outlive the role that allowed it.

-- +goose Up

CREATE TABLE IF NOT EXISTS timetable_note (
    course_instance_id uuid PRIMARY KEY REFERENCES course_instance (id) ON DELETE CASCADE,
    body text NOT NULL,
    done boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES person (id) ON DELETE SET NULL,

    -- An empty note is no note: the domain deletes the row instead.
    CONSTRAINT timetable_note_body_is_bounded CHECK (length(body) BETWEEN 1 AND 2000)
);

ALTER TABLE notification_subscription DROP CONSTRAINT notification_subscription_kind_is_known;
ALTER TABLE notification_subscription ADD CONSTRAINT notification_subscription_kind_is_known CHECK (kind IN (
    'MODULE_OFFERED', 'MODULE_WITHDRAWN', 'DEMAND_RELEASED', 'WISH_WINDOW_CHANGED',
    'WISHES_PUBLISHED', 'ASSIGNMENTS_PUBLISHED', 'CONFIRMATION_DUE', 'DESIRED_HOURS_FROZEN',
    'DESIRED_HOURS_PUBLISHED', 'PHASE_ADVANCED', 'REVIEW_COMPLETED', 'ADVANCE_WISH_RESOLVED',
    'TIMETABLE_CHANGED'
));

ALTER TABLE notification_event DROP CONSTRAINT notification_event_kind_is_known;
ALTER TABLE notification_event ADD CONSTRAINT notification_event_kind_is_known CHECK (kind IN (
    'MODULE_OFFERED', 'MODULE_WITHDRAWN', 'DEMAND_RELEASED', 'WISH_WINDOW_CHANGED',
    'WISHES_PUBLISHED', 'ASSIGNMENTS_PUBLISHED', 'CONFIRMATION_DUE', 'DESIRED_HOURS_FROZEN',
    'DESIRED_HOURS_PUBLISHED', 'PHASE_ADVANCED', 'REVIEW_COMPLETED', 'ADVANCE_WISH_RESOLVED',
    'TIMETABLE_CHANGED'
));

-- What stands today counts as announced, like every detection's baseline: a mark that is already
-- out of date was set this morning by people who look at the view anyway.
INSERT INTO notification_announced (key, value)
SELECT 'TIMETABLE_CHANGED:' || t.course_instance_id,
       md5(t.snapshot::text || '|' || s.snapshot::text)
  FROM timetable_transfer t
  JOIN timetable_snapshot s ON s.course_instance_id = t.course_instance_id
 WHERE s.snapshot IS DISTINCT FROM t.snapshot
ON CONFLICT DO NOTHING;

-- +goose Down

DELETE FROM notification_announced
 WHERE key LIKE 'TIMETABLE_CHANGED:%' OR key LIKE 'TIMETABLE_SEEN:%';
DELETE FROM notification_subscription WHERE kind = 'TIMETABLE_CHANGED';
DELETE FROM notification_event WHERE kind = 'TIMETABLE_CHANGED';

ALTER TABLE notification_event DROP CONSTRAINT notification_event_kind_is_known;
ALTER TABLE notification_event ADD CONSTRAINT notification_event_kind_is_known CHECK (kind IN (
    'MODULE_OFFERED', 'MODULE_WITHDRAWN', 'DEMAND_RELEASED', 'WISH_WINDOW_CHANGED',
    'WISHES_PUBLISHED', 'ASSIGNMENTS_PUBLISHED', 'CONFIRMATION_DUE', 'DESIRED_HOURS_FROZEN',
    'DESIRED_HOURS_PUBLISHED', 'PHASE_ADVANCED', 'REVIEW_COMPLETED', 'ADVANCE_WISH_RESOLVED'
));

ALTER TABLE notification_subscription DROP CONSTRAINT notification_subscription_kind_is_known;
ALTER TABLE notification_subscription ADD CONSTRAINT notification_subscription_kind_is_known CHECK (kind IN (
    'MODULE_OFFERED', 'MODULE_WITHDRAWN', 'DEMAND_RELEASED', 'WISH_WINDOW_CHANGED',
    'WISHES_PUBLISHED', 'ASSIGNMENTS_PUBLISHED', 'CONFIRMATION_DUE', 'DESIRED_HOURS_FROZEN',
    'DESIRED_HOURS_PUBLISHED', 'PHASE_ADVANCED', 'REVIEW_COMPLETED', 'ADVANCE_WISH_RESOLVED'
));

DROP TABLE IF EXISTS timetable_note;
