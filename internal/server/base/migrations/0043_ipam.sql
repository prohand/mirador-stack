-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0043 (demande du 08/12, SPEC § 158) : adresses IP (IPAM),
-- remplies toutes seules depuis les données reçues (agents, UniFi).
--
-- Adresses rangées par leur forme sur 16 octets (IPv4 écrite dans IPv6) :
-- les adresses d'un sous-réseau sont une plage de la clé primaire (lecture
-- sans autre index), déjà triées. Une ligne par couple (adresse, MAC) : deux
-- MAC pour la même adresse = conflit ; MAC vide = pas connue (agent ancien).
-- WITHOUT ROWID : la clé primaire est la table.
CREATE TABLE ipam_adresses (
    octets    BLOB    NOT NULL, -- adresse sur 16 octets (tri, plages)
    mac       TEXT    NOT NULL DEFAULT '', -- « aa:bb:cc:dd:ee:ff » ou vide
    adresse   TEXT    NOT NULL, -- forme écrite (192.168.1.10, 2001:db8::1)
    nom       TEXT    NOT NULL DEFAULT '', -- nom trouvé (appareil UniFi…)
    machine   TEXT    NOT NULL DEFAULT '', -- machine du parc (agent)
    interface TEXT    NOT NULL DEFAULT '',
    site      TEXT    NOT NULL DEFAULT '',
    sources   INTEGER NOT NULL DEFAULT 0, -- 1 agent, 2 appareil UniFi
    premiere  INTEGER NOT NULL, -- s Unix
    derniere  INTEGER NOT NULL,
    PRIMARY KEY (octets, mac)
) WITHOUT ROWID;
CREATE INDEX ipam_adresses_derniere ON ipam_adresses(derniere);

-- Sous-réseaux trouvés (adresse + longueur de préfixe envoyées par les
-- agents). debut et fin : bornes sur 16 octets, pour compter les adresses.
CREATE TABLE ipam_reseaux (
    prefixe  TEXT    PRIMARY KEY, -- forme canonique (192.168.10.0/24)
    debut    BLOB    NOT NULL,
    fin      BLOB    NOT NULL,
    nom      TEXT    NOT NULL DEFAULT '', -- « eth0 de pve1 »
    site     TEXT    NOT NULL DEFAULT '',
    premiere INTEGER NOT NULL,
    derniere INTEGER NOT NULL
) WITHOUT ROWID;

-- Notes écrites à la main (la seule saisie) : « a:<adresse> » ou
-- « r:<préfixe> ». Gardées même si l'adresse n'est plus vue.
CREATE TABLE ipam_notes (
    cle  TEXT    PRIMARY KEY,
    note TEXT    NOT NULL,
    par  TEXT    NOT NULL,
    le   INTEGER NOT NULL
) WITHOUT ROWID;
