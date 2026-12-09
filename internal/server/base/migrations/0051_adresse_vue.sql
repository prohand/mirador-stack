-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0051 (SPEC § 172) : adresse du serveur appelée par la machine
-- (nom d'hôte de la requête, ex. « mirador-ingest.exemple.fr »), vue à la
-- dernière réception. Sert à repérer les agents encore réglés sur une
-- ancienne adresse après un changement. Vide : pas encore vue.
ALTER TABLE machines ADD COLUMN adresse_vue TEXT NOT NULL DEFAULT '';
