-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0063 (demande du 17/12, SPEC § 236) : page « Sauvegardes ».
-- sauvegarde : la tâche est-elle une sauvegarde ? 0 = d'après son nom et
-- sa source (choix automatique), 1 = oui, -1 = non (choix de l'utilisateur).
-- octets, fichiers : taille et nombre de fichiers du dernier signal curl
-- (paramètres octets= et fichiers=) ; -1 = non donnés.
ALTER TABLE taches ADD COLUMN sauvegarde INTEGER NOT NULL DEFAULT 0;
ALTER TABLE taches ADD COLUMN octets REAL NOT NULL DEFAULT -1;
ALTER TABLE taches ADD COLUMN fichiers INTEGER NOT NULL DEFAULT -1;
