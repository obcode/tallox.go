-- Reading the module catalogue.
--
-- The shape of this file is set by one decision: a list of modules is loaded in a fixed number
-- of statements rather than one per row. Four for a filtered list — the modules, their
-- components, their offerings, and the programmes — stitched together in Go. The catalogue is
-- 506 modules and 1784 offerings, so loading what a screen needs and joining it in memory is
-- both simpler than a loader framework and faster than the query-per-field it replaces.

-- name: ListProgrammes :many
-- The study programmes, including the one with no current regulations.
--
-- Only the ones this faculty plans, unless the caller asks for the others too. The catalogue
-- holds every programme the examination office's regulations mention, and some of them are not
-- this faculty's business — a picker that offered them would be asking somebody to plan a
-- programme nobody here runs. See migration 12 for why this is a column and not a rule.
--
-- Ordered by code, which is how the faculty says them and how a picker should show them.
SELECT id, code, title, active, planning_status
FROM programme
WHERE sqlc.arg('include_unplanned')::boolean OR planning_status = 'PLANNED'
ORDER BY code;

-- name: ProgrammeByCode :one
-- One programme, whatever its planning status.
--
-- Deliberately unfiltered: reading the demand of a programme that has run out is a legitimate
-- question — that is the record of what the faculty did — and the refusal to *write* one belongs
-- where the write is, with a sentence that says which of the two reasons applies.
SELECT id, code, title, active, planning_status
FROM programme
WHERE code = $1;

-- name: ListSpos :many
-- Every version of every programme's regulations, newest first within a programme.
--
-- Loaded whole rather than per programme: 29 rows, and every screen that shows one programme's
-- versions also has the others in a picker beside it.
SELECT s.id, s.programme_id, s.version, s.valid_from, s.primuss_id, p.code AS programme_code
FROM spo s
JOIN programme p ON p.id = s.programme_id
ORDER BY p.code, s.version DESC;

-- name: ListModules :many
-- The catalogue, filtered.
--
-- The programme filter is a union of two conditions and the second is not redundant: a module
-- counts in one of the programme's sets of regulations, OR the programme is its home. Measured
-- against the real catalogue, 26 active modules are reachable only through the second half, ten
-- of them in the largest programme — and the first thing a programme lead does is look for a
-- module they are responsible for.
--
-- The duty filter is applied through the same subquery rather than beside it, so that
-- "compulsory in this programme" cannot accidentally mean "compulsory anywhere". MIXED is
-- expressed as "has both", which is what makes it a filter rather than a label.
SELECT m.id, m.name, m.home_programme_id, m.responsible_teacher_id, m.course_type, m.frequency,
       m.contact_hours_per_week, m.credits, m.active, m.official, m.retired_at, m.zpa_module_ref,
       m.source, m.kind, m.project_based, m.semester_span, m.teaching_language, m.other_language,
       g.subject_group_id, sg.code AS subject_group_code, sg.name AS subject_group_name,
       sg.active AS subject_group_active
FROM module m
LEFT JOIN module_subject_group g ON g.module_id = m.id
LEFT JOIN subject_group sg ON sg.id = g.subject_group_id
WHERE (sqlc.narg('responsible')::uuid IS NULL
       OR m.responsible_teacher_id = sqlc.narg('responsible')::uuid)
  AND (sqlc.narg('programme')::text IS NULL
       OR EXISTS (SELECT 1 FROM programme hp
                   WHERE hp.id = m.home_programme_id AND hp.code = sqlc.narg('programme')::text)
       OR EXISTS (SELECT 1
                    FROM module_offering o
                    JOIN spo s ON s.id = o.spo_id
                    JOIN programme p ON p.id = s.programme_id
                   WHERE o.module_id = m.id
                     AND p.code = sqlc.narg('programme')::text
                     AND (sqlc.narg('spo')::uuid IS NULL OR s.id = sqlc.narg('spo')::uuid)))
  -- Narrowing to one version without naming a programme still means "counts in this version".
  AND (sqlc.narg('spo')::uuid IS NULL
       OR EXISTS (SELECT 1 FROM module_offering o
                   WHERE o.module_id = m.id AND o.spo_id = sqlc.narg('spo')::uuid))
  AND (sqlc.arg('any_frequency')::boolean
       OR m.frequency = ANY (sqlc.arg('frequencies')::text[]))
  AND (sqlc.narg('duty')::text IS NULL OR sqlc.narg('programme')::text IS NULL
       OR (SELECT CASE
                      WHEN bool_and(o.is_duty) THEN 'COMPULSORY'
                      WHEN bool_or(o.is_duty) THEN 'MIXED'
                      ELSE 'ELECTIVE'
                  END
             FROM module_offering o
             JOIN spo s ON s.id = o.spo_id
             JOIN programme p ON p.id = s.programme_id
            WHERE o.module_id = m.id
              AND p.code = sqlc.narg('programme')::text
              AND (sqlc.narg('spo')::uuid IS NULL OR s.id = sqlc.narg('spo')::uuid)
          ) = sqlc.narg('duty')::text)
  -- Two readings of the same box. The substring finds a fragment ("Datenb") and a code; the
  -- German stems find the words in any order and inflection, so "Digitale Transformation" also
  -- finds "Digitalen Transformation". Neither alone does both. No index on either: see the
  -- catalogue migration, the table is a few hundred rows.
  AND (sqlc.narg('search')::text IS NULL
       OR m.name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR to_tsvector('german', m.name) @@ plainto_tsquery('german', sqlc.narg('search')::text)
       OR EXISTS (SELECT 1 FROM module_offering o
                   WHERE o.module_id = m.id
                     AND array_to_string(o.module_codes, ' ')
                         ILIKE '%' || sqlc.narg('search')::text || '%'))
  AND (sqlc.arg('include_inactive')::boolean OR (m.active AND m.retired_at IS NULL))
  AND (NOT sqlc.arg('without_components')::boolean
       OR NOT EXISTS (SELECT 1 FROM module_component c WHERE c.module_id = m.id))
  -- The other half of October's work list, in the same shape and for the same reason: a bounded
  -- set somebody can open, work through and see shrink.
  AND (NOT sqlc.arg('without_subject_group')::boolean OR g.module_id IS NULL)
  AND (sqlc.narg('subject_group')::uuid IS NULL
       OR g.subject_group_id = sqlc.narg('subject_group')::uuid)
  AND (sqlc.narg('project_based')::boolean IS NULL
       OR m.project_based = sqlc.narg('project_based')::boolean)
  -- The same two halves as the programme filter, for every programme of one degree: at home in
  -- one, or counting in one of its regulations. A module that counts in a bachelor's and in a
  -- master's matches both, and a programme without a recorded degree matches neither.
  AND (sqlc.narg('degree')::text IS NULL
       OR EXISTS (SELECT 1 FROM programme hp
                   WHERE hp.id = m.home_programme_id AND hp.degree = sqlc.narg('degree')::text)
       OR EXISTS (SELECT 1
                    FROM module_offering o
                    JOIN spo s ON s.id = o.spo_id
                    JOIN programme p ON p.id = s.programme_id
                   WHERE o.module_id = m.id
                     AND p.degree = sqlc.narg('degree')::text))
-- A module with no name sorts last rather than first: the empty string would otherwise put the
-- handful of nameless ones at the top of every list in the system.
ORDER BY (m.name = ''), m.name, m.id;

-- name: ModuleByID :one
SELECT m.id, m.name, m.home_programme_id, m.responsible_teacher_id, m.course_type, m.frequency,
       m.contact_hours_per_week, m.credits, m.active, m.official, m.retired_at, m.zpa_module_ref,
       m.source, m.kind, m.project_based, m.semester_span, m.teaching_language, m.other_language,
       g.subject_group_id, sg.code AS subject_group_code, sg.name AS subject_group_name,
       sg.active AS subject_group_active
FROM module m
LEFT JOIN module_subject_group g ON g.module_id = m.id
LEFT JOIN subject_group sg ON sg.id = g.subject_group_id
WHERE m.id = $1;

-- name: ModuleComponentsFor :many
-- The splits of a set of modules, in one statement.
SELECT id, module_id, kind, teaching_hours, position
FROM module_component
WHERE module_id = ANY (sqlc.arg(module_ids)::uuid[])
ORDER BY module_id, position;

-- name: ModuleOfferingsFor :many
-- Where a set of modules counts, in one statement, joined to the regulations they count in.
--
-- Unfiltered by programme on purpose, even when the list was filtered by one. A module's
-- offerings are what "where does this count" means, and answering it with only the programme
-- somebody happened to filter by would make the same module look different depending on how it
-- was found.
SELECT o.id, o.module_id, o.spo_id, o.is_duty, o.module_codes, o.focuses, o.baskets,
       o.min_programme_semester,
       s.version AS spo_version, s.valid_from AS spo_valid_from, s.primuss_id AS spo_primuss_id,
       p.id AS programme_id, p.code AS programme_code, p.title AS programme_title,
       p.active AS programme_active
FROM module_offering o
JOIN spo s ON s.id = o.spo_id
JOIN programme p ON p.id = s.programme_id
WHERE o.module_id = ANY (sqlc.arg(module_ids)::uuid[])
ORDER BY o.module_id, p.code, s.version DESC;

-- name: ReplaceModuleComponents :exec
-- Clear a module's split, so the caller can write the new one in the same transaction.
--
-- Delete-then-insert rather than a diff, because the entries only mean anything together: what
-- is being replaced is one statement about a module, not a set of independent rows. Inside a
-- transaction, so nobody reads the empty moment in between.
DELETE FROM module_component WHERE module_id = $1;

-- name: InsertModuleComponent :exec
INSERT INTO module_component (module_id, kind, teaching_hours, position, created_by)
VALUES ($1, $2, $3, $4, sqlc.narg(created_by));

-- name: ProgrammesByIDs :many
-- A handful of programmes by id, without their regulations.
--
-- For `me`, which has to turn the programme ids an actor carries into codes a person reads. The
-- full list with its regulations attached would be two statements and 29 rows of examination
-- regulations for a field that renders two letters.
SELECT id, code, title, active, planning_status
FROM programme
WHERE id = ANY (sqlc.arg(ids)::uuid[])
ORDER BY code;

-- name: ListTeachers :many
-- The people who teach, with whether somebody of that address may sign in here.
--
-- The LEFT JOIN to person is the link between the two lists, and it is done here rather than
-- stored as a column so that somebody admitted this morning is connected now rather than after
-- the next import. `mail` is citext on both sides, so the casing the identity provider happens
-- to use does not decide the answer.
--
-- `p.active` belongs in the join condition and not beside it: is_user says whether somebody of
-- this address may sign in, and a deactivated person may not — deactivating is how this system
-- takes everything away at once. In a WHERE it would instead drop the teacher from the list.
--
-- Retired teachers — ones a successful import stopped mentioning — are left out entirely,
-- unlike the source's own `active` flag which is a column and a filter. The two are different
-- questions: "no longer teaching" is worth seeing, "no longer published" is not.
-- COALESCE, and it is not cosmetic: three of the 257 carry no address, sqlc cannot know that a
-- cast is nullable, and scanning NULL into a string fails at runtime rather than at build time.
-- Empty means absent, which is what the domain type says too.
SELECT t.id, COALESCE(t.mail::text, '')::text AS mail, t.full_name, t.short_name,
       t.is_professor, t.is_lecturer_on_contract, t.is_honorary_professor, t.is_staff,
       t.active, t.faculty, t.last_semester,
       (p.id IS NOT NULL)::boolean AS is_user,
       (t.source = 'LOCAL')::boolean AS entered_by_hand,
       -- The examination office's id, empty for somebody entered by hand. Text, because it is
       -- an identifier and not a number to calculate with.
       COALESCE(t.zpa_teacher_ref::text, '')::text AS zpa_id,
       -- Who entered the row by hand, for the ZPA as the person to ask (zpaExport). Empty for a
       -- row the import created. created_by has no foreign key, and the account may since have
       -- been deactivated: its name is still who entered it, so no `active` here. The teacher
       -- row of that person, if any, gives the plain spelling of the name (domain.PlainName).
       COALESCE(cb.name, '')::text AS entered_by_name,
       COALESCE(cbt.short_name, '')::text AS entered_by_sort_name,
       COALESCE(cb.mail::text, '')::text AS entered_by_mail
FROM teacher t
LEFT JOIN person p ON p.mail = t.mail AND p.active
LEFT JOIN person cb ON cb.id = t.created_by
LEFT JOIN teacher cbt ON cbt.mail = cb.mail
WHERE t.retired_at IS NULL
  AND (sqlc.arg('include_inactive')::boolean OR t.active)
  AND (sqlc.narg('search')::text IS NULL
       OR t.full_name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR t.short_name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR t.mail::text ILIKE '%' || sqlc.narg('search')::text || '%')
ORDER BY t.short_name, t.id;

-- name: TeachersByID :many
-- A handful of teachers by id, for attaching them to the modules they are responsible for.
-- COALESCE, and it is not cosmetic: three of the 257 carry no address, sqlc cannot know that a
-- cast is nullable, and scanning NULL into a string fails at runtime rather than at build time.
-- Empty means absent, which is what the domain type says too.
SELECT t.id, COALESCE(t.mail::text, '')::text AS mail, t.full_name, t.short_name,
       t.is_professor, t.is_lecturer_on_contract, t.is_honorary_professor, t.is_staff,
       t.active, t.faculty, t.last_semester,
       (p.id IS NOT NULL)::boolean AS is_user,
       (t.source = 'LOCAL')::boolean AS entered_by_hand,
       -- The examination office's id, empty for somebody entered by hand. Text, because it is
       -- an identifier and not a number to calculate with.
       COALESCE(t.zpa_teacher_ref::text, '')::text AS zpa_id,
       -- Who entered the row by hand, for the ZPA as the person to ask (zpaExport). Empty for a
       -- row the import created. created_by has no foreign key, and the account may since have
       -- been deactivated: its name is still who entered it, so no `active` here. The teacher
       -- row of that person, if any, gives the plain spelling of the name (domain.PlainName).
       COALESCE(cb.name, '')::text AS entered_by_name,
       COALESCE(cbt.short_name, '')::text AS entered_by_sort_name,
       COALESCE(cb.mail::text, '')::text AS entered_by_mail
FROM teacher t
LEFT JOIN person p ON p.mail = t.mail AND p.active
LEFT JOIN person cb ON cb.id = t.created_by
LEFT JOIN teacher cbt ON cbt.mail = cb.mail
WHERE t.id = ANY (sqlc.arg(ids)::uuid[]);

-- name: InsertLocalTeacher :one
-- Somebody who teaches and whom the ZPA does not list yet — typically a lecturer on contract won
-- for next semester. No zpa_teacher_ref, and the constraint says so rather than this statement.
-- The unique index on mail is what makes a second click, or an address the ZPA already lists, a
-- 23505 rather than a second row for the same human.
INSERT INTO teacher (mail, full_name, short_name, is_lecturer_on_contract, source, created_by)
VALUES (sqlc.arg(mail)::text, sqlc.arg(full_name), sqlc.arg(short_name),
        sqlc.arg(is_lecturer_on_contract), 'LOCAL', sqlc.narg(created_by))
RETURNING id;

-- name: UpdateLocalTeacher :one
-- Correct one, or take it out of the lists with active = false. The WHERE clause names the
-- source, so this can never touch a row the import owns: a mistyped id changes nothing.
UPDATE teacher
SET mail                    = sqlc.arg(mail)::text,
    full_name               = sqlc.arg(full_name),
    short_name              = sqlc.arg(short_name),
    is_lecturer_on_contract = sqlc.arg(is_lecturer_on_contract),
    active                  = sqlc.arg(active),
    updated_at              = now()
WHERE id = sqlc.arg(id) AND source = 'LOCAL'
RETURNING id;

-- name: MailBelongsToAnotherAccount :one
-- Whether an address is already somebody's account, other than through this very teacher row.
--
-- A person with an account and no teacher row is assignable as that person already. A teacher
-- row with the same address beside it would be the same human twice, and the two would split
-- every sum over assignments between them. The exception is the row being edited: once its
-- address has an account, that is the link working as designed, not a second identity.
SELECT EXISTS (
    SELECT 1 FROM person p
     WHERE p.mail = sqlc.arg(mail)::text::citext
       AND NOT EXISTS (
           SELECT 1 FROM teacher t
            WHERE t.id = sqlc.narg(teacher_id)::uuid AND t.mail = p.mail
       )
)::bool AS taken;

-- name: ModulesByIDs :many
-- A handful of modules by id, for attaching them to the instances that offer them.
--
-- The demand of a semester names tens of modules and the catalogue holds 506, so the list query
-- with a filter would read the whole table to answer a question about twenty rows. Same ordering
-- as the list, so that a screen sorted by module reads the same way in both places.
SELECT m.id, m.name, m.home_programme_id, m.responsible_teacher_id, m.course_type, m.frequency,
       m.contact_hours_per_week, m.credits, m.active, m.official, m.retired_at, m.zpa_module_ref,
       m.source, m.kind, m.project_based, m.semester_span, m.teaching_language, m.other_language,
       g.subject_group_id, sg.code AS subject_group_code, sg.name AS subject_group_name,
       sg.active AS subject_group_active
FROM module m
LEFT JOIN module_subject_group g ON g.module_id = m.id
LEFT JOIN subject_group sg ON sg.id = g.subject_group_id
WHERE m.id = ANY (sqlc.arg(ids)::uuid[])
ORDER BY (m.name = ''), m.name, m.id;


-- name: InsertLocalModule :one
-- A course the faculty enters itself: not in the examination office's catalogue, or not yet.
--
-- No zpa_module_ref, and the constraint says so rather than this statement — see migration 11.
-- `active` and `official` keep their defaults: both are statements about what the examination
-- office says, and about a local row it says nothing.
INSERT INTO module (home_programme_id, name, course_type, frequency, contact_hours_per_week,
                    credits, source, kind, created_by)
VALUES ($1, $2, $3, $4, sqlc.narg('contact_hours_per_week'), sqlc.narg('credits'),
        'LOCAL', sqlc.arg('kind'), sqlc.narg('created_by'))
RETURNING id, name, home_programme_id, responsible_teacher_id, course_type, frequency,
       contact_hours_per_week, credits, active, official, retired_at, zpa_module_ref,
       source, kind;

-- name: FileNewLocalModule :execrows
-- The subject group a local module is entered with, in the transaction that inserts it.
--
-- Selected from subject_group rather than inserted as a value, so that "exists and is active" is
-- asked by the same statement that writes: a group retired a moment earlier yields no row, and
-- the caller rolls the whole module back. A plain INSERT would only catch a group that does not
-- exist (through the foreign key) and would file the module under a retired one.
INSERT INTO module_subject_group (module_id, subject_group_id, assigned_by)
SELECT sqlc.arg(module_id)::uuid, g.id, sqlc.narg(assigned_by)::uuid
FROM subject_group g
WHERE g.id = sqlc.arg(subject_group_id)::uuid
  AND g.active;

-- name: UpdateLocalModule :one
-- Correct one, or take it out of the lists with active = false.
--
-- The home programme is not among the editable fields: it is what the permission is judged
-- against, so moving it would be moving the row out of the reach of the person doing it. The
-- WHERE clause names the source, so this can never touch an imported row — a mistyped id then
-- changes nothing rather than editing the catalogue. A merged course is no longer one to edit:
-- bringing it back into the lists would show a second row for a course whose instances moved.
UPDATE module
SET name = $2,
    course_type = $3,
    frequency = $4,
    contact_hours_per_week = sqlc.narg('contact_hours_per_week'),
    credits = sqlc.narg('credits'),
    kind = sqlc.arg('kind'),
    active = sqlc.arg('active'),
    updated_at = now()
WHERE id = $1 AND source = 'LOCAL' AND merged_into_id IS NULL
RETURNING id, name, home_programme_id, responsible_teacher_id, course_type, frequency,
       contact_hours_per_week, credits, active, official, retired_at, zpa_module_ref,
       source, kind;


-- name: ModuleHasOpenInstance :one
-- Whether a module is still in the demand of a semester that is not over.
--
-- What keeps a local course from being taken out of the lists while it still costs hours: a
-- deactivated module disappears from the demand page, and its instances would go on counting
-- where nobody sees them. FINAL is the only phase that ends a semester, so it is the only one
-- that does not count.
SELECT EXISTS (
    SELECT 1
      FROM course_instance ci
      JOIN semester s ON s.id = ci.semester_id
     WHERE ci.module_id = $1
       AND s.phase <> 'FINAL'
)::bool AS open;

-- name: ModuleIsTakenOutOfLists :one
-- Whether a module is a local course somebody took out of the lists, read under a share lock.
--
-- The other half of ModuleHasOpenInstance. Deactivating writes the module row and then asks for
-- open instances; declaring one locks the same row and then inserts. Whichever comes second
-- waits for the first to commit and then sees what it did, so the two can never both succeed.
-- Imported rows answer false: their `active` is the examination office's flag, not a decision
-- of this faculty, and planning has never asked about it.
SELECT (source = 'LOCAL' AND NOT active)::bool AS inactive
  FROM module
 WHERE id = $1
   FOR SHARE;

-- name: SetProgrammePlanningStatus :one
-- Record that this faculty plans a programme, or no longer does.
--
-- By code rather than by id: this is the one screen where somebody types what they mean, and the
-- code is what they mean. Returns no row for a code that names no programme, which the service
-- turns into the ordinary "no such programme".
UPDATE programme
SET planning_status = sqlc.arg('planning_status'),
    planning_status_set_at = now(),
    planning_status_set_by = sqlc.narg('set_by'),
    updated_at = now()
WHERE code = sqlc.arg('code')
RETURNING id, code, title, active, planning_status;

-- name: SetProgrammeDegree :one
-- Record whether a programme leads to a bachelor's or a master's, or take it back with NULL.
--
-- By code, like the planning status next to it. Who and when are written on taking it back too:
-- "somebody cleared this on Tuesday" is a different state from "nobody ever said".
UPDATE programme
SET degree = sqlc.narg('degree'),
    degree_set_at = now(),
    degree_set_by = sqlc.narg('set_by'),
    updated_at = now()
WHERE code = sqlc.arg('code')
RETURNING id, code, title, active, planning_status;

-- name: ListProgrammeDegrees :many
-- Every programme with a recorded degree, by code.
--
-- A lookup table rather than a column on every programme read: a programme reaches the API from
-- some twenty queries, and a column added to some of them would read as "not recorded" on the
-- others. Thirty rows, read once per operation that asks.
SELECT code, degree::text AS degree
FROM programme
WHERE degree IS NOT NULL
ORDER BY code;

-- name: SetModuleProjectBased :execrows
-- Mark a module as a practice-accompanying course (PBLV), or take the mark back. The faculty's own fact,
-- like the split: the import never writes this column.
UPDATE module SET project_based = sqlc.arg(project_based)::bool, updated_at = now()
WHERE id = sqlc.arg(id)::uuid;

-- name: SetModuleSemesterSpan :execrows
-- Over how many semesters a module runs. The faculty's own fact, like the split: the import never
-- writes this column.
UPDATE module SET semester_span = sqlc.arg(semester_span)::smallint, updated_at = now()
WHERE id = sqlc.arg(id)::uuid;

-- name: TeacherZPARefs :many
-- Every teacher the examination office lists, with its id, for the export (zpaExport): keyed by
-- the teacher row for an assignment to somebody without an account, and by the address for one
-- to an account — an assignment names the account where there is one. Retired ones included,
-- because an assignment may still name them.
SELECT t.id, COALESCE(t.mail::text, '')::text AS mail, t.zpa_teacher_ref::text AS zpa_id
FROM teacher t
WHERE t.zpa_teacher_ref IS NOT NULL;
