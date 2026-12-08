-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0047 (demande du 08/12, SPEC § 163) : IPAM étape 2.
--
-- Sous-réseaux : VLAN et plage DHCP lus dans les étendues de Leazone (vides
-- pour un sous-réseau trouvé par les agents seulement).
ALTER TABLE ipam_reseaux ADD COLUMN vlan INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ipam_reseaux ADD COLUMN dhcp_debut TEXT NOT NULL DEFAULT '';
ALTER TABLE ipam_reseaux ADD COLUMN dhcp_fin TEXT NOT NULL DEFAULT '';
-- Adresses : alerte « appareil inconnu » déjà envoyée (s Unix, 0 = non) :
-- une seule notification par adresse et MAC.
ALTER TABLE ipam_adresses ADD COLUMN alerte_le INTEGER NOT NULL DEFAULT 0;
