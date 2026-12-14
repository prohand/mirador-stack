-- SPDX-License-Identifier: GPL-3.0-or-later
-- Trafic web, classements horaires (SPEC § 219, lot 3) : par machine,
-- heure et site, les chemins, clients, pays, logiciels et codes les plus
-- fréquents (20 au plus par liste), envoyés par l'agent chaque heure.
-- 30 jours gardés. Une heure renvoyée remplace la précédente (même
-- machine, heure, site, serveur).
--
-- Une ligne par site et par heure (requêtes comptées) ; les classements
-- s'y rattachent par son identifiant : le nom du site n'est pas répété
-- dans chaque ligne (mesuré : 9,7 Ko par site et par heure avec le nom
-- répété et deux index, moins de la moitié ainsi).
CREATE TABLE trafic_web_heure_site (
    id         INTEGER PRIMARY KEY,
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    heure      INTEGER NOT NULL, -- début de l'heure, secondes (heure du serveur)
    site       TEXT    NOT NULL,
    serveur    TEXT    NOT NULL,
    requetes   INTEGER NOT NULL,
    UNIQUE (machine_id, heure, site, serveur)
);
CREATE INDEX trafic_web_heure_site_heure ON trafic_web_heure_site(heure);
-- liste : 0 chemins, 1 clients, 2 logiciels, 3 codes, 4 pays (calculés
-- par le serveur avec la GeoIP).
CREATE TABLE trafic_web_heure (
    sh    INTEGER NOT NULL REFERENCES trafic_web_heure_site(id) ON DELETE CASCADE,
    liste INTEGER NOT NULL,
    nom   TEXT    NOT NULL,
    n     INTEGER NOT NULL,
    e4xx  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (sh, liste, nom)
) WITHOUT ROWID;
-- Cumul par jour (minuit du fuseau du serveur), mis à jour à chaque heure
-- reçue : la période « 7 j » lit 7 lignes par entrée au lieu de 168
-- (environ 1 µs par ligne lue).
CREATE TABLE trafic_web_jour (
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    jour       INTEGER NOT NULL, -- minuit, secondes
    site       TEXT    NOT NULL,
    serveur    TEXT    NOT NULL,
    liste      INTEGER NOT NULL,
    nom        TEXT    NOT NULL,
    n          INTEGER NOT NULL,
    e4xx       INTEGER NOT NULL DEFAULT 0,
    -- jour en tête : lecture d'une période et purge sans autre index.
    PRIMARY KEY (jour, machine_id, site, serveur, liste, nom)
) WITHOUT ROWID;
