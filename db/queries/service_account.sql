-- Service accounts: other systems that fetch exports (migration 20261210100000). A person row
-- with service_account set, administered here and nowhere else — person.sql's administration
-- queries leave these rows out.

-- name: CreateServiceAccount :one
-- The address is derived from the id, under .invalid, which is what the CHECK on person asks
-- of a service account: no identity provider can ever assert it.
INSERT INTO person (id, mail, name, service_account)
VALUES (sqlc.arg(id)::uuid, sqlc.arg(id)::uuid::text || '@service.invalid', sqlc.arg(name)::text, true)
RETURNING id, name, active, created_at;

-- name: ListServiceAccounts :many
SELECT id, name, active, created_at
FROM person
WHERE service_account
ORDER BY lower(name), id;

-- name: ServiceAccountByID :one
SELECT id, name, active, created_at
FROM person
WHERE id = $1 AND service_account;

-- name: SetServiceAccountActive :one
UPDATE person
SET active = sqlc.arg(active)::boolean, updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND service_account
RETURNING id, name, active, created_at;

-- name: RevokeServiceAccountToken :one
-- Like RevokeTokenOfOwner, with the ownership condition replaced by "belongs to a service
-- account": an administrator revokes those, and a person's token stays its owner's to revoke —
-- the same empty result for a token that is not there and one that is a person's.
UPDATE personal_access_token t
SET revoked_at = COALESCE(t.revoked_at, now())
FROM person p
WHERE t.token_id = $1 AND p.id = t.owner_id AND p.service_account
RETURNING t.token_id, t.owner_id, t.description, t.scopes, t.full_reach, t.created_at,
          t.expires_at, t.last_used_at, t.revoked_at;
