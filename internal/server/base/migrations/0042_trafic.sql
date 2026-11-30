-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0042 (demande du 30/11) : bande passante par adresse, résumés
-- NetFlow envoyés par les collecteurs (protocole.TraficResume).
--
-- Deux tables, rangées pour répondre vite à « les plus gros sur 1 h, 24 h
-- ou 7 j » (lecture d'une plage de la clé primaire, sans autre index) :
--   - trafic_minute : le détail, une fenêtre d'une minute par exportateur
--     (150 lignes au plus : 50 par genre). Gardé 26 h : assez pour la vue
--     « 1 h » et pour refaire l'heure d'une fenêtre renvoyée (24 h au plus).
--   - trafic_heure : par heure, refaite à chaque fenêtre reçue depuis le
--     détail de l'heure (100 lignes au plus par genre). Gardée 30 jours ;
--     sert aux vues « 24 h » et « 7 j ».
-- Genre : 0 adresse du LAN, 1 adresse Internet, 2 service (« tcp/443 »).
-- WITHOUT ROWID : la clé primaire est la table (pas d'index en double).
-- Une machine supprimée emporte ses lignes.
CREATE TABLE trafic_minute (
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE, -- exportateur (OPNsense…)
    debut      INTEGER NOT NULL, -- début de la fenêtre (s Unix, multiple de 60)
    genre      INTEGER NOT NULL,
    cle        TEXT    NOT NULL, -- adresse ou service
    local      TEXT    NOT NULL DEFAULT '', -- Internet : adresse du LAN qui a le plus échangé avec elle
    recu       INTEGER NOT NULL, -- octets arrivés dans le LAN
    envoye     INTEGER NOT NULL, -- octets sortis du LAN
    PRIMARY KEY (machine_id, debut, genre, cle)
) WITHOUT ROWID;

CREATE TABLE trafic_heure (
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    heure      INTEGER NOT NULL, -- début de l'heure (s Unix, multiple de 3600)
    genre      INTEGER NOT NULL,
    cle        TEXT    NOT NULL,
    local      TEXT    NOT NULL DEFAULT '',
    recu       INTEGER NOT NULL,
    envoye     INTEGER NOT NULL,
    PRIMARY KEY (machine_id, heure, genre, cle)
) WITHOUT ROWID;
