-- SPDX-License-Identifier: GPL-3.0-or-later
-- Trafic web, erreurs 5xx gardées 24 h (SPEC § 219.17) : réglage coupé
-- par défaut. Une ligne par réponse 5xx envoyée par l'agent (chemin sans
-- paramètres, adresse selon le réglage « Adresses des clients »), 5 000
-- au plus par machine sur 24 h ; au-delà, seulement comptées par heure.
-- Effacé : après 24 h, à la décoche du réglage, avec le trafic web.
CREATE TABLE trafic_web_erreur (
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    t          INTEGER NOT NULL, -- millisecondes (heure du serveur)
    site       TEXT    NOT NULL,
    methode    TEXT    NOT NULL,
    chemin     TEXT    NOT NULL,
    code       INTEGER NOT NULL,
    duree      REAL    NOT NULL, -- secondes ; -1 : inconnue
    octets     INTEGER NOT NULL, -- -1 : inconnu
    client     TEXT    NOT NULL,
    logiciel   TEXT    NOT NULL
);
CREATE INDEX trafic_web_erreur_t ON trafic_web_erreur(t);
CREATE INDEX trafic_web_erreur_machine ON trafic_web_erreur(machine_id, t);
-- 5xx vues mais pas gardées (trop nombreuses), par machine et par heure.
CREATE TABLE trafic_web_erreur_perdues (
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    heure      INTEGER NOT NULL, -- début de l'heure, secondes
    n          INTEGER NOT NULL,
    PRIMARY KEY (machine_id, heure)
) WITHOUT ROWID;
