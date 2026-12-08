-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0049 (demande du 08/12, SPEC § 167) : valeurs par défaut
-- neutres pour tous les environnements (fuseau du serveur au lieu de
-- « Europe/Paris », pas de pays prérempli, assistant de premier démarrage).
--
-- Une installation qui existe déjà (au moins un compte) ne doit RIEN voir
-- changer : on écrit en base les anciennes valeurs par défaut qui n'y étaient
-- pas encore, et l'assistant est marqué comme fait. Une base neuve n'a aucun
-- compte : rien n'est écrit, les nouveaux défauts s'appliquent.

-- Réglages › Interface : ancien défaut (Europe/Paris, carte vers la France).
INSERT OR IGNORE INTO reglages (cle, valeur, modifie_le, modifie_par)
SELECT 'interface',
       '{"fuseau":"Europe/Paris","theme":"auto","debug_jusqua":0,"geoip":true,"pays_carte":"FR","menu":"gauche","menu_replie":false}',
       CAST(strftime('%s','now') AS INTEGER), 'migration 0049'
WHERE EXISTS (SELECT 1 FROM utilisateurs);

-- Fenêtre des mises à jour des agents : ancien fuseau.
INSERT OR IGNORE INTO reglages (cle, valeur, modifie_le, modifie_par)
SELECT 'maj_fenetre',
       '{"active":false,"debut":"02:00","fin":"05:00","fuseau":"Europe/Paris"}',
       CAST(strftime('%s','now') AS INTEGER), 'migration 0049'
WHERE EXISTS (SELECT 1 FROM utilisateurs);

-- Assistant de premier démarrage : déjà fait pour une installation en service.
INSERT OR IGNORE INTO reglages (cle, valeur, modifie_le, modifie_par)
SELECT 'assistant', '{"fait":true}',
       CAST(strftime('%s','now') AS INTEGER), 'migration 0049'
WHERE EXISTS (SELECT 1 FROM utilisateurs);
