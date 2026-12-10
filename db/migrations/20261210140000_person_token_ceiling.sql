-- +goose Up

-- Service account tokens may run without an end since 2026-12-10 (domain.NoExpiry, the year
-- 9999). A person's token may not: it lives at most 365 days, which the domain enforces when it
-- mints one. This puts the same ceiling into the database, so that "never" stays a property of
-- service accounts and cannot reach a person's token through any other path. A day of slack,
-- because expires_at comes from the application's clock and created_at from the database's —
-- the same reason the full-reach CHECK allows 91 days.
--
-- Additive: every stored person token already satisfies it.

-- +goose StatementBegin
CREATE FUNCTION person_token_has_an_end() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.expires_at > NEW.created_at + interval '366 days'
       AND NOT EXISTS (SELECT 1 FROM person WHERE id = NEW.owner_id AND service_account) THEN
        RAISE EXCEPTION 'a person''s token lives at most 365 days'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER personal_access_token_person_ceiling
    BEFORE INSERT OR UPDATE ON personal_access_token
    FOR EACH ROW EXECUTE FUNCTION person_token_has_an_end();

-- +goose Down

DROP TRIGGER IF EXISTS personal_access_token_person_ceiling ON personal_access_token;
DROP FUNCTION IF EXISTS person_token_has_an_end();
