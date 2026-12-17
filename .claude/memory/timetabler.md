---
name: timetabler
description: Rolle TIMETABLER („Stundenplanung“), Haken „ins ZPA übernommen“, Anmerkung je Instanz, Haken an Zuteilungsnotizen und Mail TIMETABLE_CHANGED — liest alle Zuteilungen auch vor der Veröffentlichung (nur volle Reichweite), Onlooker allein gehalten, Zustand „geändert seit Übernahme“ aus Schnappschuss abgeleitet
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

**Schritt 2 und 3 (gebaut am 2026-11-29, Migration `20261129180000_timetable_notes_and_mail.sql`):**

- **Anmerkung je Instanz** (`timetable_note`, eine Zeile je Instanz, Text bis 2000 Zeichen und
  „erledigt“, `ON DELETE CASCADE`). Eine Liste fürs ganze Team, kein Personenbezug. Schreiben wie der
  Haken (`MayMarkTimetableTransfer`, nur TIMETABLER), lesen wie die Sicht (auch Dekanat).
  `setTimetableNote` mit leerem Text löscht. Die Anmerkung ist nicht Teil des Schnappschusses.
- **Mail „geändert seit Übernahme“** als neue Abo-Art `TIMETABLE_CHANGED`. Die einzige Art, die
  **nicht** „was jedes Konto lesen darf“ ist: vor der Veröffentlichung ist ein Lehrendenwechsel
  Sache der Planung. Deshalb doppelt abgesichert: abonnieren nur mit `MayReadTimetable` (also auch
  nur mit voller Reichweite; die Stundenplanung ist sonst Onlooker und darf genau dieses eine Abo),
  und die Fan-out-Query prüft die Rolle TIMETABLER/DEANS_OFFICE beim Versand erneut. Die Mail nennt
  Modul, Zug und die geänderten Aspekte, nie Namen. Empfohlene Abos der Stundenplanung = genau dieses.
- **Entprellen ohne Zeitstempel:** eine Änderung an Teil, Zuteilung oder Instanz hat keine
  gemeinsame Änderungszeit. Deshalb zwei Schlüssel in `notification_announced`: `TIMETABLE_SEEN:<id>`
  (erste Sichtung des Zustands, `announced_at` = Zeitpunkt) und `TIMETABLE_CHANGED:<id>` (gemeldet).
  Gemeldet wird ein Zustand, der seit `NotificationSettle` unverändert gesichtet ist. Wert ist
  md5(Haken-Schnappschuss | aktueller Schnappschuss), damit ein neu gesetzter und wieder veralteter
  Haken erneut meldet. Sichtungen von Instanzen, die wieder zum Haken passen, werden gelöscht.

**Haken an Zuteilungsnotizen (2026-12-17, Migration `20261217210000_timetable_assignment_note_done.sql`):**
Die Stundenplanung liest `Assignment.note` (gleiche Regel wie die Zeile) und hakt sie in ihrer
Sicht als „erledigt“ ab: `timetable_assignment_note_done` (eine Zeile je Zuteilung, `ON DELETE
CASCADE`) speichert `md5(note)`; erledigt heißt „Digest passt noch“, eine umgeschriebene Notiz ist
also wieder offen — ohne Trigger, ohne den Schreibpfad der Zuteilung anzufassen. Lesen
`Timetable.assignmentNotes` (nur Zuteilungen mit nicht leerer Notiz, nur `assignmentId`/`done`; den
Text holt die GUI über `assignments`), schreiben `setTimetableAssignmentNoteDone` wie der Haken
(`MayMarkTimetableTransfer`). Unbekannte Zuteilung und leere Notiz antworten gleich
(`ASSIGNMENT_NOT_FOUND`). **Bewusst nicht:** die Wunschnotiz. Die bleibt bei `CanReadWishDetails`
([[wishes]]); zur Stundenplanung kommt sie nur, wenn die Fachgruppenleitung sie in die
Zuteilungsnotiz übernimmt (Knopf in der GUI). Entschieden mit Olli über den Plan in Issue 79.

Offen: Mail an die Lehrenden einer Veranstaltung („vielleicht später“). Eine zurückgezogene Instanz
verliert Haken und Anmerkung still.

Verwandt: [[observer-role]], [[assignments]], [[full-reach-tokens]].
