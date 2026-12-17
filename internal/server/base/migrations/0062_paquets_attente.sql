-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0062 (demande du 17/12, SPEC § 233) : onglet « Mises à jour
-- système », colonne « En attente depuis ».
-- paquets_attente : un paquet en attente de mise à jour sur une machine,
-- avec l'heure où mirador l'a vu pour la première fois. Clé : la version
-- installée (avant) : une installation partielle, puis une nouvelle mise à
-- jour, repart de zéro. Une ligne disparaît quand le paquet est mis à jour.
CREATE TABLE paquets_attente (
    machine    TEXT    NOT NULL,
    paquet     TEXT    NOT NULL,
    avant      TEXT    NOT NULL,           -- version installée (vide : nouveau paquet)
    securite   INTEGER NOT NULL DEFAULT 0, -- 1 : mise à jour de sécurité
    premier_vu INTEGER NOT NULL,           -- s Unix
    au_moins   INTEGER NOT NULL DEFAULT 0, -- 1 : déjà là au début de l'historique lu
    PRIMARY KEY (machine, paquet, avant)
) WITHOUT ROWID;
-- paquets_suivis : machines déjà relevées une fois. Une machine neuve (ou
-- tout le parc à la mise à jour de mirador) prend la date de ses paquets
-- dans l'historique des métriques (7 jours) au lieu de « à l'instant ».
CREATE TABLE paquets_suivis (
    machine TEXT    PRIMARY KEY,
    depuis  INTEGER NOT NULL -- s Unix
) WITHOUT ROWID;
