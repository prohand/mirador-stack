-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0070 (SPEC § 280) : fin de garantie et fin de support d'une
-- machine, saisies par un administrateur (« AAAA-MM-JJ », vide : inconnue).
-- support_fin vide : date trouvée d'après le système, s'il est connu.
-- Suivent un renommage et partent avec la machine (même ligne).
ALTER TABLE machines ADD COLUMN garantie_fin TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN garantie_note TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN support_fin TEXT NOT NULL DEFAULT '';
