-- Big courses: the faculty council's rule that whoever teaches a lot over a study year also holds
-- big compulsory or basket courses, as an overview per professor (domain.BigCourseOverview).
--
-- A SUM OVER ASSIGNMENTS, AND THEREFORE FILTERED
--
-- assignment.sql has no COUNT and no SUM, because before publication a sum over assignments the
-- caller may not read one by one is the same leak as the rows. This file sums them per person,
-- and it may because every read carries the person filter of policy.BigCourseVisibility: the
-- dean's office and the leads (subject group or programme, with a scope, with full reach) read
-- every professor's figures, everybody else only their own. That is wider than the assigned load
-- (assigned_load.sql, no programme leads before publication) on purpose: the faculty council's
-- rule is a duty of the whole faculty, and the leads who plan against it were decided to see it
-- while they plan.
--
-- store.TestEveryBigCourseQueryIsFiltered reads this file and insists on the filter:
--
--     @scope = 'all'   no restriction
--     @scope = 'own'   the caller's own row, by account
--     anything else    nothing at all
--
-- WHO IS A PROFESSOR
--
-- What the examination office says: is_professor, and neither an honorary professorship nor a
-- contract — decided with the faculty, honorary professors and lecturers on contract are not
-- bound by the rule. Listed when they are colleagues here (an active account holding LECTURER or
-- a member of a subject group, the roster of desired_hours.sql) or when they hold anything in the
-- study year, which is how a professor without an account appears.
--
-- And only professors of this faculty (@faculty, domain.OwnFaculty), because the council's rule
-- binds its own: a professor of another faculty who holds a course here is not listed, and not
-- counted. About half the records name no faculty at all; such a professor stays when they are a
-- colleague here (the account test above) and drops out otherwise — decided with the faculty on
-- 2026-11-28.
--
-- ONE SEMESTER OR TWO
--
-- @winter and @summer are the semesters read. The overview of a single term passes the other one
-- as '', which no semester code matches.
--
-- WHAT IS COUNTED
--
-- The hours of the parts somebody holds: an account (a.person_id), connected to its teacher
-- record by address, or a teacher without one (a.teacher_id). A part another faculty teaches
-- cannot be held. A lecture serving both cohorts is one part, so every hour counts once.

-- name: BigCourseRoster :many
-- The professors of a study year, with their subject groups. Zero hours is a row: "not applicable"
-- is an answer the overview gives, and leaving those out would hide who was looked at.
SELECT t.id AS teacher_id,
       per.id AS person_id,
       COALESCE(per.name, t.full_name)::text AS name,
       COALESCE(t.mail::text, '')::text AS mail,
       t.short_name::text AS sort_name,
       COALESCE((SELECT array_agg(g.id ORDER BY g.code)
                   FROM person_subject_group m JOIN subject_group g ON g.id = m.subject_group_id
                  WHERE m.person_id = per.id), '{}')::uuid[] AS group_ids,
       COALESCE((SELECT array_agg(g.code ORDER BY g.code)
                   FROM person_subject_group m JOIN subject_group g ON g.id = m.subject_group_id
                  WHERE m.person_id = per.id), '{}')::text[] AS group_codes,
       COALESCE((SELECT array_agg(g.name ORDER BY g.code)
                   FROM person_subject_group m JOIN subject_group g ON g.id = m.subject_group_id
                  WHERE m.person_id = per.id), '{}')::text[] AS group_names,
       COALESCE((SELECT array_agg(g.active ORDER BY g.code)
                   FROM person_subject_group m JOIN subject_group g ON g.id = m.subject_group_id
                  WHERE m.person_id = per.id), '{}')::bool[] AS group_active
FROM teacher t
LEFT JOIN person per ON per.mail = t.mail AND per.active
CROSS JOIN LATERAL (
    SELECT per.id IS NOT NULL
           AND (EXISTS (SELECT 1 FROM person_role r
                         WHERE r.person_id = per.id AND r.role = 'LECTURER'
                           AND (r.expires_at IS NULL OR r.expires_at > now()))
                OR EXISTS (SELECT 1 FROM person_subject_group m WHERE m.person_id = per.id))
           AS colleague
) c
WHERE t.is_professor
  AND NOT t.is_honorary_professor
  AND NOT t.is_lecturer_on_contract
  AND (COALESCE(t.faculty, '') = sqlc.arg(faculty)::text
       OR (COALESCE(t.faculty, '') = '' AND c.colleague))
  AND (
      c.colleague
      OR EXISTS (
          SELECT 1
          FROM assignment a
          JOIN instance_part p ON p.id = a.instance_part_id
          JOIN course_instance ci ON ci.id = p.course_instance_id
          JOIN semester sem ON sem.id = ci.semester_id
          WHERE sem.code IN (sqlc.arg(winter)::text, sqlc.arg(summer)::text)
            AND (a.teacher_id = t.id OR (per.id IS NOT NULL AND a.person_id = per.id)))
  )
  AND (
      sqlc.arg('scope')::text = 'all'
      OR (sqlc.arg('scope')::text = 'own'
          AND per.id = sqlc.arg(owner_id)::uuid)
  )
ORDER BY COALESCE(NULLIF(t.short_name, ''), per.name, t.full_name), t.id;

-- name: BigCourseHoldings :many
-- What each professor holds in the two semesters of a study year, one row per semester, module and
-- programme across the cohorts (tracks) of that programme. The rule counts a course one level up —
-- one module in one semester across its programmes, domain.bigCourseOf — and needs this grain to
-- tell in which programmes it qualifies.
--
--   hours            the teaching hours of the person's own parts there
--   holds_lecture    the person holds a lecture part there
--   shared_lecture   that lecture is held once for every cohort (serves_sibling_tracks)
--   cohorts          how many cohorts of the module the programme plans that semester
--   eligible         a compulsory module there, or one in a basket other than the FWP electives;
--                    never an FWP placeholder, and never a seminar: neither a module the ZPA
--                    types SEMINAR nor a holding of seminar parts only. Seminars are electives
--                    like the FWP (decided with the faculty on 2026-11-28); their hours count.
--
-- Whether a course is big is decided from these in internal/domain, where the thresholds have
-- names; every holding comes back, eligible or not, because the semester's hours are their sum.
WITH held AS (
    SELECT tch.id AS teacher_id,
           COALESCE(a.person_id, tp.id) AS person_id,
           sem.code AS semester,
           ci.semester_id, ci.module_id, ci.programme_id,
           p.kind, p.serves_sibling_tracks,
           COALESCE(p.teaching_hours, 0) AS teaching_hours
    FROM assignment a
    JOIN instance_part p ON p.id = a.instance_part_id
    JOIN course_instance ci ON ci.id = p.course_instance_id
    JOIN semester sem ON sem.id = ci.semester_id
    LEFT JOIN person per ON per.id = a.person_id
    -- The teacher record: named directly, or the one an account is connected to by address.
    JOIN teacher tch ON tch.id = a.teacher_id OR (a.teacher_id IS NULL AND tch.mail = per.mail)
    -- The account a teacher-named assignment belongs to, for the own-row filter.
    LEFT JOIN person tp ON a.person_id IS NULL AND tp.mail = tch.mail AND tp.active
    WHERE sem.code IN (sqlc.arg(winter)::text, sqlc.arg(summer)::text)
      AND p.taught_by IS NULL
      AND tch.is_professor
      AND NOT tch.is_honorary_professor
      AND NOT tch.is_lecturer_on_contract
      -- The roster's faculty test, so that nobody's hours survive whom the roster leaves out.
      AND (COALESCE(tch.faculty, '') = sqlc.arg(faculty)::text
           OR (COALESCE(tch.faculty, '') = ''
               AND EXISTS (
                   SELECT 1 FROM person cp
                   WHERE cp.mail = tch.mail AND cp.active
                     AND (EXISTS (SELECT 1 FROM person_role r
                                   WHERE r.person_id = cp.id AND r.role = 'LECTURER'
                                     AND (r.expires_at IS NULL OR r.expires_at > now()))
                          OR EXISTS (SELECT 1 FROM person_subject_group m
                                      WHERE m.person_id = cp.id))))))
SELECT h.teacher_id,
       h.semester::text AS semester,
       h.module_id,
       COALESCE(m.name, '')::text AS module_name,
       prog.id AS programme_id,
       prog.code::text AS programme_code,
       prog.title::text AS programme_title,
       prog.active AS programme_active,
       prog.planning_status::text AS programme_planning_status,
       SUM(h.teaching_hours)::float8 AS hours,
       bool_or(h.kind = 'LECTURE')::bool AS holds_lecture,
       bool_or(h.kind = 'LECTURE' AND h.serves_sibling_tracks)::bool AS shared_lecture,
       (SELECT count(*) FROM course_instance x
         WHERE x.semester_id = h.semester_id
           AND x.module_id = h.module_id
           AND x.programme_id = prog.id)::int AS cohorts,
       (m.kind <> 'FWP_PLACEHOLDER'
        AND m.course_type <> 'SEMINAR'
        AND NOT bool_and(h.kind = 'SEMINAR')
        AND EXISTS (
            SELECT 1
            FROM module_offering o
            JOIN spo s ON s.id = o.spo_id
            WHERE o.module_id = h.module_id
              AND s.programme_id = prog.id
              AND (o.is_duty
                   -- A basket that is not the faculty-wide FWP electives: the word FWP on its
                   -- own in the basket's name ("FWP", "IF: FWP") marks those.
                   OR EXISTS (SELECT 1 FROM unnest(o.baskets) b
                               WHERE b !~* '(^|[^[:alnum:]])FWP([^[:alnum:]]|$)'))))::bool AS eligible
FROM held h
JOIN module m ON m.id = h.module_id
JOIN programme prog ON prog.id = h.programme_id
WHERE (
    sqlc.arg('scope')::text = 'all'
    OR (sqlc.arg('scope')::text = 'own'
        AND h.person_id = sqlc.arg(owner_id)::uuid)
)
GROUP BY h.teacher_id, h.semester, h.semester_id, h.module_id, m.name, m.kind, m.course_type,
         prog.id
ORDER BY h.teacher_id, h.semester, prog.code, m.name, h.module_id;
