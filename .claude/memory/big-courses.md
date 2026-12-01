---
name: big-courses
description: Übersicht „Große Fächer“ (FKR-Beschluss) — was groß heißt, Soll/Ist, wer alle Profs sieht, warum Studiengangsleitungen hier mehr sehen als beim eingeplanten SWS
metadata:
  type: project
---

Gebaut am 2026-11-23 (`bigCourseOverview(studyYear)`, `db/queries/big_courses.sql`,
`policy.BigCourseVisibility`, `domain.BigCourseOverview`). Regel des Fakultätsrats: ab 20 SWS im
Jahresmittel mindestens zwei große Pflicht- oder Korbfächer je Studienjahr, ab 10 SWS eines.

**Entscheidungen mit der Fakultät (Issue im Tracker):**
- SWS = Lehr-SWS aus der **Zuteilung**, nicht Deputat; Mittel aus WiSe und folgendem SoSe.
- Nur Profs laut ZPA: keine Honorarprofs, keine Lehrbeauftragten. Gelistet, wer Kollege ist
  (Konto mit LECTURER oder Fachgruppe) oder im Studienjahr etwas hält — so erscheinen Profs ohne Konto.
- Ein Fach = (Modul, Studiengang, Semester) über alle Züge. Zweimal gehalten zählt zweimal.
  **Geändert am 2026-12-01**, siehe unten: jetzt (Modul, Semester) über alle Studiengänge.
- **Groß** = Pflicht im Studiengang oder in einem Korb, der nicht FWP ist (Korbname enthält das
  Wort „FWP“ → FWP; FWP-Platzhalter nie), **und** entweder ≥ 6 SWS selbst gehalten (auch über
  beide Züge) oder ganze Kohorte (ein Zug, oder Vorlesung `serves_sibling_tracks`) und die Person
  hält die Vorlesung. Nur Praktikum zählt nie über die Kohorte.
- `provisional`, solange eines der beiden Semester vor `ASSIGNMENT` steht („vorläufig“).
- Hinweis, keine Sperre.

**Sichtbarkeit:** Dekanat sowie Fachgruppen- und Studiengangsleitungen **mit Scope** und voller
Reichweite sehen alle Profs, schon während der Planung. Bewusst weiter als [[assigned-load]]
(dort keine Studiengangsleitung vor Veröffentlichung): die Regel ist Fakultätspflicht, Olli hat
„alle“ entschieden. Ungescopte Leitung, normales Token, alle anderen: nur die eigene Zeile.
Kein `@fullReach`, weil die eigene Zeile durch jede Tür lesbar bleibt.

**Nachgeschärft am 2026-11-28 (Issue 68 im Tracker, Ollis Antworten auf den Plan):**
- **Seminare sind nicht groß**, wie FWP: weder Modul mit ZPA-`course_type = 'SEMINAR'` noch ein
  Fach, von dem die Person nur Teile der Art `SEMINAR` hält. Ihre SWS zählen weiter. Olli: Modultyp
  und Art des Teils genügen „erstmal“; Korbnamen werden nicht ausgewertet.
- **Nur FK07** (`domain.OwnFaculty`, als `@faculty` in beiden Queries): `teacher.faculty = 'FK07'`,
  oder leer **und** Kollegin/Kollege hier (Konto mit LECTURER oder Fachgruppe). Leer ohne Konto
  fällt heraus — ausdrücklich so entschieden. Auch im `held`-CTE, damit keine SWS überleben.
- **Umschalter Einzelsemester:** `bigCourseOverview(studyYear, term: WS|SS)`; die andere
  Semesterkennung wird als `''` übergeben. Gleiche Schwellen (10 → 1, 20 → 2) auf die SWS des
  Semesters, `provisional` nur aus dessen Phase. `winterPlanned`/`summerPlanned` (irgendeine
  Instanz, `SemesterHasInstances` in `semester.sql`, nicht in `big_courses.sql`, weil die
  Filter-Wache dort jede Query auf den Personenfilter prüft) — die GUI schlägt damit das
  geplante Semester vor.

**Geändert am 2026-12-01 (Issue 69 im Tracker, Ollis Freigabe):** Ein Fach = (Person, Modul,
Semester) über alle Studiengänge und Züge (Mischkohorte, eigene Züge je Studiengang). Die Query
bleibt beim Korn je Studiengang; `domain.bigCourseOf` fasst zusammen. Nur Studiengänge, in denen
es qualifiziert (Pflicht/Korb, kein Seminar-only), zählen: deren SWS werden summiert (≥ 6), und die
ganze Kohorte **eines** davon genügt — Zusammenfassen macht nie ein großes Fach klein. API:
`BigCourse.programmes` (nach Kürzel), `programme` deprecated (= erstes). WiSe und SoSe zählen
weiter getrennt. Die GUI („WD, WT“ in „Gezählte Fächer“, Hilfe-Text) folgt erst nach dem
Backend-Release, weil sie das Schema aus dem Release zieht.

Offen/zu prüfen: wie FWP-Körbe im echten ZPA heißen (lokal kein Cache). Tests: `internal/store/bigcourses_test.go`, `bootstrap/bigcourses_test.go`,
`internal/policy/bigcourses_test.go`, `internal/domain/bigcourses_test.go`.
