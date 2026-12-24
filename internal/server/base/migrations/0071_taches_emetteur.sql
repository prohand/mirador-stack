-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0071 (SPEC § 307) : machine (agent ou collecteur) qui a envoyé
-- l'exécution. Sert à limiter la place prise par chacune. Vide : lignes
-- d'avant, et tâches « ping ».
ALTER TABLE taches_executions ADD COLUMN emetteur TEXT NOT NULL DEFAULT '';
