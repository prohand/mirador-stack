-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0078 : idées de SIEM (SPEC § 352 à 360).

-- Événements de sécurité, regroupés par tranche de 10 minutes : une rafale
-- d'essais ne fait qu'une ligne. Gardés 30 jours, nombre borné par jour.
CREATE TABLE cyber_evenements (
    seau     INTEGER NOT NULL,             -- début de la tranche (s)
    type     TEXT    NOT NULL,             -- voir cyber/evenements.go
    machine  TEXT    NOT NULL,
    adresse  TEXT    NOT NULL DEFAULT '',
    compte   TEXT    NOT NULL DEFAULT '',
    detail   TEXT    NOT NULL DEFAULT '',
    n        INTEGER NOT NULL,
    premiere INTEGER NOT NULL,             -- s
    derniere INTEGER NOT NULL,             -- s
    PRIMARY KEY (seau, type, machine, adresse, compte, detail)
) WITHOUT ROWID;
CREATE INDEX cyber_evenements_adresse ON cyber_evenements(adresse, seau) WHERE adresse != '';
CREATE INDEX cyber_evenements_type ON cyber_evenements(type, seau);

-- Heures des connexions SSH de chaque compte : un bit par heure (0 à 23,
-- fuseau de l'interface) et par jour. Gardées 60 jours.
CREATE TABLE ssh_habitudes (
    machine TEXT    NOT NULL,
    compte  TEXT    NOT NULL,
    jour    INTEGER NOT NULL,              -- AAAAMMJJ
    heures  INTEGER NOT NULL,
    PRIMARY KEY (machine, compte, jour)
) WITHOUT ROWID;

-- Alertes sur les logs écrites par les administrateurs : requete est
-- l'adresse d'une recherche de la page Logs (vérifiée à l'enregistrement).
CREATE TABLE alertes_logs (
    id         INTEGER PRIMARY KEY,
    nom        TEXT    NOT NULL UNIQUE,
    requete    TEXT    NOT NULL,
    seuil      INTEGER NOT NULL,
    minutes    INTEGER NOT NULL,
    gravite    TEXT    NOT NULL,           -- critical, warning, info
    actif      INTEGER NOT NULL DEFAULT 1,
    par        TEXT    NOT NULL,
    modifie_le INTEGER NOT NULL
);

-- Suivi d'un incident (son numéro est celui de sa première alerte). Pas de
-- ligne : ouvert.
CREATE TABLE suivi_incidents (
    incident INTEGER PRIMARY KEY,
    etat     TEXT    NOT NULL,             -- encours, clos
    par      TEXT    NOT NULL,
    le       INTEGER NOT NULL
);
