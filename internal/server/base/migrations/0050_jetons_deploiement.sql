-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0050 (SPEC § 170) : jeton de déploiement, valable pour plusieurs
-- machines (installation en masse : MSI par GPO ou Intune, script).
--
-- utilisations_max : 0 = jeton classique à usage unique ; N > 0 = jeton de
-- déploiement, N machines au plus. Chaque machine qui l'utilise reçoit sa
-- propre ligne « fille » (parent_id = le jeton de déploiement), qui suit
-- ensuite exactement les règles d'un jeton à usage unique.
ALTER TABLE jetons_enrolement ADD COLUMN utilisations_max INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jetons_enrolement ADD COLUMN parent_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX jetons_enrolement_parent ON jetons_enrolement(parent_id);
