-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0087 (SPEC § 505) : recherches de la page CrowdSec enregistrées
-- par chaque utilisateur, comme celles des logs (0024). requete : adresse de la
-- recherche (paramètres connus seulement, revérifiés à l'usage).
CREATE TABLE recherches_crowdsec (
    id             INTEGER PRIMARY KEY,
    utilisateur_id INTEGER NOT NULL REFERENCES utilisateurs(id) ON DELETE CASCADE,
    nom            TEXT    NOT NULL,
    requete        TEXT    NOT NULL,
    cree_le        INTEGER NOT NULL
);
CREATE INDEX recherches_crowdsec_utilisateur ON recherches_crowdsec(utilisateur_id);
