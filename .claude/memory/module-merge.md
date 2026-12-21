---
name: module-merge
description: Eigene Lehrveranstaltung mit dem ZPA-Modul zusammenführen — was umzieht, wer gewinnt, warum Zusammenstöße ablehnen, und warum die Berechtigung an beiden Zeilen hängt
metadata:
  type: project
---

Seit 2026-12-21 (Issue 73, Teil a: Backend). `mergeLocalModule(localModuleId, zpaModuleId, dryRun)`,
`Module.mergedInto`. Migration `20261221180000_module_merge.sql`, Queries in
`db/queries/module_merge.sql`, Store `internal/store/modulemerge.go` (an `Demand`, weil es die
Instanzen liest), Regel `policy.MayMergeLocalModule`.

**Warum:** Eine eigene Lehrveranstaltung ([[local-modules]]) darf keine ZPA-Referenz tragen, und
der Import legt das ZPA-Modul als eigene Zeile daneben. Ohne Zusammenführen bekommt das ZPA im
Export ([[service-accounts]]) dauerhaft ein Modul ohne `zpaId`.

**Was umzieht:** alle Instanzen (alle Semester, auch FINAL — dieselbe Veranstaltung), in **einem**
UPDATE, weil der Deckungs-Fremdschlüssel ([[instance-coverage]]) das Modul enthält; Ids von
Instanzen und Teilen bleiben, Wünsche und Zuteilungen hängen daran. Dazu `announced_instance`,
`notification_event`, `lapsed_wish` (ohne Eindeutigkeit), und mit Dublettenregel `competence`,
`advance_wish`, `wish_track_limit`, `notification_subscription`, `module_component`,
`module_subject_group`. `module_offering` bleibt liegen: die Angebote des ZPA-Moduls gehören
dem Import.

**Wer gewinnt:** das ZPA-Modul — Aufteilung ganz oder gar nicht, Fachgruppe, Kompetenz derselben
Person. Ausnahme Vormerkung: die Zeile des ZPA-Moduls bleibt, bekommt aber die **höhere**
Priorität (1 = unbedingt) und die Notiz, wenn sie keine hat — eine Vormerkung soll durch
Zusammenführen nicht schwächer werden. Attribute des ZPA-Moduls (PBLV, Semesterzahl) bleiben.

**Zusammenstoß:** hat das ZPA-Modul im selben Semester und Studiengang denselben Zug (oder beide
einen gedeckten Zug — partieller Unique-Index), wird **nichts** geschrieben und die Antwort nennt
die Paare. Zwei Zuteilungen zusammenlegen ist eine menschliche Entscheidung.

**Wer darf:** `MayWriteModuleSplit` auf **beiden** Zeilen (jede Seite über irgendeine Achse) und
volle Reichweite. Beide, weil sich mit der Fachgruppe ändert, welche Leitung vertrauliche Wünsche
und Kompetenzen liest. Die Antwort trägt nur Instanzen (nicht vertraulich), keine Zahlen zu
Kompetenzen oder Vormerkungen.

**Danach:** lokale Zeile `active = false`, `merged_into_id`; CHECK hält sie inaktiv,
`UpdateLocalModule` fasst sie nicht mehr an (`MODULE_NOT_FOUND`). Ein zweites Zusammenführen ist
`MODULE_MERGED`.

**How to apply:** Neue Tabelle mit `module_id`? Dann gehört sie in `module_merge.sql` mit einer
Dublettenregel — sonst bleibt sie am stillgelegten Modul hängen. Die Liste der FKs auf `module`
prüft man mit `pg_constraint WHERE confrelid = 'module'::regclass`.
