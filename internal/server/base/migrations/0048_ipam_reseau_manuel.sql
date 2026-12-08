-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0048 (demande du 08/12, SPEC § 165) : sous-réseau (VLAN) créé à
-- la main dans l'IPAM, pour un réseau qu'aucune source ne trouve. Jamais
-- effacé par le ménage de l'historique ; seul un administrateur le supprime.
ALTER TABLE ipam_reseaux ADD COLUMN manuel INTEGER NOT NULL DEFAULT 0;
