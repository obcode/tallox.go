-- People and their role grants.
--
-- Every read that resolves an identity returns the roles with it, in one round trip. Two
-- queries would mean a window in which a person exists and their grants do not, and the
-- authenticator would have to decide what to do with a caller whose permissions it could not
-- read — a decision with only bad answers.
--
-- The expiry filter sits in the JOIN condition rather than in a WHERE clause, in every query
-- below. That is not a style preference: in a LEFT JOIN, a WHERE on the right-hand table
-- turns the join into an inner one, so a person whose only grant has expired would disappear
-- from the list entirely instead of appearing with no roles. The version that leaks is the
-- one that hides people from the administration screen.

-- name: CreatePerson :one
-- The id is supplied by the caller rather than defaulted, so that a fixture, a seed and an
-- import can all say who they are creating before the insert happens.
INSERT INTO person (id, mail, name)
VALUES ($1, $2, $3)
RETURNING id, mail, name, active, created_at, updated_at;

-- name: PersonByMail :one
-- The authentication query of the browser door. mail is citext, so the comparison is
-- case-insensitive without a lower() that would defeat the unique index.
--
-- role_scopes carries the grants that name a thing as well as an action — leading *one* study
-- programme, or *one* subject group, rather than leading in general. A correlated subquery
-- rather than a second LEFT JOIN, because joining two one-to-many tables in one SELECT
-- multiplies their rows and the roles array would repeat every role once per scope.
--
-- It reads person_role_scope, the view that unions the two scope tables and applies the expiry
-- filter. That filter is the same rule as the one on the roles above and for the same reason —
-- a grant the database considers over must not still take effect — and it lives in the view
-- because this subquery appears three times in this file and once in token.sql. The composite
-- foreign keys mean a scope cannot outlive a *revoked* grant; the view covers the one that
-- merely ran out.
--
-- The nil uuid stands for "this scope names no thing of that kind", which is exactly how
-- principal.RoleScope reads it. Coalescing here rather than emitting JSON null keeps the
-- decoding free of a subtlety about how null unmarshals into a non-pointer.
SELECT
    p.id,
    p.mail,
    p.name,
    p.active,
    COALESCE(
        array_agg(pr.role ORDER BY pr.role) FILTER (WHERE pr.role IS NOT NULL),
        ARRAY[]::text[]
    )::text[] AS roles,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
                   'role', s.role,
                   'programme', COALESCE(s.programme_id, '00000000-0000-0000-0000-000000000000'::uuid),
                   'subjectGroup', COALESCE(s.subject_group_id, '00000000-0000-0000-0000-000000000000'::uuid))
                         ORDER BY s.role, s.programme_id, s.subject_group_id)
        FROM person_role_scope s
        WHERE s.person_id = p.id
    ), '[]'::jsonb)::jsonb AS role_scopes,  -- cast: without it sqlc types the column interface{}
    -- The subject groups this person is a member of (not the ones they lead — those are role
    -- scopes). Read by one rule only: the wishes a lead has shown to their group.
    ARRAY(SELECT psg.subject_group_id FROM person_subject_group psg
          WHERE psg.person_id = p.id ORDER BY psg.subject_group_id)::uuid[] AS subject_groups,
    -- The browser door refuses a service account (auth.ErrServiceAccount). It cannot arrive
    -- here through a real sign-in — its address is under .invalid — but X-Remote-User is also
    -- how a developer looks at the application as somebody else, and that path must not be
    -- able to sign in as one either.
    p.service_account
FROM person p
LEFT JOIN person_role pr
    ON pr.person_id = p.id
   AND (pr.expires_at IS NULL OR pr.expires_at > now())
WHERE p.mail = $1
GROUP BY p.id;

-- name: PersonByID :one
-- Joined to the teacher list like ListPeople, so that one person and the list agree about the
-- name a list is sorted by. Not so for PersonByMail above: that one authenticates every request
-- on the browser door, and a join it has no use for does not belong on that path.
SELECT
    p.id,
    p.mail,
    p.name,
    COALESCE(t.short_name, '')::text AS sort_name,
    p.active,
    COALESCE(
        array_agg(pr.role ORDER BY pr.role) FILTER (WHERE pr.role IS NOT NULL),
        ARRAY[]::text[]
    )::text[] AS roles,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
                   'role', s.role,
                   'programme', COALESCE(s.programme_id, '00000000-0000-0000-0000-000000000000'::uuid),
                   'subjectGroup', COALESCE(s.subject_group_id, '00000000-0000-0000-0000-000000000000'::uuid))
                         ORDER BY s.role, s.programme_id, s.subject_group_id)
        FROM person_role_scope s
        WHERE s.person_id = p.id
    ), '[]'::jsonb)::jsonb AS role_scopes
FROM person p
LEFT JOIN person_role pr
    ON pr.person_id = p.id
   AND (pr.expires_at IS NULL OR pr.expires_at > now())
LEFT JOIN teacher t ON t.mail = p.mail
-- A service account is not a person to administer here: renaming it, granting it a role or
-- switching it off goes through service_account.sql, so that none of those paths has to
-- remember what such an account may not be given.
WHERE p.id = $1 AND NOT p.service_account
GROUP BY p.id, t.short_name;

-- name: ListPeople :many
-- The administration screen: everybody, or everybody active, optionally narrowed by a
-- substring of the mail address or the name.
--
-- Ordered by the surname, which is why the teacher list is joined in. `person.name` is the name
-- as somebody wrote it — "Prof. Dr. Vorname Nachname" — and a list sorted by that is a list
-- sorted by academic title. The examination office publishes the surname-first spelling for
-- everybody it knows, and joining it on the address costs nothing to keep in step: somebody
-- admitted this morning sorts correctly now rather than after the next import. Whoever it does
-- not know keeps their own name as the key, because the alternative is guessing which word of it
-- is the surname.
--
-- Then by mail, so that the order is stable between calls — an administration table whose rows
-- move between reloads is one where somebody eventually clicks the wrong row. People with no
-- name yet sort first, which is also where the work is.
SELECT
    p.id,
    p.mail,
    p.name,
    -- Empty for everybody the examination office does not publish. The screen shows this where
    -- it has it, so that the order it sorts by is the order somebody can read.
    COALESCE(t.short_name, '')::text AS sort_name,
    p.active,
    COALESCE(
        array_agg(pr.role ORDER BY pr.role) FILTER (WHERE pr.role IS NOT NULL),
        ARRAY[]::text[]
    )::text[] AS roles,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
                   'role', s.role,
                   'programme', COALESCE(s.programme_id, '00000000-0000-0000-0000-000000000000'::uuid),
                   'subjectGroup', COALESCE(s.subject_group_id, '00000000-0000-0000-0000-000000000000'::uuid))
                         ORDER BY s.role, s.programme_id, s.subject_group_id)
        FROM person_role_scope s
        WHERE s.person_id = p.id
    ), '[]'::jsonb)::jsonb AS role_scopes
FROM person p
LEFT JOIN person_role pr
    ON pr.person_id = p.id
   AND (pr.expires_at IS NULL OR pr.expires_at > now())
LEFT JOIN teacher t ON t.mail = p.mail
WHERE (sqlc.narg('search')::text IS NULL
       OR p.mail ILIKE '%' || sqlc.narg('search')::text || '%'
       OR p.name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR t.short_name ILIKE '%' || sqlc.narg('search')::text || '%')
  AND (sqlc.arg('include_inactive')::boolean OR p.active)
  -- Service accounts are not people and have a screen of their own (service_account.sql).
  AND NOT p.service_account
GROUP BY p.id, t.short_name
ORDER BY COALESCE(NULLIF(t.short_name, ''), p.name), p.mail;

-- name: RoleGrantsByPerson :many
-- One person's grants as they actually are, expired ones included.
--
-- Deliberately not filtered: this is the detail view, and "DEANS_OFFICE, granted on Tuesday
-- by X, expired on Wednesday" is the answer to the only question this table gets asked —
-- who could see what, when. The permission lookups above are the ones that filter.
SELECT
    pr.role,
    pr.granted_at,
    pr.granted_by,
    pr.expires_at
FROM person_role pr
WHERE pr.person_id = $1
ORDER BY pr.role;

-- name: SetPersonActive :exec
-- Deactivation is how a leaver loses access to everything at once, tokens included.
--
-- The guard against deactivating the last administrator is not here. It cannot be: it depends
-- on a count over other rows, and a single statement that read that count would still race
-- with a concurrent deactivation. internal/store takes an advisory lock and checks first —
-- see AdminGrantLockKey.
UPDATE person
SET active = $2,
    updated_at = now()
WHERE id = $1;

-- name: SetPersonName :exec
-- Renaming somebody. Separate from the role and activity paths because it is the one edit
-- here that is not a permission change, and mixing it in would make every rename look like
-- one in the audit log.
UPDATE person
SET name = $2,
    updated_at = now()
WHERE id = $1;

-- name: GrantRole :exec
-- Idempotent in the sense that matters: granting a role somebody already holds updates its
-- expiry rather than failing, so "give me DEANS_OFFICE for another hour" is one call and not
-- a read-then-write race.
--
-- granted_at is refreshed with it. The row records the grant that is in force, and a
-- timestamp that pointed at a superseded one would be the wrong answer to the audit question.
--
-- A grant that had already run out is a different case: its row stayed (the scope tables
-- cascade on DELETE, and an expiry deletes nothing), and with it every study programme and
-- subject group the old grant was scoped to. Re-granting the role months later — for a
-- different programme — would revive those, and with them the reading of that programme's
-- unpublished wishes nobody chose this time. So the scopes of an expired grant go first, in
-- the same statement. A grant still in force keeps its scopes: extending it is the ordinary
-- case and must not drop what it was for.
WITH expired AS (
    SELECT 1
    FROM person_role
    WHERE person_id = $1 AND role = $2
      AND expires_at IS NOT NULL AND expires_at <= now()
),
dropped_programmes AS (
    DELETE FROM person_programme_scope
    WHERE person_id = $1 AND role = $2 AND EXISTS (SELECT 1 FROM expired)
),
dropped_groups AS (
    DELETE FROM person_subject_group_scope
    WHERE person_id = $1 AND role = $2 AND EXISTS (SELECT 1 FROM expired)
)
INSERT INTO person_role (person_id, role, granted_by, expires_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (person_id, role) DO UPDATE
SET granted_by = EXCLUDED.granted_by,
    granted_at = now(),
    expires_at = EXCLUDED.expires_at;

-- name: RevokeRole :exec
DELETE FROM person_role
WHERE person_id = $1 AND role = $2;

-- name: LockAdminGrants :exec
-- Serialise every change that could remove the last administrator.
--
-- The rule to protect is "at least one active person holds an unexpired ADMIN grant", and it
-- is a statement about a *set* of rows. Two administrators can each check it, each see the
-- other, and each commit a change that was only safe while the other did not happen — the
-- textbook write skew, and here its outcome is an installation nobody can get into.
--
-- A single clever statement does not fix it, because the two dangerous operations touch
-- different tables: revoking ADMIN writes person_role, deactivating an administrator writes
-- person. What they have in common is these rows, so both take this lock first and the second
-- one waits and then re-reads.
--
-- Row locks rather than an advisory lock on a constant: this is scoped to the current schema,
-- which is what lets the integration tests run in parallel, and it needs no magic number that
-- somebody else could pick again for something unrelated.
SELECT 1 FROM person_role WHERE role = 'ADMIN' FOR UPDATE;

-- name: CountOtherActiveAdmins :one
-- How many people other than this one could still administer the installation.
--
-- "Could still": active person, unexpired grant. A deactivated administrator and one whose
-- temporary grant ran out are both people who cannot let anybody back in, and counting them
-- would make the last-administrator guard pass at exactly the moment it is needed.
--
-- Called under the advisory lock, never on its own.
SELECT count(*)
FROM person_role pr
JOIN person p ON p.id = pr.person_id
WHERE pr.role = 'ADMIN'
  AND p.active
  AND (pr.expires_at IS NULL OR pr.expires_at > now())
  AND pr.person_id <> $1;

-- name: EnsurePerson :one
-- Get this mail address a person row, creating one if there is none.
--
-- The reconciliation of the protected administrators runs through here on every start, so it
-- has to be a no-op on the ordinary case. ON CONFLICT DO UPDATE rather than DO NOTHING,
-- because DO NOTHING returns no row and the caller would need a second query to find the id
-- of the person it just did not create.
--
-- name is only written when the row is created: a person renamed through the interface, or by
-- a future ZPA import, must not be renamed back on the next restart by a value somebody typed
-- into a YAML file once. The DO UPDATE therefore writes a column back to itself — a true
-- no-op that still produces a row to return, which DO NOTHING does not.
INSERT INTO person (id, mail, name)
VALUES ($1, $2, $3)
ON CONFLICT (mail) DO UPDATE
SET updated_at = person.updated_at
RETURNING id, mail, name, active, created_at, updated_at;

-- name: ProgrammeScopesFor :many
-- Which study programmes a set of people lead.
--
-- For a list of people in one statement rather than one per row, the same shape the catalogue
-- uses. Joined through person_role with the expiry filter, so a grant the database considers
-- over carries no programmes — the composite foreign key covers a revoked grant, and this covers
-- one that merely ran out.
SELECT s.person_id, s.role, p.id AS programme_id, p.code, p.title, p.active
FROM person_programme_scope s
JOIN programme p ON p.id = s.programme_id
JOIN person_role r ON r.person_id = s.person_id AND r.role = s.role
WHERE s.person_id = ANY (sqlc.arg(person_ids)::uuid[])
  AND (r.expires_at IS NULL OR r.expires_at > now())
ORDER BY s.person_id, p.code;

-- name: SubjectGroupScopesFor :many
-- Which subject groups a set of people lead.
--
-- The counterpart of ProgrammeScopesFor, one table over and with the same expiry filter: a
-- grant the database considers over carries no subject groups. The composite foreign key covers
-- a revoked grant, and this covers one that merely ran out.
--
-- Retired groups are kept. This answers "what is this person responsible for", and a leadership
-- nobody has revoked is still a leadership — unlike SubjectGroupsOfPerson, which answers "which
-- subjects does this person work in" and where a wound-up group is noise.
SELECT s.person_id, s.role, g.id AS subject_group_id, g.code, g.name, g.active
FROM person_subject_group_scope s
JOIN subject_group g ON g.id = s.subject_group_id
JOIN person_role r ON r.person_id = s.person_id AND r.role = s.role
WHERE s.person_id = ANY (sqlc.arg(person_ids)::uuid[])
  AND (r.expires_at IS NULL OR r.expires_at > now())
ORDER BY s.person_id, g.code;

-- name: AssignProgramme :exec
-- Give somebody's grant one more programme.
--
-- ON CONFLICT DO NOTHING rather than an error: setting the same list twice is not a mistake, and
-- the caller replaces the whole set anyway. The foreign key to person_role is what refuses an
-- assignment to somebody who does not hold the role — the check is the schema's, not a race
-- somebody has to remember here.
INSERT INTO person_programme_scope (person_id, role, programme_id, granted_by)
VALUES ($1, $2, $3, sqlc.narg(granted_by))
ON CONFLICT (person_id, role, programme_id) DO NOTHING;

-- name: UnassignProgrammes :exec
-- Take away every programme of one grant, so the caller can write the new set in the same
-- transaction.
--
-- Delete-then-insert rather than a diff: what is being replaced is one statement about who leads
-- what, and inside a transaction nobody reads the empty moment in between.
DELETE FROM person_programme_scope WHERE person_id = $1 AND role = $2;

-- name: ListTeacherAccounts :many
-- The people the examination office publishes, each with the account they have here.
--
-- The same LEFT JOIN on the address that Teacher.is_user is derived from, and deliberately
-- without `AND p.active`: this list is the one screen that has to tell "nobody of this address
-- may sign in" apart from "somebody deactivated them", and those are two different next steps.
-- person_id is what distinguishes them; the other person columns are COALESCEd because a
-- LEFT JOIN makes NOT NULL columns nullable and scanning NULL into a string fails at runtime.
--
-- Retired teachers — ones a successful import stopped mentioning — are left out. People the
-- source marks as no longer teaching are not: five such people are still named as responsible
-- for a module, and somebody who left has an account that still has to be closable.
SELECT
    t.id AS teacher_id,
    COALESCE(t.mail::text, '')::text AS mail,
    t.full_name,
    t.short_name,
    t.is_professor,
    t.is_lecturer_on_contract,
    t.is_honorary_professor,
    t.is_staff,
    t.active,
    t.faculty,
    t.last_semester,
    p.id AS person_id,
    COALESCE(p.mail::text, '')::text AS person_mail,
    COALESCE(p.name, '')::text AS person_name,
    COALESCE(p.active, false)::boolean AS person_active,
    COALESCE(
        array_agg(pr.role ORDER BY pr.role) FILTER (WHERE pr.role IS NOT NULL),
        ARRAY[]::text[]
    )::text[] AS roles
FROM teacher t
LEFT JOIN person p ON p.mail = t.mail
LEFT JOIN person_role pr
    ON pr.person_id = p.id
   AND (pr.expires_at IS NULL OR pr.expires_at > now())
WHERE t.retired_at IS NULL
GROUP BY t.id, p.id
ORDER BY t.short_name, t.id;

-- name: TeacherAccountByID :one
-- One teacher and their account, by teacher id.
--
-- No retired filter, unlike the list above. The id always comes from that list, so the only way
-- to be here with a retired teacher is that the import withdrew them between the screen loading
-- and somebody clicking — and answering "no such teacher" to a change that has already been
-- written would be a worse answer than the truth.
SELECT
    t.id AS teacher_id,
    COALESCE(t.mail::text, '')::text AS mail,
    t.full_name,
    t.short_name,
    t.is_professor,
    t.is_lecturer_on_contract,
    t.is_honorary_professor,
    t.is_staff,
    t.active,
    t.faculty,
    t.last_semester,
    p.id AS person_id,
    COALESCE(p.mail::text, '')::text AS person_mail,
    COALESCE(p.name, '')::text AS person_name,
    COALESCE(p.active, false)::boolean AS person_active,
    COALESCE(
        array_agg(pr.role ORDER BY pr.role) FILTER (WHERE pr.role IS NOT NULL),
        ARRAY[]::text[]
    )::text[] AS roles
FROM teacher t
LEFT JOIN person p ON p.mail = t.mail
LEFT JOIN person_role pr
    ON pr.person_id = p.id
   AND (pr.expires_at IS NULL OR pr.expires_at > now())
WHERE t.id = sqlc.arg(teacher_id)::uuid
GROUP BY t.id, p.id;

-- name: ProgrammeLeadsFor :many
-- Who leads each of these study programmes — the other direction of ProgrammeScopesFor.
--
-- Filtered to PROGRAMME_LEAD, because person_programme_scope also carries the partner reader's
-- programmes, and a colleague from a partner faculty who may read a programme's demand does not
-- lead it. The expiry filter is the same rule as in SubjectGroupLeadsFor and for the same
-- reason: a lead whose grant ran out is not a lead.
SELECT
    pr.code AS programme_code,
    p.id, p.mail, p.name,
    COALESCE(t.short_name, '')::text AS sort_name,
    p.active
FROM person_programme_scope s
JOIN programme pr ON pr.id = s.programme_id
JOIN person p ON p.id = s.person_id
JOIN person_role r ON r.person_id = s.person_id AND r.role = s.role
LEFT JOIN teacher t ON t.mail = p.mail
WHERE pr.code = ANY (sqlc.arg(programme_codes)::text[])
  AND s.role = 'PROGRAMME_LEAD'
  AND (r.expires_at IS NULL OR r.expires_at > now())
ORDER BY pr.code, COALESCE(NULLIF(t.short_name, ''), p.name), p.mail;
