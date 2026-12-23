-- The module catalogue, projected out of the cached payloads.
--
-- The theme of this file is that the projection is a fold, not a copy. The source publishes one
-- row per module per set of regulations per catalogue slot; what planning asks about is a
-- module, a programme and whether the module is compulsory there. Every statement below turns
-- the first into the second, and every one of them is written so that running it twice changes
-- nothing.
--
-- Two rules hold throughout. Nothing here joins a domain row to the cache at request time — the
-- zpa_*_ref columns are matched once, in these statements, and never again. And nothing here
-- writes a module's `responsible` field into a domain table: it is a colleague's mail address,
-- and this repository is public.

-- name: ProjectProgrammes :execrows
-- Every programme the source knows, from either direction.
--
-- Two directions, because the source disagrees with itself about which programmes exist. Nineteen
-- appear in the regulations endpoint; nineteen are named as the home of a module; and they are
-- not the same nineteen. One programme has regulations and not a single module, another has six
-- modules and no regulations at all. Deriving the list from either side alone loses the other's
-- odd one out — and losing the second costs four active modules, because a module's home
-- programme is mandatory.
--
-- `active` is exactly "the regulations endpoint knows it". A programme nobody publishes
-- regulations for is not an error and not a normal choice either: its modules stay planable and
-- it stays out of the pickers.
--
-- `title` is written on insert only — never in the DO UPDATE. The source has no long name (its
-- `title` field carries the code again), so the column is for a human, and a projection that
-- refreshed it would overwrite what they typed on the next nightly run.
--
-- A source code is read through programme_code_for(), so that two codes the faculty treats as one
-- programme (programme_code_alias) arrive as one row: the fold is the GROUP BY, and min() ignores
-- the NULL reference a module's owner contributes.
WITH source AS (
    SELECT programme_code_for(programme) AS code, programme_id AS ref
    FROM zpa_spo_v
    WHERE present AND programme IS NOT NULL

    UNION ALL

    SELECT programme_code_for(home_programme) AS code, NULL::bigint AS ref
    FROM zpa_module_v
    WHERE present AND home_programme IS NOT NULL
), known AS (
    SELECT code, min(ref) AS ref
    FROM source
    GROUP BY code
)
INSERT INTO programme (code, active, zpa_programme_ref)
SELECT code, ref IS NOT NULL, ref
FROM known
-- Defence rather than expectation: every real code is two to four upper-case letters. Without
-- the filter, one malformed code would abort the whole projection and take every other
-- programme's modules with it. What is filtered out is counted by MalformedProgrammeCodes below;
-- a source code that does not fit ("DC-M") is made to fit by an alias, not by loosening this.
WHERE code ~ '^[A-Z][A-Z0-9.]{0,9}$'
ON CONFLICT (code) DO UPDATE
SET active            = EXCLUDED.active,
    -- COALESCE rather than assignment: a programme first seen through a module's owner has no
    -- reference, and a later run that learns its regulations should fill the gap without a
    -- run in the other order erasing it.
    zpa_programme_ref = COALESCE(EXCLUDED.zpa_programme_ref, programme.zpa_programme_ref),
    updated_at        = now();

-- name: MalformedProgrammeCodes :many
-- The codes ProjectProgrammes had to leave out, so the report can name them. Named as the source
-- writes them; one with an alias is judged by the code it maps to, and is no finding.
SELECT DISTINCT code FROM (
    SELECT programme AS code FROM zpa_spo_v WHERE present AND programme IS NOT NULL
    UNION
    SELECT home_programme AS code FROM zpa_module_v WHERE present AND home_programme IS NOT NULL
) c
WHERE programme_code_for(code) !~ '^[A-Z][A-Z0-9.]{0,9}$'
ORDER BY code;

-- name: ProjectSpos :execrows
-- One row per version of one programme's regulations.
--
-- Only the ones the endpoint returns. The 12 the association rows reference and the endpoint
-- does not are deliberately not synthesised from the copy embedded in those rows: that copy has
-- a version and a date but no programme, and a set of regulations belonging to no programme is
-- the same pathology as a module whose owner is the string "None", one level up.
--
-- DISTINCT ON because of the aliases: two source programmes folded into one may each publish the
-- same version, and one INSERT cannot upsert the same row twice — that would abort the projection
-- for every programme. The newer source object wins, and the associations of the other are not
-- projected. Not expected in practice (a renamed programme's new regulations are a new version);
-- a test pins that the projection survives it.
INSERT INTO spo (programme_id, version, valid_from, primuss_id, zpa_spo_ref)
SELECT DISTINCT ON (p.id, s.version) p.id, s.version, s.valid_from, s.primuss_id, s.spo_id
FROM zpa_spo_v s
JOIN programme p ON p.code = programme_code_for(s.programme)
WHERE s.present AND s.version IS NOT NULL
ORDER BY p.id, s.version, s.spo_id DESC
ON CONFLICT (programme_id, version) DO UPDATE
SET valid_from  = EXCLUDED.valid_from,
    primuss_id  = EXCLUDED.primuss_id,
    zpa_spo_ref = EXCLUDED.zpa_spo_ref,
    updated_at  = now();

-- name: ProjectModules :execrows
-- The catalogue itself.
--
-- The two vocabularies arrive as German prose and are translated through a mapping passed in
-- from internal/domain, rather than through a CASE expression written here. The mapping already
-- has three homes that cannot import one another; a fourth inside a query would be the one
-- nobody updates, in the place where being wrong is silent.
--
-- An unrecognised phrase becomes the safe value and is counted by UnmappedVocabulary below. It
-- must never be only the safe value: UNKNOWN is what the term filter treats as "show it
-- anyway", so a phrase that quietly fell to it would hide nothing and explain nothing.
--
-- Modules whose home programme is absent are dropped by the inner join, which is the whole
-- mechanism — the column is NOT NULL by decision, and zpa_text() has already turned the
-- source's "None" into a real NULL. WithoutHomeProgramme below counts what fell out.
WITH frequency_map AS (
    SELECT p.phrase, v.value
    FROM unnest(sqlc.arg(frequency_phrases)::text[]) WITH ORDINALITY AS p (phrase, n)
    JOIN unnest(sqlc.arg(frequency_values)::text[]) WITH ORDINALITY AS v (value, n) ON v.n = p.n
), course_type_map AS (
    SELECT p.phrase, v.value
    FROM unnest(sqlc.arg(course_type_phrases)::text[]) WITH ORDINALITY AS p (phrase, n)
    JOIN unnest(sqlc.arg(course_type_values)::text[]) WITH ORDINALITY AS v (value, n) ON v.n = p.n
), language_map AS (
    SELECT p.phrase, v.value
    FROM unnest(sqlc.arg(language_phrases)::text[]) WITH ORDINALITY AS p (phrase, n)
    JOIN unnest(sqlc.arg(language_values)::text[]) WITH ORDINALITY AS v (value, n) ON v.n = p.n
)
INSERT INTO module (home_programme_id, name, course_type, course_type_source,
                    frequency, frequency_source, teaching_language, teaching_language_source,
                    other_language, other_language_source,
                    contact_hours_per_week, credits, active, official, retired_at, zpa_module_ref)
SELECT p.id,
       COALESCE(m.name, ''),
       COALESCE(ct.value, 'DEPENDS_ON_SUBJECT'),
       COALESCE(m.course_type, ''),
       COALESCE(fr.value, 'UNKNOWN'),
       COALESCE(m.frequency, ''),
       lm.value,
       COALESCE(m.default_language, ''),
       om.value,
       COALESCE(m.languages, ''),
       m.sws,
       m.credits,
       COALESCE(m.active, true),
       COALESCE(m.official, true),
       CASE WHEN NOT m.present THEN now() END,
       m.module_id
FROM zpa_module_v m
JOIN programme p ON p.code = programme_code_for(m.home_programme)
LEFT JOIN frequency_map fr ON fr.phrase = m.frequency
LEFT JOIN course_type_map ct ON ct.phrase = m.course_type
-- The language phrase is compared case-folded and trimmed, unlike the two above: it is a code
-- ("DE") or a word ("Deutsch") rather than a sentence, and its spelling is not something the
-- source has ever been seen to keep consistent.
LEFT JOIN language_map lm ON lm.phrase = lower(btrim(m.default_language))
-- The other language a module may be taught in, under the same mapping: despite its name the
-- source's languages field holds one code, never the default and never a list (measured
-- 2026-10-29; migration 20261029100000). A list would not map and would be reported.
LEFT JOIN language_map om ON om.phrase = lower(btrim(m.languages))
ON CONFLICT (zpa_module_ref) DO UPDATE
SET home_programme_id      = EXCLUDED.home_programme_id,
    name                   = EXCLUDED.name,
    course_type            = EXCLUDED.course_type,
    course_type_source     = EXCLUDED.course_type_source,
    frequency              = EXCLUDED.frequency,
    frequency_source       = EXCLUDED.frequency_source,
    teaching_language      = EXCLUDED.teaching_language,
    teaching_language_source = EXCLUDED.teaching_language_source,
    other_language         = EXCLUDED.other_language,
    other_language_source  = EXCLUDED.other_language_source,
    contact_hours_per_week = EXCLUDED.contact_hours_per_week,
    credits                = EXCLUDED.credits,
    active                 = EXCLUDED.active,
    official               = EXCLUDED.official,
    -- Set when the source stops mentioning it, cleared when it comes back. Never a DELETE: a
    -- module is what an instance, and eventually a wish, points at.
    retired_at             = EXCLUDED.retired_at,
    updated_at             = now();

-- name: ModulesImportedInThisTransaction :many
-- The imported modules ProjectModules just inserted, as "<programme code> · <name>".
--
-- Read by created_at = now(): both are the transaction's start time, so inside the projection's
-- transaction this is exactly the rows its INSERT created and none that an ON CONFLICT updated.
-- Only meaningful in that transaction — anywhere else it is an arbitrary instant.
SELECT (p.code || ' · ' || m.name)::text AS label
FROM module m
JOIN programme p ON p.id = m.home_programme_id
WHERE m.zpa_module_ref IS NOT NULL
  AND m.created_at = now()
ORDER BY p.code, m.name;

-- name: AdoptLocalTeachers :many
-- A teacher entered by hand whom the source now lists: the same address is the same human.
--
-- Runs before ProjectTeachers. Writing the reference into the existing row and switching its
-- source in one statement (teacher_source_matches_ref holds both together) makes the upsert below
-- find it by reference, so it overwrites the names and flags with the examination office's and
-- keeps the id — the assignments and competences made in the meantime stay where they are.
-- Without this the upsert would insert a second row with the same address and fail on its
-- unique index, and the whole night's projection with it.
--
-- Only where no row holds the reference yet. A teacher the ZPA already lists who changes their
-- address to a local row's is two rows for one human, and merging those would mean moving
-- assignments — a decision for a person, not for a nightly job.
UPDATE teacher l
SET zpa_teacher_ref = v.teacher_id,
    source          = 'ZPA',
    updated_at      = now()
FROM zpa_teacher_v v
WHERE l.source = 'LOCAL'
  AND v.mail IS NOT NULL
  AND l.mail = v.mail::citext
  AND NOT EXISTS (SELECT 1 FROM teacher z WHERE z.zpa_teacher_ref = v.teacher_id)
RETURNING v.teacher_id::text AS zpa_ref;

-- name: ProjectTeachers :execrows
-- The people who teach, as the examination office publishes them.
--
-- Before the modules, because a module names one. Everybody is taken, including the 49 the
-- source marks inactive: five of them are still named as responsible for a module, and a
-- filter here would leave those modules pointing at nobody for a reason nobody could see. The
-- flag is a column, and the filtering happens where somebody is looking at a list.
--
-- Note what this does NOT do: it creates no person rows and grants nothing. A teacher is
-- imported master data; who may use this installation is a decision somebody makes in the
-- people administration. Six of the 257 carry addresses the identity provider will never
-- assert, so the two sets are not the same even in principle.
INSERT INTO teacher (zpa_teacher_ref, mail, full_name, short_name,
                     is_professor, is_lecturer_on_contract, is_honorary_professor, is_staff,
                     active, faculty, last_semester, retired_at)
SELECT t.teacher_id,
       t.mail,
       COALESCE(t.full_name, ''),
       COALESCE(t.short_name, ''),
       COALESCE(t.is_professor, false),
       COALESCE(t.is_lecturer_on_contract, false),
       COALESCE(t.is_honorary_professor, false),
       COALESCE(t.is_staff, false),
       COALESCE(t.active, true),
       t.faculty,
       t.last_semester,
       CASE WHEN NOT t.present THEN now() END
FROM zpa_teacher_v t
ON CONFLICT (zpa_teacher_ref) DO UPDATE
SET mail                    = EXCLUDED.mail,
    full_name               = EXCLUDED.full_name,
    short_name              = EXCLUDED.short_name,
    is_professor            = EXCLUDED.is_professor,
    is_lecturer_on_contract = EXCLUDED.is_lecturer_on_contract,
    is_honorary_professor   = EXCLUDED.is_honorary_professor,
    is_staff                = EXCLUDED.is_staff,
    -- A row folded into another one stays out of the lists, whatever the source still says
    -- about the account that disappeared (see TeacherMergesFromSource).
    active                  = EXCLUDED.active AND teacher.merged_into_id IS NULL,
    faculty                 = EXCLUDED.faculty,
    last_semester           = EXCLUDED.last_semester,
    retired_at              = EXCLUDED.retired_at,
    updated_at              = now();

-- name: TeacherMergesFromSource :many
-- The folds the source reports: a present teacher whose payload names, in merged_ids, the ids of
-- accounts the ZPA merged into it.
--
-- Only where both sides have a row here, the old one is not folded yet, and the old account is
-- gone from the source — an id the source still lists is not one it merged away, whatever a
-- stray merged_ids says. merged_ids is read as an array of numbers or of numeric strings; anything
-- else in it is ignored rather than allowed to fail the night. Ordered, so that a run is
-- repeatable; chains (A into B, B into C, in one night) are resolved by the caller.
SELECT o.zpa_id::bigint AS into_ref,
       old.zpa_teacher_ref::bigint AS from_ref,
       old.id AS from_id,
       surviving.id AS into_id
FROM zpa_object o
CROSS JOIN LATERAL jsonb_array_elements_text(
    CASE WHEN jsonb_typeof(o.payload -> 'merged_ids') = 'array'
         THEN o.payload -> 'merged_ids' ELSE '[]'::jsonb END) AS m(ref)
JOIN teacher surviving ON surviving.zpa_teacher_ref = o.zpa_id
JOIN teacher old ON btrim(m.ref) ~ '^[0-9]{1,18}$'
                AND old.zpa_teacher_ref = btrim(m.ref)::bigint
WHERE o.kind = 'TEACHER'
  AND o.gone_at IS NULL
  AND old.id <> surviving.id
  AND old.merged_into_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM zpa_object g
                  WHERE g.kind = 'TEACHER' AND g.zpa_id = old.zpa_teacher_ref AND g.gone_at IS NULL)
ORDER BY old.zpa_teacher_ref, o.zpa_id;

-- name: TeacherMergeTarget :one
-- Where a teacher ends up after following merged_into_id: itself when it is not merged.
-- Bounded, so a cycle the constraints cannot rule out ends instead of looping.
WITH RECURSIVE chain (id, merged_into_id, depth) AS (
    SELECT t.id, t.merged_into_id, 0 FROM teacher t WHERE t.id = $1
    UNION ALL
    SELECT t.id, t.merged_into_id, c.depth + 1
    FROM teacher t JOIN chain c ON t.id = c.merged_into_id
    WHERE c.depth < 32
)
SELECT chain.id FROM chain WHERE chain.merged_into_id IS NULL LIMIT 1;

-- name: MoveTeacherAssignments :execrows
-- Every assignment of the folded row to the surviving one. instance_part_id is unique, so this
-- can never collide.
UPDATE assignment
SET teacher_id = sqlc.arg(into_id)::uuid,
    updated_at = now()
WHERE teacher_id = sqlc.arg(from_id)::uuid;

-- name: FoldTeacherCompetences :execrows
-- Where both rows hold a competence for the same module, the surviving row keeps one: CAN_TEACH if
-- either said so, and both notes when they differ (bounded like every note).
UPDATE competence keep
SET level = CASE WHEN 'CAN_TEACH' IN (keep.level, gone.level) THEN 'CAN_TEACH' ELSE keep.level END,
    note = left(CASE
                    WHEN gone.note = '' OR gone.note = keep.note THEN keep.note
                    WHEN keep.note = '' THEN gone.note
                    ELSE keep.note || ' · ' || gone.note
                END, 500),
    updated_at = now()
FROM competence gone
WHERE keep.teacher_id = sqlc.arg(into_id)::uuid
  AND gone.teacher_id = sqlc.arg(from_id)::uuid
  AND gone.module_id = keep.module_id;

-- name: DropFoldedTeacherCompetences :execrows
-- The folded row's competences that FoldTeacherCompetences took into the surviving row's.
DELETE FROM competence gone
WHERE gone.teacher_id = sqlc.arg(from_id)::uuid
  AND EXISTS (SELECT 1 FROM competence keep
              WHERE keep.teacher_id = sqlc.arg(into_id)::uuid AND keep.module_id = gone.module_id);

-- name: MoveTeacherCompetences :execrows
-- The rest of the folded row's competences, moved as they are.
UPDATE competence
SET teacher_id = sqlc.arg(into_id)::uuid,
    updated_at = now()
WHERE teacher_id = sqlc.arg(from_id)::uuid;

-- name: MarkTeacherMerged :execrows
-- The folded row: inactive, pointing at the surviving one. Who brought the person into Tallox by
-- hand stays known on the surviving row when it has nobody of its own — the ZPA asks that person
-- about the lecturer on contract, as after an adoption. The module responsibility moves along
-- here too, though LinkModuleResponsibles re-derives it from the address later in the same run.
WITH folded AS (
    UPDATE teacher old
    SET active         = false,
        merged_into_id = sqlc.arg(into_id)::uuid,
        merged_at      = now(),
        updated_at     = now()
    WHERE old.id = sqlc.arg(from_id)::uuid
      AND old.merged_into_id IS NULL
    RETURNING old.created_by
), creator AS (
    UPDATE teacher surviving
    SET created_by = folded.created_by,
        updated_at = now()
    FROM folded
    WHERE surviving.id = sqlc.arg(into_id)::uuid
      AND surviving.created_by IS NULL
      AND folded.created_by IS NOT NULL
    RETURNING surviving.id
), responsibility AS (
    UPDATE module
    SET responsible_teacher_id = sqlc.arg(into_id)::uuid,
        updated_at             = now()
    WHERE responsible_teacher_id = sqlc.arg(from_id)::uuid
      AND EXISTS (SELECT 1 FROM folded)
    RETURNING module.id
)
SELECT 1 FROM folded;

-- name: LinkModuleResponsibles :execrows
-- Connect each module to the person the source names as responsible for it.
--
-- Runs after both, because it needs both. Matched on the address, lower-cased on the teacher
-- side by the view and here on the module side — the source writes it as somebody typed it.
--
-- The 16 that do not resolve are set to NULL rather than left as they were: a module whose
-- responsible person the source has changed to somebody unknown must not keep pointing at the
-- previous one. What they were is reported, not stored — a mail address belongs in the table
-- about people.
UPDATE module m
SET responsible_teacher_id = t.id,
    updated_at             = now()
FROM zpa_module_v z
LEFT JOIN teacher t ON t.mail = lower(btrim(z.responsible))::citext
WHERE m.zpa_module_ref = z.module_id
  AND m.responsible_teacher_id IS DISTINCT FROM t.id;

-- name: ProjectModuleOfferings :execrows
-- Where each module counts, folded to one row per module per set of regulations.
--
-- The fold is the point. A module sits in up to four catalogue slots of one version — the
-- ordinary catalogue and the specialisations — and the slots differ in the module code and
-- sometimes in the earliest semester. Measured over the whole catalogue they never differ in
-- compulsory-or-elective, which is what makes this grain safe and one grain coarser unsafe.
--
-- bool_and rather than bool_or, so that if the assumption ever breaks the result is the weaker
-- claim rather than the stronger one. DutyConflicts below reports it either way.
WITH folded AS (
    SELECT m.module_id,
           m.spo_id,
           bool_and(b.is_duty) AS is_duty,
           -- DISTINCT and NULL-free: a fifth of the source rows carry no code, and the ones
           -- that do repeat it across versions.
           array_remove(array_agg(DISTINCT m.module_code), NULL) AS module_codes,
           array_remove(array_agg(DISTINCT b.focus_short), NULL) AS focuses,
           -- The slots' names, folded the same way: "WPF Anwendungen des maschinellen Lernens"
           -- is what a programme lead groups electives by. Ordered, so a re-run that changes
           -- nothing writes the same array.
           array_remove(array_agg(DISTINCT b.name ORDER BY b.name), NULL) AS baskets,
           min(m.min_programme_semester) AS min_programme_semester,
           count(*)::integer AS source_rows
    FROM zpa_msba_v m
    JOIN zpa_basket_v b ON b.basket_id = m.basket_id
    WHERE m.present AND m.module_id IS NOT NULL AND m.spo_id IS NOT NULL
    GROUP BY m.module_id, m.spo_id
)
INSERT INTO module_offering (module_id, spo_id, is_duty, module_codes, focuses, baskets,
                             min_programme_semester, source_rows)
SELECT mo.id, s.id, f.is_duty, f.module_codes, f.focuses, f.baskets, f.min_programme_semester,
       f.source_rows
FROM folded f
-- Both joins are inner, and each one drops a documented case: an association whose module was
-- skipped for having no home programme, and an association pointing at regulations the source
-- no longer returns. The second is 665 real rows and is reported by
-- AssociationsWithUnknownRegulations.
JOIN module mo ON mo.zpa_module_ref = f.module_id
JOIN spo s ON s.zpa_spo_ref = f.spo_id
ON CONFLICT (module_id, spo_id) DO UPDATE
SET is_duty                = EXCLUDED.is_duty,
    module_codes           = EXCLUDED.module_codes,
    focuses                = EXCLUDED.focuses,
    baskets                = EXCLUDED.baskets,
    min_programme_semester = EXCLUDED.min_programme_semester,
    source_rows            = EXCLUDED.source_rows,
    updated_at             = now();

-- name: DeleteStaleModuleOfferings :execrows
-- Offerings the source no longer supports.
--
-- The only catalogue table anything is deleted from, and it is safe for one reason that is
-- asserted by a test rather than assumed: nothing references an offering. A module keeps its
-- row and gains retired_at; a programme keeps its row and loses `active`; an offering is a
-- claim about somebody else's regulations, and when they stop making it the claim goes.
DELETE FROM module_offering o
WHERE NOT EXISTS (
    SELECT 1
    FROM zpa_msba_v m
    JOIN module mo ON mo.zpa_module_ref = m.module_id
    JOIN spo s ON s.zpa_spo_ref = m.spo_id
    WHERE m.present AND mo.id = o.module_id AND s.id = o.spo_id
);

-- The report
-- ----------
--
-- Nine things the projection decides about untidy input, each counted with a handful of
-- examples. Counts and samples rather than a row per object: the useful sentence is "665
-- associations across 12 sets of regulations", and whoever wants to chase one needs a few
-- identifiers, not all of them.
--
-- Every one of these runs inside the same transaction as the statements above, against the same
-- snapshot — so the report describes the projection that happened rather than the cache as it
-- looked a moment later.

-- name: CountModulesWithoutHomeProgramme :one
-- Skipped entirely. The source writes the string "None" and zpa_text() has already turned it
-- into a NULL, which is the difference between "absent" and "a programme called None".
SELECT count(*)::integer AS count,
       (array_agg(module_id::text ORDER BY module_id))[1:20]::text[] AS sample
FROM zpa_module_v
WHERE present AND home_programme IS NULL;

-- name: CountProgrammesWithoutRegulations :one
-- Projected and marked inactive. Their modules stay planable, which is the point: the real one
-- has six modules behind it and four of them are still active.
SELECT count(*)::integer AS count,
       (array_agg(code ORDER BY code))[1:20]::text[] AS sample
FROM programme
WHERE NOT active;

-- name: CountModulesWithoutName :one
-- Projected with an empty name, because the alternative is worse.
--
-- The name is the module object's own `module` field, else borrowed from an association row, so
-- a module that has neither has none anywhere. Skipping them would
-- mean a programme lead searching for a module they are responsible for and not finding it.
--
-- Restricted to the rows the projection wrote. A module the faculty entered itself is not a
-- finding of an import that has never heard of it — and a nameless one is impossible there
-- anyway, since somebody typed the name. Without the predicate every local row with an empty
-- sample would turn up in the nightly report.
SELECT count(*)::integer AS count,
       (array_agg(zpa_module_ref::text ORDER BY zpa_module_ref))[1:20]::text[] AS sample
FROM module
WHERE name = '' AND retired_at IS NULL AND zpa_module_ref IS NOT NULL;

-- name: CountInactiveModules :one
-- Projected with the flag, never hidden. "What did this programme offer in 2024" is a question
-- worth being able to answer.
--
-- Same restriction as above, and here it bites: deactivating a local course is how one is
-- retired, so without the predicate every retired placeholder would appear as a finding of the
-- next night's import.
SELECT count(*)::integer AS count,
       (array_agg(zpa_module_ref::text ORDER BY zpa_module_ref))[1:20]::text[] AS sample
FROM module
WHERE NOT active AND zpa_module_ref IS NOT NULL;

-- name: CountAssociationsWithUnknownRegulations :one
-- Not projected, and the largest of the nine: 665 real rows over 12 sets of regulations the
-- endpoint stopped returning — the historical ones and a placeholder dated 2099.
--
-- Grouped by regulations in the sample rather than by association, because the useful thing to
-- see is which twelve, not which six hundred.
SELECT count(*)::integer AS count,
       (SELECT array_agg(spo_id::text ORDER BY spo_id)
          FROM (SELECT DISTINCT s.spo_id
                  FROM zpa_msba_v s
                 WHERE s.present AND s.spo_id IS NOT NULL
                   AND NOT EXISTS (
                       SELECT 1 FROM zpa_spo_v v WHERE v.present AND v.spo_id = s.spo_id)
               ) unknown
       )::text[] AS sample
FROM zpa_msba_v m
WHERE m.present AND m.spo_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM zpa_spo_v v WHERE v.present AND v.spo_id = m.spo_id);

-- name: CountUnmappedFrequencies :one
-- Became UNKNOWN. An empty phrase is not counted: absent is a state the source is entitled to
-- be in, and eleven modules are in it — burying the genuinely new phrases under them would
-- defeat the purpose of the line.
SELECT count(*)::integer AS count,
       (array_agg(DISTINCT frequency_source))[1:20]::text[] AS sample
FROM module
WHERE frequency = 'UNKNOWN' AND frequency_source <> '';

-- name: CountUnmappedCourseTypes :one
-- Became DEPENDS_ON_SUBJECT. Same reasoning, and the same exclusion of the empty phrase —
-- except that the source really does write "je nach Fach", which maps to the same value and is
-- therefore excluded here too, or 23 modules would be reported as a problem every night.
SELECT count(*)::integer AS count,
       (array_agg(DISTINCT course_type_source))[1:20]::text[] AS sample
FROM module
WHERE course_type = 'DEPENDS_ON_SUBJECT'
  AND course_type_source <> ''
  AND course_type_source <> sqlc.arg(depends_on_subject_phrase)::text;

-- name: CountUnmappedLanguages :one
-- Became "no language stated". Same exclusion of the empty phrase as the two above. Both the
-- default and the other language, in one note: the mapping is the same, so is the repair, and a
-- module is counted once however many of its two phrases failed.
SELECT count(DISTINCT m.id)::integer AS count,
       (array_agg(DISTINCT l.phrase))[1:20]::text[] AS sample
FROM module m
CROSS JOIN LATERAL (VALUES (m.teaching_language, m.teaching_language_source),
                           (m.other_language, m.other_language_source)) AS l (value, phrase)
WHERE l.value IS NULL AND btrim(l.phrase) <> '';

-- name: CountMinSemesterConflicts :one
-- Folded with min(). Two real pairs are in this state, and both are a module sitting in an
-- ordinary catalogue slot and a specialisation of the same version that disagree about the
-- earliest semester a student may take it.
-- The count is of pairs and the sample is of modules, deliberately: one module can be in this
-- state in two versions of the regulations at once, and printing its identifier twice would
-- read as two different modules.
WITH conflicting AS (
    SELECT m.module_id
    FROM zpa_msba_v m
    WHERE m.present AND m.module_id IS NOT NULL AND m.spo_id IS NOT NULL
    GROUP BY m.module_id, m.spo_id
    HAVING count(DISTINCT m.min_programme_semester) > 1
)
SELECT count(*)::integer AS count,
       (SELECT array_agg(module_id::text ORDER BY module_id)
          FROM (SELECT DISTINCT module_id FROM conflicting ORDER BY module_id LIMIT 20) named
       )::text[] AS sample
FROM conflicting;

-- name: CountModulesWithUnknownResponsible :one
-- The source names somebody the teacher list does not contain.
--
-- Sixteen of 506 today: seven placeholders ("N.N", "ex_prof_003") and nine addresses. The
-- sample carries the module identifiers rather than the addresses — the whole reason these are
-- not stored is that a mail address belongs in the table about people, and a report is not an
-- exception to that.
SELECT count(*)::integer AS count,
       (array_agg(module_id::text ORDER BY module_id))[1:20]::text[] AS sample
FROM zpa_module_v z
WHERE z.present
  AND z.responsible IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM teacher t WHERE t.mail = lower(btrim(z.responsible))::citext
  );

-- name: CountTeachersWithoutMail :one
-- A teacher the source gives no address for. Three of 257, and they can never be connected to a
-- person in this installation — worth seeing, not worth refusing.
SELECT count(*)::integer AS count,
       (array_agg(zpa_teacher_ref::text ORDER BY zpa_teacher_ref))[1:20]::text[] AS sample
FROM teacher
WHERE mail IS NULL AND retired_at IS NULL;

-- name: CountDutyConflicts :one
-- Must be zero, and is the one line here that is an alarm rather than a note.
--
-- The grain of module_offering rests on compulsory-or-elective being determined by (module,
-- regulations) — measured at 0 conflicts over 2386 pairs. If the source ever contradicts that,
-- the fold silently picks one answer, and this is what says so.
WITH conflicting AS (
    SELECT m.module_id
    FROM zpa_msba_v m
    JOIN zpa_basket_v b ON b.basket_id = m.basket_id
    WHERE m.present AND m.module_id IS NOT NULL AND m.spo_id IS NOT NULL
    GROUP BY m.module_id, m.spo_id
    HAVING count(DISTINCT b.is_duty) > 1
)
SELECT count(*)::integer AS count,
       (SELECT array_agg(module_id::text ORDER BY module_id)
          FROM (SELECT DISTINCT module_id FROM conflicting ORDER BY module_id LIMIT 20) named
       )::text[] AS sample
FROM conflicting;

-- The projection's own bookkeeping
-- --------------------------------

-- name: StartCatalogueProjection :one
-- Written before the first statement, like the sync run it mirrors: a projection that crashed
-- leaves a row somebody can see rather than no row at all.
INSERT INTO zpa_catalogue_projection (run_id)
VALUES (sqlc.narg(run_id))
RETURNING id, run_id, started_at, finished_at, status, programmes_written, teachers_written,
          modules_written, offerings_written, offerings_removed, error, modules_added, added_modules;

-- name: FinishCatalogueProjection :one
UPDATE zpa_catalogue_projection
SET status             = sqlc.arg(status),
    finished_at        = now(),
    programmes_written = sqlc.arg(programmes_written),
    teachers_written   = sqlc.arg(teachers_written),
    modules_written    = sqlc.arg(modules_written),
    offerings_written  = sqlc.arg(offerings_written),
    offerings_removed  = sqlc.arg(offerings_removed),
    modules_added      = sqlc.arg(modules_added),
    added_modules      = sqlc.arg(added_modules)::text[],
    error              = sqlc.narg(error)
WHERE id = sqlc.arg(id)
RETURNING id, run_id, started_at, finished_at, status, programmes_written, teachers_written,
          modules_written, offerings_written, offerings_removed, error, modules_added, added_modules;

-- name: FailAbandonedCatalogueProjections :many
-- The projection's counterpart of FailAbandonedZPASyncRuns, called beside it at startup. A
-- projection takes a fraction of a second, so one still RUNNING after the cutoff belongs to a
-- process that is gone.
UPDATE zpa_catalogue_projection
SET status      = 'FAILED',
    finished_at = now(),
    error       = 'der Prozess wurde beendet, bevor die Projektion fertig war'
WHERE status = 'RUNNING'
  AND started_at < sqlc.arg(older_than)::timestamptz
RETURNING id;

-- name: RecordCatalogueProjectionNote :exec
-- Only ever called with a positive count — a note saying "nothing happened" is noise in a
-- report whose whole value is that every line means something.
INSERT INTO zpa_catalogue_projection_note (projection_id, code, count, sample)
VALUES ($1, $2, $3, $4)
ON CONFLICT (projection_id, code) DO UPDATE
SET count = EXCLUDED.count, sample = EXCLUDED.sample;

-- name: LatestCatalogueProjections :many
SELECT id, run_id, started_at, finished_at, status, programmes_written, teachers_written,
       modules_written, offerings_written, offerings_removed, error, modules_added, added_modules
FROM zpa_catalogue_projection
ORDER BY started_at DESC
LIMIT $1;

-- name: CatalogueProjectionOfRun :one
-- The projection an import run triggered. At most one today; the newest, should that change.
SELECT id, run_id, started_at, finished_at, status, programmes_written, teachers_written,
       modules_written, offerings_written, offerings_removed, error, modules_added, added_modules
FROM zpa_catalogue_projection
WHERE run_id = $1
ORDER BY started_at DESC
LIMIT 1;

-- name: CatalogueProjectionNotes :many
SELECT code, count, sample
FROM zpa_catalogue_projection_note
WHERE projection_id = $1
ORDER BY code;
