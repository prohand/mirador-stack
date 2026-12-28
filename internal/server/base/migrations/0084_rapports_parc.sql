-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0084 : rapport du parc de chaque mois fini (SPEC § 495).

-- Écrit une fois, au début du mois suivant. Vingt-quatre mois gardés.
CREATE TABLE parc_rapports (
    mois     TEXT    PRIMARY KEY,          -- AAAA-MM
    ecrit_le INTEGER NOT NULL,             -- s
    document TEXT    NOT NULL              -- JSON
) WITHOUT ROWID;
