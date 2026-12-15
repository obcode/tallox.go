---
name: instance-format
description: Block/semesterbegleitend und Englisch je Zug — Override gegen den ZPA-Default, Schreibregel der Zuteilung, Mitnahmepfade
metadata:
  type: project
---

Seit 2026-10-16 (Migration 28) trägt `course_instance` zwei Angaben, angefragt aus der
Zuteilung über Confluence:

- `delivery` — `WEEKLY` (Default) oder `BLOCK`, je Zug für alle Teile. Eine einzelne
  Praktikumsgruppe im Block bleibt Notiz. Entscheidung: am Zug, nicht am Teil.
- `taught_in_english` — **nullable Override**. `NULL` heißt „wie der Modulkatalog sagt“:
  `module.teaching_language`, projiziert aus ZPA `std_lang` (case-folded, `DE`/`EN`/Wörter),
  ohne Angabe Deutsch. Unbekannte Werte → `LANGUAGE_UNMAPPED` im Projektionsbericht.
  `UpdateCourseInstanceFormat` speichert per `NULLIF` einen Wert gleich dem Katalog als `NULL`.
  Ein früher gesetzter Override bleibt aber Override, auch wenn der Katalog später gleichzieht.
  Der Nutzer wollte ausdrücklich den ZPA-Default statt fest Deutsch.

**Schreibregel ist die der Zuteilung**, nicht die des Bedarfs: `policy.MayWriteInstanceFormat`
delegiert an `MayWriteAssignment` (Fachgruppenleitung ∪ Studiengangsleitung ∪ Dekanat, bis
`FINAL`). Grund: gefragt hat die Fachgruppenleitung, die den Zug besetzt. Die Mutation
`setCourseInstanceFormat` liegt im `DemandService` (`SetFormat`), weil der die Instanz liest
und zurückgibt, und wirft die Assignment-Sentinels (`NOT_YOUR_SUBJECT`,
`ASSIGNMENT_PHASE_CLOSED`). `@interactiveOnly` wie alle Planungsschreibwege.
`TestInstanceFormatFollowsTheAssignmentRule` hält die Gleichheit fest.

**Mitnahme** (siehe [[instance-coverage]] für warum das zählt): Duplikat, ein beim Planen
hinzukommender Zug (vom Geschwister, wie die Notiz) und Kopie aus dem Vorsemester tragen den
gespeicherten Override weiter, nicht den effektiven Wert. Neu deklariert → Default.
Test: `TestHowACohortIsTaughtFollowsItsCohorts`.

Gemessen am 2026-10-23 an den Produktionsdaten: `std_lang` ist nur `DE` (485) oder `EN` (24), die Projektion stimmt damit überein (ein Modul ohne Angabe → `NULL`). Nichts zu tun. Früher stand hier: echte `std_lang`-Werte waren lokal nicht messbar (ZPA-Cache leer). Nach dem ersten
Produktiv-Sync den Bericht auf `LANGUAGE_UNMAPPED` prüfen und `languagePhrases` erweitern.

**CiE (Courses in English)** seit 2026-10-28 (seit 2026-12-15 mit Englisch gekoppelt, siehe unten): eigene Spalte `course_instance.cie` (boolean,
Default false), **nicht** dasselbe wie `taught_in_english` — eine ausdrücklich gesetzte Listung,
kein Override gegen einen Katalogwert. Je Zug, eigene Mutation `setCourseInstanceCiE`, gleiche
Schreibregel wie das Format (`DemandService.formatWritable`). Mitnahme wie das Format (Duplikat,
Geschwister beim Planen, Kopie), Test `TestTheCiEListingFollowsItsCohorts`. Gewünscht ist noch die
Bedingung „nur setzbar, wenn das Modulhandbuch Englisch als mögliche Sprache nennt“ — gemessen
am 2026-10-29, siehe unten.

**ZPA `languages` ist die *weitere* mögliche Sprache, nicht die Liste aller** (gemessen am
2026-10-29 an den Produktionsdaten, für die CiE-Bedingung aus Issue #41):

| `languages` | `std_lang` | Module |
| --- | --- | ---: |
| `EN` | `DE` | 295 |
| NULL | `DE` | 190 |
| `DE` | `EN` | 23 |
| NULL | `EN` | 1 |

Nie gleich `std_lang`, nie eine Liste. Also: Englisch möglich ⇔ `std_lang = EN` ∨ `languages`
enthält `EN`. Wer nur `languages = 'EN'` prüft, verliert die 24 englischsprachigen Module.
Unbekannte Werte (Liste, Wörter) gehören wie bei `std_lang` in den Projektionsbericht.

**Sprachregel und CiE-Erweiterung (2026-10-29, Issue #41, zweiter Schritt):**

- `module.other_language` (+ `_source`), projiziert aus ZPA `languages` mit derselben
  `languagePhrases`-Tabelle; `LANGUAGE_UNMAPPED` zählt jetzt beide Felder, ein Modul einmal.
- `domain.Module.EnglishPossible()` = `teaching_language = EN ∨ other_language = EN`, **lokale Module
  immer** (kein Modulhandbuch; ein FWP-Platzhalter „gern auf Englisch“ ist genau der Fall).
  GraphQL `Module.englishPossible`.
- Englisch (`setCourseInstanceFormat`), CiE (`setCourseInstanceCiE`) und CiE am Wunsch nur, wo
  `EnglishPossible`, sonst `ENGLISH_NOT_OFFERED`. **Nur der Wechsel nach Englisch** wird abgelehnt:
  ein Zug, der schon Englisch/CiE ist, behält das beim Speichern des Formats — sonst würde eine alte
  Entscheidung jede andere Änderung blockieren. Zurücknehmen geht immer.
- `policy.MayWriteInstanceCiE` = Format-Regel ∨ (hält einen Teil des Zugs ∧ LECTURER ∧ nicht FINAL,
  über die Wunsch-Zeile der Phasenmatrix). „Hält“ liest `TeachesCourseInstance`: eigener Teil oder
  eine mit `serves_sibling_tracks` geteilte Vorlesung des Parallelzugs. Das Format bleibt bei den
  Leitungen.
- `wish.cie`: Angebot, kein Kriterium der Zuteilung und keine Listung. Sichtbar wie `priority`
  (also auch nach der Veröffentlichung), weil es Teil des Angebots ist, nicht eigene Worte.
  `setWish(cie: Boolean! = false)` — wie die Notiz bei jedem Aufruf geschrieben.
- Fixture: `languages` steht jetzt auf `EN` (Deutsch, Englisch möglich), der häufigste echte Fall;
  `DE` bei `std_lang = DE` kommt in den echten Daten nie vor.
- Tests: `TestProjectionMapsTheOtherLanguage`, `TestWhoTeachesACohort`,
  `TestTheCiEListingFollowsTheFormatOrTheTeaching`, `TestWhereEnglishIsPossible`, und in
  `bootstrap/instance_language_rule_test.go` die drei Regeln durch alle Türen.

**CiE-Angebot wird übernommen (2026-12-03, Issue #72):** Wer einen Teil eines Zugs hält und beim
Wunsch CiE angeboten hat, bekommt den Zug als CiE gelistet — aber **erst ab der Veröffentlichung
der Zuteilung**, weil `course_instance.cie` öffentlich ist und die Zuteilung nicht (ein Häkchen,
das sich beim `setAssignment` setzt, verrät, wer zugeteilt wurde). Eine Query, `AdoptCiEOffers`
in `assignment.sql` (schreibt, liest `wish` nur im Subquery eines `:execrows`, daher erlaubt):
`publishAssignments` übernimmt beim *ersten* Aufruf für das ganze Semester (gesperrt über
`LockSemesterAssignmentsPublished`, gleiche Transaktion), danach jede neue Zuteilung für ihren Zug
in `FillPart`/`ReplaceAssignment` (Transaktion; die Query prüft `assignments_published_at` selbst).
Setzt nur, nimmt nie ab; und nur für jemanden, der vorher nichts vom Zug hielt — eine korrigierte
Notiz oder eine zweite Praktikumsgruppe holt ein selbst abgenommenes CiE nicht zurück. Englisch muss
im Modulhandbuch stehen (`EnglishPossible` in SQL nachgebaut). Nachgeholt per Migration
`20261203200000_adopt_cie_offers.sql` für veröffentlichte, nicht FINAL-Semester. Die GUI zeigt vor
der Veröffentlichung unter „Meine Lehre → Zuteilungen“ einen Hinweis aus `myWishes` — kein neues
API-Feld. Tests: `bootstrap/instance_cie_adoption_test.go`.

**Ein Course in English läuft auf Englisch (2026-12-15, Issue #78):** `cie ⇒ taughtInEnglish`
(effektiv). Kein CHECK möglich, weil der effektive Wert den Katalog liest; die Regel steht in den
Statements selbst:

- `UpdateCourseInstanceCiE` setzt beim Listen `taught_in_english` mit, wo der Zug effektiv Deutsch
  ist, nach der `NULLIF`-Regel (Katalog Englisch ⇒ Override `NULL`). Abnehmen lässt die Sprache
  stehen. Damit setzen Lehrende über CiE mittelbar die Sprache ihres Zugs — gewollt (Olli, Plan).
- `UpdateCourseInstanceFormat` ist `:execrows` und schreibt auf einem CiE-Zug kein Deutsch
  (`false` oder `null` bei deutschem Katalog); 0 Zeilen ⇒ `ErrCiENeedsEnglish`, Code
  `CIE_NEEDS_ENGLISH`. Der Service prüft vorher dasselbe (`TaughtInEnglishWith`); die Bedingung im
  Statement hält gegen ein CiE, das zwischen Lesen und Schreiben kommt. Abgelehnt statt CiE still
  abzunehmen, damit eine Listung nicht als Nebenwirkung verschwindet.
- `AdoptCiEOffers` setzt Englisch mit (erst ab Veröffentlichung der Zuteilung, sonst verriete die
  Sprache die Zuteilung genauso wie das Häkchen).
- Mitnahme (Duplikat, Geschwister, Kopie) trägt beide Spalten unverändert weiter; Test prüft in
  `TestTheCiEListingFollowsItsCohorts`, dass jeder gelistete Zug Englisch ist. Rest-Lücke: ändert
  sich später der Katalog von EN auf DE, wird ein CiE-Zug mit Override `NULL` effektiv Deutsch.
- Migration `20261215133742_cie_runs_in_english.sql`: Bestand in nicht-FINAL-Semestern einmalig auf
  Englisch. Tests: `TestAListedCohortRunsInEnglish`, `TestMigrationSwitchesListedCohortsToEnglish`,
  `bootstrap.TestACourseInEnglishRunsInEnglish` (alle Türen), Adoption prüft die Sprache vor und
  nach der Veröffentlichung.
