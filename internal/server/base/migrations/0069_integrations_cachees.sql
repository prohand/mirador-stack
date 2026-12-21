-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0069 (demande du 21/12, SPEC § 259.4) : cartes de la page
-- Intégrations cachées par chaque compte (avant : une liste pour tout le
-- monde, réglage « integrations_masquees »). Liste JSON des clés des
-- cartes ; '' = aucune.
ALTER TABLE utilisateurs ADD COLUMN integrations_cachees TEXT NOT NULL DEFAULT '';

-- Reprise : chaque administrateur (seuls à voir la page) garde les cartes
-- cachées jusqu'ici ; l'ancien réglage commun est ensuite effacé.
UPDATE utilisateurs SET integrations_cachees = COALESCE((SELECT valeur FROM reglages WHERE cle = 'integrations_masquees'), '')
    WHERE role = 'admin';
DELETE FROM reglages WHERE cle = 'integrations_masquees';
