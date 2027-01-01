-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0092 (SPEC § 599 et 602).
-- Erreurs 5xx gardées 24 h : qui a répondu (0 inconnu, 1 application, 2 proxy,
-- 3 application muette) et temps pris par l'application (s ; 0 : inconnu).
ALTER TABLE trafic_web_erreur ADD COLUMN origine INTEGER NOT NULL DEFAULT 0;
ALTER TABLE trafic_web_erreur ADD COLUMN duree_app REAL NOT NULL DEFAULT 0;
-- Recherches de la page « Requêtes HTTP » enregistrées par chaque utilisateur,
-- comme celles des logs (0024) et de CrowdSec (0087). requete : adresse de la
-- recherche (paramètres connus seulement, revérifiés à l'usage).
CREATE TABLE recherches_web (
    id             INTEGER PRIMARY KEY,
    utilisateur_id INTEGER NOT NULL REFERENCES utilisateurs(id) ON DELETE CASCADE,
    nom            TEXT    NOT NULL,
    requete        TEXT    NOT NULL,
    cree_le        INTEGER NOT NULL
);
CREATE INDEX recherches_web_utilisateur ON recherches_web(utilisateur_id);
