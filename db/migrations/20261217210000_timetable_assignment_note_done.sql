-- Migration: the timetabling office ticks off the notes of the assignments.
--
-- A subject group lead writes a note on an assignment — "übernimmt die Vorlesung vertretungsweise",
-- "nur dienstags" — and the timetabling office reads it in its view beside its own note per
-- instance. What it needs on top is the same tick as on its own note: done, so that the filter
-- "only open notes" leaves it out.
--
-- One row per assignment whose note has been ticked off, holding a digest of the note as it read
-- then. Done means the digest still matches: a note the subject group lead rewrites afterwards is
-- open again, without a trigger and without touching the assignment's write path. An emptied note
-- is no note, so its row is simply never read.
--
-- Nothing here reads a wish. The note of a wish stays with whoever may read the wish's details; the
-- way it reaches the timetabling office is a subject group lead copying it into the assignment.
--
-- An assignment that is removed takes its tick with it.

-- +goose Up

CREATE TABLE IF NOT EXISTS timetable_assignment_note_done (
    assignment_id uuid PRIMARY KEY REFERENCES assignment (id) ON DELETE CASCADE,
    note_digest text NOT NULL,
    done_by uuid REFERENCES person (id) ON DELETE SET NULL,
    done_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down

DROP TABLE IF EXISTS timetable_assignment_note_done;
