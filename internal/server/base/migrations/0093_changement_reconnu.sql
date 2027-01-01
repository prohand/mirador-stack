-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0093 (SPEC § 606).
-- « C'est moi » sur l'alerte d'un changement (compte, droits, fichier, tâche) :
-- qui l'a reconnu. Vide : pas reconnu, l'alerte tient 24 h.
ALTER TABLE changements ADD COLUMN reconnu TEXT NOT NULL DEFAULT '';
