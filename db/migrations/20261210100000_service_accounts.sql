-- +goose Up

-- Service accounts (2026-12-10): another system that fetches exports — the ZPA's timetabling,
-- which takes the semester's plan over from Tallox. Not a person, but a person row, because
-- everything that records who did something (access_log.actor_id, personal_access_token.owner_id)
-- references person, and a second identity table would mean a second answer to "who was that".
--
-- What keeps it from being a person is written here, where no code path can forget it:
--
--   * Its address is `<id>@service.invalid` — RFC 2606 reserves .invalid, so no identity
--     provider asserts it and the browser door cannot reach the row. The CHECK makes the address
--     and the flag the same fact, both ways round: a person cannot be given such an address, and
--     a service account cannot be given a real one.
--   * It holds no role, belongs to no subject group and holds no assignment (triggers below).
--     The token door ignores roles of a service account anyway; these keep the tables honest so
--     that no list of people, leads or members ever shows one.
--   * Its tokens carry exactly EXPORT:READ and never full reach (trigger below). The policy
--     confines a service account to EXPORT and PUBLIC regardless; this keeps a token row from
--     claiming more than it can do.
--
-- Additive: the previous image ignores the column. Rolled back past this release, a service
-- account's token would be judged as an ordinary roleless account's plain token — what any
-- account reads — which is no more than the export already contains.
ALTER TABLE person ADD COLUMN IF NOT EXISTS service_account boolean NOT NULL DEFAULT false;

ALTER TABLE person ADD CONSTRAINT person_service_account_address
    CHECK (service_account = (lower(mail::text) LIKE '%@service.invalid'));

-- The name is what an administrator recognises the account by; two of the same name would be
-- two rows nobody can tell apart in the token list.
CREATE UNIQUE INDEX person_service_account_name ON person (lower(name)) WHERE service_account;

-- +goose StatementBegin
CREATE FUNCTION refuse_service_account() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.person_id IS NOT NULL
       AND EXISTS (SELECT 1 FROM person WHERE id = NEW.person_id AND service_account) THEN
        RAISE EXCEPTION 'a service account cannot be given this (%)', TG_TABLE_NAME
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER person_role_no_service_account
    BEFORE INSERT OR UPDATE ON person_role
    FOR EACH ROW EXECUTE FUNCTION refuse_service_account();

CREATE TRIGGER person_subject_group_no_service_account
    BEFORE INSERT OR UPDATE ON person_subject_group
    FOR EACH ROW EXECUTE FUNCTION refuse_service_account();

CREATE TRIGGER assignment_no_service_account
    BEFORE INSERT OR UPDATE ON assignment
    FOR EACH ROW EXECUTE FUNCTION refuse_service_account();

-- +goose StatementBegin
CREATE FUNCTION service_account_token_exports_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM person WHERE id = NEW.owner_id AND service_account)
       AND (NEW.full_reach OR NEW.scopes <> ARRAY['EXPORT:READ']::text[]) THEN
        RAISE EXCEPTION 'a service account token reads exports and nothing else'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER personal_access_token_service_account
    BEFORE INSERT OR UPDATE ON personal_access_token
    FOR EACH ROW EXECUTE FUNCTION service_account_token_exports_only();

-- +goose Down

DROP TRIGGER IF EXISTS personal_access_token_service_account ON personal_access_token;
DROP FUNCTION IF EXISTS service_account_token_exports_only();
DROP TRIGGER IF EXISTS assignment_no_service_account ON assignment;
DROP TRIGGER IF EXISTS person_subject_group_no_service_account ON person_subject_group;
DROP TRIGGER IF EXISTS person_role_no_service_account ON person_role;
DROP FUNCTION IF EXISTS refuse_service_account();
DROP INDEX IF EXISTS person_service_account_name;
ALTER TABLE person DROP CONSTRAINT IF EXISTS person_service_account_address;
ALTER TABLE person DROP COLUMN IF EXISTS service_account;
