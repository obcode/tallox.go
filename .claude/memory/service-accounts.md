---
name: service-accounts
description: Technische Konten (2026-12-10) — ein anderes System holt den ZPA-Export mit eigenem Token; person-Zeile mit Kennzeichen, mehrfach abgesichert, nur EXPORT:READ, Verwaltung nur im Browser durch ADMIN, zpaExport als JSON-Dokument im Format des Skripts
metadata:
  type: project
---

Gebaut am 2026-12-10 auf `feat/service-accounts`. Anlass: das ZPA (Stundenplanung) will den Stand
eines Semesters selbst abrufen statt eine hochgeladene Datei zu bekommen, und hat ausdrücklich ein
**technisches Konto mit lange gültigem, nur lesendem Token, nur für den Export** vorgeschlagen.
Oliver hat das so entschieden — gegen die Alternative „Rolle Einsicht + normales Token einer
Person“, die ohne Code gegangen wäre, aber an einer Person hing und alle 180 Tage auslief.

## Entscheidungen

- **`person`-Zeile mit `service_account`, keine eigene Tabelle.** `access_log.actor_id` und
  `personal_access_token.owner_id` verweisen auf `person`; eine zweite Identitätstabelle hätte eine
  zweite Antwort auf „wer war das“ bedeutet.
- **Adresse `<id>@service.invalid`.** `.invalid` ist reserviert, kein IdP behauptet sie; ein CHECK
  bindet Adresse und Kennzeichen in beide Richtungen.
- **Mehrfach abgesichert, jede Schicht mit eigenem Test:** Browser-Tür lehnt ab (`proxy.go`),
  Token-Tür baut einen Akteur ohne Rollen/Mitgliedschaften/volle Reichweite (`tokenauth.go`),
  `policy.ScopesAllow` lässt nur `EXPORT:READ` und `PUBLIC` durch, Trigger verweigern Rolle,
  Fachgruppe, Zuteilung und jedes andere Token. Die Gegenprobe hat gezeigt, dass der Ende-zu-Ende-
  Test die Policy-Sperre allein *nicht* bemerkt (das Token trägt ohnehin nur EXPORT:READ) — deshalb
  `TestAServiceAccountReachesTheExportAndNothingElse` in `internal/policy` mit leerer und voller
  Scope-Liste.
- **Neuer Scope-Bereich `EXPORT`** mit genau einem Feld, `zpaExport`. Ein normales Token ohne Scopes
  erreicht es auch; der Inhalt folgt der Sichtbarkeit des Aufrufers.
- **Inhalt = was jedes Konto liest.** Bedarf immer, Zuteilungen erst nach `publishAssignments`,
  Bestätigungen nur mit voller Reichweite (für das technische Konto also nie), Wünsche nie. Das
  passt zur Bereitschaftsregel (`ready` = Review fertig ∧ veröffentlicht).
- **Token-Laufzeit: unbefristet** (Olli, 2026-12-10, nach der ersten Fassung mit 365 Tagen).
  `domain.NoExpiry` = 9999-12-31 00:00 UTC statt NULL, weil `expires_at` und `expiresAt` nie
  null sein durften — ein echtes „kein Ablauf“ wäre ein API-Bruch gewesen. **Nicht 23:59:59Z:** die
  API rendert in Europe/Berlin, daraus wurde „10000-01-01T00:59:59+01:00“, das kein Client parst
  (die Bootstrap-Tests haben es gefunden). Wahlweise 1–365 Tage. Ende nur durch Widerruf oder
  Abschalten; Nachtbericht „unbefristet“. Personen-Tokens: Trigger
  `person_token_has_an_end` hält die 365 Tage zusätzlich in der Datenbank.
- **Verwaltung `@interactiveOnly`, ADMIN** (`policy.MayAdministerPeople`): ein Konto, das sich
  per Token selbst Tokens ausstellen könnte, liefe nie ab. Abschalten (`setServiceAccountActive`)
  stoppt alle Tokens auf einmal.
- **Nachtbericht:** Abschnitt „TECHNISCHE KONTEN“, gelistet, allein nicht berichtenswert (wie
  OBSERVER).

## Der Export

`domain.ZPAExportSources.Export` liest über dieselben Domain-Services wie die GraphQL-Felder
(Semester, Programme, ReviewCompletions, Instances, Assignment.List, ggf. Confirmations, Teachers)
und baut daraus das Dokument `tallox-zpa-export` Version 1 — **Format unverändert aus
`tallox.dev/scripts/zpa_export.py`**, weil der ZPA-Import es schon liest. Neu: `zpaId` an der
Zuteilung (vom Lehrenden-Datensatz, bei Konten über die Mail gefunden; ausgeschiedene Lehrende
fehlen in `Teachers` und gehen nur mit Mail raus). `Teacher.zpaId` gibt es jetzt auch in der API.
Rückgabe als Skalar `JSON` (`graph/model/json.go`, nur Ausgabe): `data.zpaExport` ist die Datei.
`exportedAt` ist RFC 3339 in Ortszeit (das Skript schrieb UTC mit `+00:00`).

Verwandt: [[full-reach-tokens]], [[observer-role]], [[scope-enforcement]], [[access-log]]; im
geteilten Memory [[zpa-handover]].
