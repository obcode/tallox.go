-- Assignments: who holds each part of a course instance.
--
-- THE RULE THIS FILE IS MADE OF
--
-- The same rule wish.sql is made of, and the same file-level contract. Every SELECT here carries
-- the same four filter parameters and they are not optional. The visibility rule is a WHERE
-- clause — internal/policy decides it, this is where it runs — and a query written without it is
-- not a slow query, it is a leak.
--
--     @scope = 'all'            no restriction
--     @scope = 'own'            what the caller holds themselves
--     @scope = 'own_or_scoped'  their own, plus the programmes and subject groups they lead
--     anything else             nothing at all
--
-- The unknown value matching no branch is deliberate and mirrors AssignmentFilter.Matches, whose
-- default arm returns false: the safe reading of "I do not know how much you may see" is nothing.
--
-- WHAT IS NOT IN THIS FILE
--
-- **There is no COUNT.** "Zwei der drei Praktika sind schon vergeben" is the confidential fact
-- with the names taken out, and an aggregate that skips the filter is the same failure as a list
-- that skips it, only harder to notice. Whoever wants a number counts the rows they were allowed
-- to read. store.TestEveryAssignmentQueryIsFiltered reads this file and requires the predicate in
-- every SELECT, and refuses a COUNT anywhere in it.
--
-- THE ASSIGNEE IS TWO COLUMNS AND ONE PERSON
--
-- Exactly one of person_id and teacher_id is set. The name and the address are read from whichever
-- it is, so every projection here coalesces the pair rather than making its caller branch. The
-- filter, though, compares person_id alone: somebody with no account holds no row "of their own",
-- which is the rule and not an oversight.

-- name: AssignmentsOfSemester :many
-- The assignments of one semester — or of every semester — filtered, with everything a screen
-- needs to render a row.
--
-- The semester is optional, and there is exactly one caller allowed to leave it out: "what am I
-- teaching, everywhere". That question does not depend on the confidentiality rule at all, so it
-- needs no semester to read a publication date from. Every other caller passes one, because the
-- rule *is* per semester.
--
-- One query for the assignment screen and for a lecturer's own timetable both, because they
-- differ only in what the filter lets through. A second query "for planners" would be a second
-- place for the rule to be forgotten.
--
-- The joins carry the two things the rule is scoped by — the programme of the instance and the
-- subject group of its module. module_subject_group is a LEFT JOIN and has to be: a module nobody
-- has sorted yet is the ordinary state, and its parts are still held by somebody.
SELECT
    a.id, a.instance_part_id, a.person_id, a.teacher_id, a.note,
    a.assigned_by, a.created_at, a.updated_at,
    p.kind AS part_kind, p.position AS part_position, p.teaching_hours AS part_teaching_hours,
    p.serves_sibling_tracks,
    ci.id AS course_instance_id, ci.track, ci.topic, ci.programme_semester,
    -- How the cohort is taught, so that an instance read through an assignment or a wish says the
    -- same as one read on its own (CourseInstance.delivery, taughtInEnglish, cie).
    ci.delivery, ci.taught_in_english, ci.cie AS instance_cie,
    sem.code AS semester_code, sem.phase AS semester_phase,
    prog.id AS programme_id, prog.code AS programme_code, prog.title AS programme_title,
    m.id AS module_id, m.name AS module_name,
    -- What the module description says about language: Module.englishPossible, and the catalogue's
    -- default behind taughtInEnglish.
    m.source AS module_source, m.teaching_language AS module_teaching_language,
    m.other_language AS module_other_language,
    -- One assignee out of two columns. COALESCE rather than two nullable pairs the caller has to
    -- pick between: which table the row came from is a fact about accounts, not about teaching,
    -- and every screen that rendered it separately would render it the same way in the end.
    COALESCE(person.name, t.full_name, '')::text AS assignee_name,
    COALESCE(person.mail, t.mail, '')::citext AS assignee_mail,
    COALESCE(NULLIF(ts.short_name, ''), NULLIF(t.short_name, ''), person.name, t.full_name, '')::text
        AS assignee_sort_name
FROM assignment a
JOIN instance_part p ON p.id = a.instance_part_id
JOIN course_instance ci ON ci.id = p.course_instance_id
JOIN semester sem ON sem.id = ci.semester_id
JOIN programme prog ON prog.id = ci.programme_id
JOIN module m ON m.id = ci.module_id
LEFT JOIN module_subject_group msg ON msg.module_id = m.id
LEFT JOIN person ON person.id = a.person_id
LEFT JOIN teacher t ON t.id = a.teacher_id
-- The examination office's short name for an assignee who does have an account, so that a list
-- sorts the same way whether or not somebody happens to be in the catalogue. Same join wish.sql
-- makes, and on the same key: the address is what makes the two rows one person.
LEFT JOIN teacher ts ON ts.mail = person.mail
WHERE (sqlc.narg('semester_id')::uuid IS NULL
       OR ci.semester_id = sqlc.narg('semester_id')::uuid)
  AND (sqlc.narg('programme')::text IS NULL OR prog.code = sqlc.narg('programme')::text)
  AND (sqlc.narg('module')::uuid IS NULL OR m.id = sqlc.narg('module')::uuid)
  AND (sqlc.narg('instance')::uuid IS NULL OR ci.id = sqlc.narg('instance')::uuid)
  AND (sqlc.narg('person')::uuid IS NULL OR a.person_id = sqlc.narg('person')::uuid)
  AND (
      sqlc.arg('scope')::text = 'all'
      OR (sqlc.arg('scope')::text = 'own'
          AND a.person_id = sqlc.arg(assignee_id)::uuid)
      OR (sqlc.arg('scope')::text = 'own_or_scoped'
          AND (a.person_id = sqlc.arg(assignee_id)::uuid
               OR prog.id = ANY (sqlc.arg(programme_ids)::uuid[])
               OR msg.subject_group_id = ANY (sqlc.arg(subject_group_ids)::uuid[])))
  )
-- The semester first, because the list across all of them is grouped by it — and because the code
-- sorts chronologically as text, which is what its format is for. Then the screen's own order:
-- module, cohort, and the parts of a cohort in the order somebody arranged them.
ORDER BY sem.code, m.name, ci.track, p.position, p.kind, a.id;

-- name: AssignmentByID :one
-- One assignment, through the same filter. A detail view that skipped it would be the hole the
-- list does not have — and the realistic shape of that mistake is somebody adding a by-id lookup
-- because "it is only one row".
SELECT
    a.id, a.instance_part_id, a.person_id, a.teacher_id, a.note,
    a.assigned_by, a.created_at, a.updated_at,
    p.kind AS part_kind, p.position AS part_position, p.teaching_hours AS part_teaching_hours,
    p.serves_sibling_tracks,
    ci.id AS course_instance_id, ci.track, ci.topic, ci.programme_semester,
    -- How the cohort is taught, so that an instance read through an assignment or a wish says the
    -- same as one read on its own (CourseInstance.delivery, taughtInEnglish, cie).
    ci.delivery, ci.taught_in_english, ci.cie AS instance_cie,
    sem.code AS semester_code, sem.phase AS semester_phase,
    prog.id AS programme_id, prog.code AS programme_code, prog.title AS programme_title,
    m.id AS module_id, m.name AS module_name,
    -- What the module description says about language: Module.englishPossible, and the catalogue's
    -- default behind taughtInEnglish.
    m.source AS module_source, m.teaching_language AS module_teaching_language,
    m.other_language AS module_other_language,
    COALESCE(person.name, t.full_name, '')::text AS assignee_name,
    COALESCE(person.mail, t.mail, '')::citext AS assignee_mail,
    COALESCE(NULLIF(ts.short_name, ''), NULLIF(t.short_name, ''), person.name, t.full_name, '')::text
        AS assignee_sort_name
FROM assignment a
JOIN instance_part p ON p.id = a.instance_part_id
JOIN course_instance ci ON ci.id = p.course_instance_id
JOIN semester sem ON sem.id = ci.semester_id
JOIN programme prog ON prog.id = ci.programme_id
JOIN module m ON m.id = ci.module_id
LEFT JOIN module_subject_group msg ON msg.module_id = m.id
LEFT JOIN person ON person.id = a.person_id
LEFT JOIN teacher t ON t.id = a.teacher_id
LEFT JOIN teacher ts ON ts.mail = person.mail
WHERE a.id = sqlc.arg(id)::uuid
  AND (
      sqlc.arg('scope')::text = 'all'
      OR (sqlc.arg('scope')::text = 'own'
          AND a.person_id = sqlc.arg(assignee_id)::uuid)
      OR (sqlc.arg('scope')::text = 'own_or_scoped'
          AND (a.person_id = sqlc.arg(assignee_id)::uuid
               OR prog.id = ANY (sqlc.arg(programme_ids)::uuid[])
               OR msg.subject_group_id = ANY (sqlc.arg(subject_group_ids)::uuid[])))
  );

-- name: FillInstancePart :one
-- Fill a part that nobody holds. Returns no row if somebody already does, or if another faculty
-- teaches it.
--
-- ON CONFLICT DO NOTHING rather than an upsert, and that is the compare-and-set half of this
-- file. A caller who names no assignment to replace is saying "I believe this part is free", so
-- the write has to be conditional on that belief still being true — otherwise the second of two
-- people filling the same part at the same moment would silently overwrite the first, and both
-- would leave believing they had decided it.
--
-- Two roles may write this row since 2026-08-27, so this is not a theoretical case.
--
-- And only a part this faculty teaches (migration 29). A part another faculty gives has nobody
-- here to hold it, and the condition is in the statement rather than in Go for the reason the
-- conflict clause is: the part can be handed away between the check and the insert. FOR SHARE is
-- what makes that true — it waits for LockInstancePart, and after the wait PostgreSQL re-reads the
-- row and drops it if it is no longer ours, so the insert finds nothing to insert.
INSERT INTO assignment (instance_part_id, person_id, teacher_id, note, assigned_by)
SELECT
    ip.id,
    sqlc.narg('person_id')::uuid,
    sqlc.narg('teacher_id')::uuid,
    sqlc.arg(note)::text,
    sqlc.narg('assigned_by')::uuid
FROM instance_part ip
WHERE ip.id = sqlc.arg(instance_part_id)::uuid
  AND ip.taught_by IS NULL
FOR SHARE
ON CONFLICT (instance_part_id) DO NOTHING
RETURNING id;

-- name: ReplaceAssignment :one
-- Hand a part to somebody else. Returns no row if the assignment being replaced is gone.
--
-- Compare-and-set, the same shape AdvanceSemesterPhase takes and for the same reason: @replacing
-- is the assignment the caller was looking at. If somebody else has since cleared or changed it,
-- no rows come back and the caller is told rather than overwriting a decision they never saw.
--
-- Read-then-write in Go would pass its unit test and race here, which is precisely the situation
-- two write-eligible roles produce.
UPDATE assignment
SET person_id = sqlc.narg('person_id')::uuid,
    teacher_id = sqlc.narg('teacher_id')::uuid,
    note = sqlc.arg(note)::text,
    assigned_by = sqlc.narg('assigned_by')::uuid,
    updated_at = now()
WHERE id = sqlc.arg(replacing)::uuid
  AND instance_part_id = sqlc.arg(instance_part_id)::uuid
RETURNING id;

-- name: AssignmentHolder :one
-- Who holds an assignment before it is replaced, locked until the replacement commits. Ids only:
-- the caller compares it with the new holder to decide whether the CiE offer is adopted (see
-- AdoptCiEOffers), and nothing of it leaves the store.
SELECT person_id FROM assignment WHERE id = sqlc.arg(id)::uuid FOR UPDATE;

-- name: AdoptCiEOffers :execrows
-- List a cohort as a course in English (CiE) where the person who teaches it offered that with
-- their wish. Decided 2026-12-03: the offer made with the wish is adopted once the person holds a
-- part of the cohort, so nobody has to tick the box a second time.
--
-- Only once the semester's assignments are published. course_instance.cie is public, the
-- assignment is not until then, and a box that ticked itself the moment somebody was put on a
-- part would tell everybody who was. Publishing adopts for the whole semester at once (semester
-- given), and after that every new assignment adopts for its own cohort (assignment given).
--
-- Only ever sets, never clears: a listing somebody took off again stays off unless a new person
-- comes onto the cohort. That is why an assignment adopts only for an assignee who held nothing
-- else of the cohort before — handing somebody a second laboratory group, or editing the note,
-- is not a reason to undo their own decision.
--
-- Only where the module allows English (domain.EnglishPossible, spelled out here), the same rule
-- setCourseInstanceCiE applies; a wish could carry the offer under a catalogue that has changed
-- since. "Holds a part of the cohort" is TeachesCourseInstance's reading: a lecture shared with
-- the parallel cohorts counts for each of them, so an offer on IF1B is adopted by whoever gives the
-- one lecture that sits on IF1A.
--
-- A course in English runs in English (decided 2026-12-15): a cohort listed here that runs in
-- German switches to English with it, stored as UpdateCourseInstanceCiE stores it.
UPDATE course_instance ci
SET cie = true,
    taught_in_english = CASE
        WHEN NOT COALESCE(ci.taught_in_english, m.teaching_language = 'EN', false)
        THEN NULLIF(true, COALESCE(m.teaching_language = 'EN', false))
        ELSE ci.taught_in_english
    END,
    updated_at = now()
FROM module m, semester sem
WHERE m.id = ci.module_id
  AND sem.id = ci.semester_id
  AND sem.assignments_published_at IS NOT NULL
  AND (sqlc.narg('semester_id')::uuid IS NULL OR ci.semester_id = sqlc.narg('semester_id')::uuid)
  AND NOT ci.cie
  AND (m.source = 'LOCAL' OR m.teaching_language = 'EN' OR m.other_language = 'EN')
  AND EXISTS (
      SELECT 1
      FROM wish w
      JOIN course_instance holder
        ON holder.semester_id = ci.semester_id
       AND holder.module_id = ci.module_id
       AND holder.programme_id = ci.programme_id
      JOIN instance_part ip
        ON ip.course_instance_id = holder.id
       AND (holder.id = ci.id OR ip.serves_sibling_tracks)
      JOIN assignment a
        ON a.instance_part_id = ip.id
       AND a.person_id = w.person_id
      WHERE w.course_instance_id = ci.id
        AND w.cie
        AND (sqlc.narg('assignment_id')::uuid IS NULL OR a.id = sqlc.narg('assignment_id')::uuid)
        AND (sqlc.narg('assignment_id')::uuid IS NULL OR NOT EXISTS (
            SELECT 1
            FROM course_instance other_holder
            JOIN instance_part other_ip
              ON other_ip.course_instance_id = other_holder.id
             AND (other_holder.id = ci.id OR other_ip.serves_sibling_tracks)
            JOIN assignment other
              ON other.instance_part_id = other_ip.id
            WHERE other_holder.semester_id = ci.semester_id
              AND other_holder.module_id = ci.module_id
              AND other_holder.programme_id = ci.programme_id
              AND other.person_id = w.person_id
              AND other.id <> a.id))
  );

-- name: InstancePartTaughtBy :one
-- Who else teaches a part, read when a fill came back empty: the two reasons it can are different
-- sentences. NULL for ours.
SELECT taught_by FROM instance_part WHERE id = $1;

-- name: ClearAssignment :execrows
-- Give a part back. The row count is the answer: nothing cleared means it was not there.
DELETE FROM assignment WHERE id = sqlc.arg(id)::uuid;

-- name: PartWriteContext :one
-- Everything the write rule needs about one part, in one statement.
--
-- Both halves of MayWriteAssignment hang off the instance the part belongs to — the phase from its
-- semester, the two responsibility axes from its programme and its module's subject group — so
-- reading them one at a time would be three round trips and three chances to decide against a
-- state that has since moved. Same reasoning as CourseInstanceByPartID in demand.sql, which this
-- extends rather than reuses because that one predates the subject group.
--
-- Deliberately not filtered: this answers "may I write here", and a caller who may not is told so
-- by the policy rather than by an empty row. What it exposes is the phase and two ids of a part
-- whose id the caller already had.
SELECT
    p.id AS instance_part_id,
    ci.id AS course_instance_id,
    sem.code AS semester_code,
    sem.phase AS semester_phase,
    sem.assignments_published_at,
    prog.id AS programme_id,
    msg.subject_group_id,
    a.id AS assignment_id
FROM instance_part p
JOIN course_instance ci ON ci.id = p.course_instance_id
JOIN semester sem ON sem.id = ci.semester_id
JOIN programme prog ON prog.id = ci.programme_id
JOIN module m ON m.id = ci.module_id
LEFT JOIN module_subject_group msg ON msg.module_id = m.id
LEFT JOIN assignment a ON a.instance_part_id = p.id
WHERE p.id = sqlc.arg(instance_part_id)::uuid;

-- name: AssignmentWriteContextByID :one
-- The same context, reached from an assignment rather than from a part. For clearing one.
SELECT
    p.id AS instance_part_id,
    ci.id AS course_instance_id,
    sem.code AS semester_code,
    sem.phase AS semester_phase,
    sem.assignments_published_at,
    prog.id AS programme_id,
    msg.subject_group_id,
    a.id AS assignment_id
FROM assignment a
JOIN instance_part p ON p.id = a.instance_part_id
JOIN course_instance ci ON ci.id = p.course_instance_id
JOIN semester sem ON sem.id = ci.semester_id
JOIN programme prog ON prog.id = ci.programme_id
JOIN module m ON m.id = ci.module_id
LEFT JOIN module_subject_group msg ON msg.module_id = m.id
WHERE a.id = sqlc.arg(id)::uuid;

-- name: PersonIDByTeacherID :one
-- The account belonging to a teacher, if there is one.
--
-- The canonicalisation lookup: assigning a teacher who holds an account writes the account, so
-- that the same colleague does not sit in this table under two identities and "my assignments"
-- does not find half of them. The address is the link, the same one Teacher.isUser is answered
-- from — citext on both sides, and never a stored column, because a stored one is only as fresh
-- as the last projection.
SELECT person.id
FROM teacher t
JOIN person ON person.mail = t.mail
WHERE t.id = sqlc.arg(teacher_id)::uuid;

-- name: AssignablePersonExists :one
-- Whether this account may be given teaching.
--
-- active is part of the question and not a detail: person.active is how somebody is removed from
-- this system, so an inactive row must not become the answer to "who holds this next semester".
-- It is asked on the way in only — an assignment already on the books survives its holder being
-- deactivated, which is what the RESTRICT on this column is for.
--
-- A service account is never assignable (and a trigger refuses the row besides): answering "no
-- such account" here keeps the refusal the ordinary one instead of a database error.
SELECT EXISTS (SELECT 1 FROM person WHERE id = sqlc.arg(id)::uuid AND active AND NOT service_account);

-- name: AssignableTeacherExists :one
-- Whether this catalogue entry may be given teaching.
--
-- retired_at rather than active. The two mean different things: active is the examination
-- office's own flag and is routinely stale, retired_at is this system noticing that the source
-- stopped mentioning somebody. The faculty knows better than the flag who is teaching next
-- semester, and refusing on it would refuse exactly the lecturers on contract this column pair
-- exists to make assignable.
SELECT EXISTS (SELECT 1 FROM teacher WHERE id = sqlc.arg(id)::uuid AND retired_at IS NULL);
