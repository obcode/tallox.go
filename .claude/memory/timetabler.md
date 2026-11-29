---
name: timetabler
description: Rolle TIMETABLER („Stundenplanung“) und der Haken „ins ZPA übernommen“ je Instanz — liest alle Zuteilungen auch vor der Veröffentlichung (nur volle Reichweite), Onlooker allein gehalten, Zustand „geändert seit Übernahme“ aus Schnappschuss abgeleitet
metadata:
  type: project
---

Gebaut am 2026-11-29 (Schritt 1 von 3 aus dem Plan). Die Stundenplanung überträgt die fertige
Planung **von Hand** ins ZPA; Tallox schiebt nichts hinüber. Migration `20261129120000_timetable.sql`.

Entschieden mit Olli:

- **Liest unveröffentlichte Zuteilungen**, aber nur mit voller Reichweite (Browser, Planungs-Token),
  und die Sicht sagt, dass sie noch nicht veröffentlicht sind (`Timetable.assignmentsPublished`).
  Umgesetzt in `UnpublishedAssignmentScope` (ProgrammeScope All), **nicht** in `PlanningScope` —
  sonst dürfte sie Bedarf planen.
- **Dekanat liest nur**, setzt keinen Haken (`MayReadTimetable` vs. `MayMarkTimetableTransfer`).
- **Unbefristet** wie die Leitungen. Aber: Selbstvergabe durch die Administration nur befristet
  (`readsUnpublishedWishes` enthält TIMETABLER), und der Nachtbericht listet sie (`AccessSelfGrants`).
- Mail an Lehrende einer Veranstaltung: noch nicht.

**Allein gehalten ein Onlooker** (`TimetablerOnly` in `Onlooker`): keine Wünsche, Wunsch-SWS,
eingeplanten SWS anderer, auch nicht veröffentlicht; Selbstbedienungs-Schreibpfade antworten
`TIMETABLER_READS_ONLY`. Folge für Schritt 3 (Mail): `maySubscribe` verweigert Onlookern Abos —
dort muss für die Stundenplanung bewusst eine Ausnahme her.

**Der Haken** (`timetable_transfer`, eine Zeile je Instanz, `ON DELETE CASCADE`) speichert einen
jsonb-Schnappschuss aus der View `timetable_snapshot`; „geändert seit Übernahme“ und *was* sich
geändert hat (Schlüssel `track`, `topic`, `delivery`, `cie`, `language`, `coverage`, `parts`,
`hours`, `assignees`) entsteht beim Lesen per Schlüsselvergleich. Gleiches Muster wie
[[assignment-confirmation]]. Der Schnappschuss hält IDs, keine Namen. `assignees` nur besetzte
Teile, damit eine neue leere Gruppe als `parts`/`hours` zählt, nicht als Personenwechsel. Notizen
zählen nicht.

**Zwei Mutationen statt einer** (`markTimetableTransferred: TimetableTransfer!`,
`clearTimetableTransfer: ID!`): `@fullReach` liefert auf nullable Feldern `null`, und das hätte wie
„Haken entfernt“ ausgesehen.

Die Zeilen selbst liefert die GUI aus `courseInstances` + `assignments`; `timetable` liefert nur
Haken, Veröffentlichungsstand und Review-Fortschritt (`programmes`/`reviewed`: Studiengänge mit
Bedarf im Semester gegen „Review fertig“).

Offen (Schritt 2/3): Anmerkungen/Todos je Instanz, Mail bei Änderung nach Übernahme. Eine
zurückgezogene Instanz verliert ihren Haken still — wenn die Stundenplanung das sehen muss, braucht
es dafür etwas Eigenes.

Verwandt: [[observer-role]], [[assignments]], [[full-reach-tokens]].
