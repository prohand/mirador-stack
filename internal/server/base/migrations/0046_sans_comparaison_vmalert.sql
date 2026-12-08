-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0046 (demande du 08/12, SPEC § 161) : comparaison avec vmalert
-- supprimée (ancienne supervision arrêtée le 24/11). Les écarts gardés et
-- le réglage « comparaison_vmalert » ne servent plus.
DROP INDEX IF EXISTS ecarts_vmalert_fin;
DROP TABLE IF EXISTS ecarts_vmalert;
DELETE FROM reglages WHERE cle = 'comparaison_vmalert';
