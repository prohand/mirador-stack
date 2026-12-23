-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0072 (SPEC § 308) : historique borné par règle et par machine,
-- sans relire toute la table.
CREATE INDEX alertes_regle ON alertes(regle, id) WHERE etat = 'resolue';
