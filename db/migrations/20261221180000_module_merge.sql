-- Migration: a course the faculty entered itself is merged into the ZPA module it turned out to be.
--
-- A local course (source LOCAL) carries no ZPA reference, by module_local_has_no_zpa_ref, and the
-- import never touches it. So when the ZPA later lists the same subject, the nightly projection adds
-- a row of its own beside it, and the export keeps handing the ZPA a module it cannot match. Merging
-- moves everything that hangs off the local row — instances with their parts, wishes and
-- assignments, competences, reservations, the split, the subject group, subscriptions — over to the
-- imported row; ids of instances and parts stay as they are. The local row stays, inactive, and
-- points at where it went: wishes of past semesters and old links still resolve, and a merge is
-- something that can be read back.
--
-- What the constraints keep true:
--
-- - only a local row is ever merged, and a merged row stays out of the lists (active = false), so
--   changeLocalModule cannot bring it back while its instances live elsewhere;
-- - a row is not merged into itself;
-- - merged_into_id and merged_at come together.
--
-- That the target is an imported row is the domain's check: a CHECK cannot read another row.

-- +goose Up

ALTER TABLE module
    ADD COLUMN merged_into_id uuid REFERENCES module (id) ON DELETE RESTRICT,
    ADD COLUMN merged_at timestamptz,
    ADD COLUMN merged_by uuid REFERENCES person (id) ON DELETE SET NULL,
    ADD CONSTRAINT module_merge_is_complete
        CHECK ((merged_into_id IS NULL) = (merged_at IS NULL)),
    ADD CONSTRAINT module_merged_is_local_and_inactive
        CHECK (merged_into_id IS NULL OR (source = 'LOCAL' AND NOT active)),
    ADD CONSTRAINT module_is_not_merged_into_itself
        CHECK (merged_into_id IS DISTINCT FROM id);

-- +goose Down

ALTER TABLE module
    DROP CONSTRAINT module_is_not_merged_into_itself,
    DROP CONSTRAINT module_merged_is_local_and_inactive,
    DROP CONSTRAINT module_merge_is_complete,
    DROP COLUMN merged_by,
    DROP COLUMN merged_at,
    DROP COLUMN merged_into_id;
