-- SPDX-License-Identifier: GPL-3.0-or-later
-- Échange de clés de la liaison de chaque agent (SPEC § 575), annoncé avec son
-- battement (en-tête X-Mirador-Echange), ex. « X25519MLKEM768 ». Vide : agent
-- plus ancien, ou liaison sans HTTPS. Écrit avec le battement, rien de plus.
ALTER TABLE machines ADD COLUMN echange_tls TEXT NOT NULL DEFAULT '';
