-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0064 (demande du 20/12, SPEC § 248.1) : notes libres d'une
-- machine (rôle, emplacement, contact, « où trouver le mot de passe BIOS »…).
-- Texte brut, jamais interprété ; 4 000 caractères au plus (vérifié par le
-- serveur). notes_le : dernière modification (secondes Unix), notes_par :
-- compte qui l'a faite. Supprimées avec la machine (même ligne).
ALTER TABLE machines ADD COLUMN notes TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN notes_le INTEGER NOT NULL DEFAULT 0;
ALTER TABLE machines ADD COLUMN notes_par TEXT NOT NULL DEFAULT '';
