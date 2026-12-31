-- SPDX-License-Identifier: GPL-3.0-or-later
-- Nouvelle clé de signature qu'a chaque machine (SPEC § 581), annoncée avec son
-- battement (en-tête X-Mirador-Cle-Double) : empreintes, « aucune » ou
-- « manuelle ». Vide : agent trop ancien. Écrit avec le battement.
ALTER TABLE machines ADD COLUMN cle_double TEXT NOT NULL DEFAULT '';
