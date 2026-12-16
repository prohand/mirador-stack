-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0061 (demande du 16/12, SPEC § 229) : type d'un sous-réseau
-- choisi à la main dans l'IPAM (« lan », « dmz » ou « internet »). Absent :
-- automatique (deviné par l'IPAM). Table à part : le choix reste si le
-- ménage efface le sous-réseau et qu'il revient plus tard.
CREATE TABLE ipam_genres (
    prefixe TEXT    PRIMARY KEY, -- forme canonique (2001:db8:1::/64)
    genre   TEXT    NOT NULL,    -- lan, dmz, internet
    par     TEXT    NOT NULL,
    le      INTEGER NOT NULL     -- s Unix
) WITHOUT ROWID;
