-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0085 : carnet d'interventions des machines (SPEC § 498).

-- Écrit à la main par un administrateur. Suit la machine renommée (par son
-- numéro) et part avec elle.
CREATE TABLE interventions (
    id         INTEGER PRIMARY KEY,
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    le         INTEGER NOT NULL,           -- s, quand cela a été fait
    texte      TEXT    NOT NULL,
    qui        TEXT    NOT NULL,
    ecrit_le   INTEGER NOT NULL            -- s
);
CREATE INDEX interventions_machine_le ON interventions(machine_id, le);
CREATE INDEX interventions_le ON interventions(le);
