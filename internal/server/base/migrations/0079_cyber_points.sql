-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0079 : âge des points de cybersécurité, et ceux réglés (SPEC § 396).

-- Un point de la page Cybersécurité, revu toutes les dix minutes. Gardé
-- quarante-cinq jours une fois réglé.
CREATE TABLE cyber_points (
    machine  TEXT    NOT NULL,             -- vide : domaine, site, adresse
    cle      TEXT    NOT NULL,             -- sans le nom de la machine
    gravite  TEXT    NOT NULL,             -- erreur, attention, info
    titre    TEXT    NOT NULL,             -- en français, traduit à l'affichage
    objet    TEXT    NOT NULL DEFAULT '',
    texte    TEXT    NOT NULL DEFAULT '',
    premiere INTEGER NOT NULL,             -- s
    derniere INTEGER NOT NULL,             -- s
    regle_le INTEGER NOT NULL DEFAULT 0,   -- s ; 0 : toujours là
    au_moins INTEGER NOT NULL DEFAULT 0,   -- 1 : déjà là au premier relevé
    accepte  INTEGER NOT NULL DEFAULT 0,   -- 1 : « C'est voulu »
    PRIMARY KEY (machine, cle)
) WITHOUT ROWID;
