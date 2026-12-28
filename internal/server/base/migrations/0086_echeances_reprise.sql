-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0086 : échéances écrites à la main (SPEC § 500) et dossier de
-- reprise (SPEC § 502).

CREATE TABLE echeances_perso (
    id       INTEGER PRIMARY KEY,
    nom      TEXT    NOT NULL,
    genre    TEXT    NOT NULL,             -- contrat, licence, abonnement, autre
    date     TEXT    NOT NULL,             -- AAAA-MM-JJ
    rappel   INTEGER NOT NULL DEFAULT 30,  -- jours avant ; -1 : pas d'alerte
    note     TEXT    NOT NULL DEFAULT '',
    auto     INTEGER NOT NULL DEFAULT 0,   -- 1 : se renouvelle tout seul
    ecrit_le INTEGER NOT NULL,             -- s
    qui      TEXT    NOT NULL
);

-- Étape choisie pour rallumer la machine (0 : d'après ce que mirador sait).
ALTER TABLE machines ADD COLUMN reprise_etape INTEGER NOT NULL DEFAULT 0;
