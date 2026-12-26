-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0080 : rapport de sécurité de chaque mois fini (SPEC § 405).

-- Écrit une fois, au début du mois suivant : les données d'origine sont
-- effacées au bout de quelques semaines. Vingt-quatre mois gardés.
CREATE TABLE cyber_rapports (
    mois     TEXT    PRIMARY KEY,          -- AAAA-MM
    ecrit_le INTEGER NOT NULL,             -- s
    document TEXT    NOT NULL              -- JSON
) WITHOUT ROWID;
