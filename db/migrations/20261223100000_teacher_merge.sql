-- Migration: a teacher the ZPA folded into another one is folded here as well.
--
-- Sometimes the ZPA creates an account for a new lecturer on contract who in fact already had one
-- it did not recognise. When it notices, it merges the two: the newer id disappears from its
-- teacher list, the person is listed under the older account, and that account's payload names
-- the ids that went into it (merged_ids). Before this, the nightly projection only saw the
-- disappearance — the old row got retired_at, and the assignments and competences made with it
-- stayed on a row the export can no longer give a ZPA id for.
--
-- The ZPA is the authority on who a teacher is, so the projection follows its word without asking
-- anybody: what hangs off the old row (assignments, competences, the module responsibility) moves
-- to the surviving one, and the old row stays, inactive, pointing at where it went — the same shape
-- as a merged module. Reported as TEACHER_MERGED.
--
-- What the constraints keep true:
--
-- - merged_into_id and merged_at come together;
-- - a row is not merged into itself.
--
-- That a merged row stays inactive is kept by the projection's upsert (ProjectTeachers), not by a
-- CHECK, and that is the rollback rule rather than an oversight: the previous image's upsert copies
-- the source's is_active onto every row, so with a CHECK it would fail the whole nightly projection
-- the first night after a rollback. Without one, the worst a rollback does is list the old row as
-- active again.

-- +goose Up

ALTER TABLE teacher
    ADD COLUMN merged_into_id uuid REFERENCES teacher (id) ON DELETE RESTRICT,
    ADD COLUMN merged_at timestamptz,
    ADD CONSTRAINT teacher_merge_is_complete
        CHECK ((merged_into_id IS NULL) = (merged_at IS NULL)),
    ADD CONSTRAINT teacher_is_not_merged_into_itself
        CHECK (merged_into_id IS DISTINCT FROM id);

ALTER TABLE zpa_catalogue_projection_note DROP CONSTRAINT zpa_catalogue_projection_note_code_is_known;
ALTER TABLE zpa_catalogue_projection_note ADD CONSTRAINT zpa_catalogue_projection_note_code_is_known
    CHECK (code IN (
        'MODULE_WITHOUT_HOME_PROGRAMME',
        'PROGRAMME_CODE_MALFORMED',
        'PROGRAMME_WITHOUT_REGULATIONS',
        'MODULE_WITHOUT_NAME',
        'MODULE_INACTIVE',
        'ASSOCIATION_WITH_UNKNOWN_REGULATIONS',
        'FREQUENCY_UNMAPPED',
        'COURSE_TYPE_UNMAPPED',
        'MIN_SEMESTER_CONFLICT',
        'DUTY_CONFLICT',
        'MODULE_RESPONSIBLE_UNKNOWN',
        'TEACHER_WITHOUT_MAIL',
        'LANGUAGE_UNMAPPED',
        'LOCAL_TEACHER_ADOPTED',
        -- A teacher the source folded into another one; what hung off it moved along.
        'TEACHER_MERGED'
    ));

-- +goose Down

DELETE FROM zpa_catalogue_projection_note WHERE code = 'TEACHER_MERGED';
ALTER TABLE zpa_catalogue_projection_note DROP CONSTRAINT zpa_catalogue_projection_note_code_is_known;
ALTER TABLE zpa_catalogue_projection_note ADD CONSTRAINT zpa_catalogue_projection_note_code_is_known
    CHECK (code IN (
        'MODULE_WITHOUT_HOME_PROGRAMME',
        'PROGRAMME_CODE_MALFORMED',
        'PROGRAMME_WITHOUT_REGULATIONS',
        'MODULE_WITHOUT_NAME',
        'MODULE_INACTIVE',
        'ASSOCIATION_WITH_UNKNOWN_REGULATIONS',
        'FREQUENCY_UNMAPPED',
        'COURSE_TYPE_UNMAPPED',
        'MIN_SEMESTER_CONFLICT',
        'DUTY_CONFLICT',
        'MODULE_RESPONSIBLE_UNKNOWN',
        'TEACHER_WITHOUT_MAIL',
        'LANGUAGE_UNMAPPED',
        'LOCAL_TEACHER_ADOPTED'
    ));

ALTER TABLE teacher
    DROP CONSTRAINT teacher_is_not_merged_into_itself,
    DROP CONSTRAINT teacher_merge_is_complete,
    DROP COLUMN merged_at,
    DROP COLUMN merged_into_id;
