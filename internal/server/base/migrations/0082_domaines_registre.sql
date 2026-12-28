-- SPDX-License-Identifier: GPL-3.0-or-later
-- Domaines (SPEC § 470) : ce que dit le registre en plus de la date (bureau
-- d'enregistrement, verrou de transfert, changements), en JSON ; vide : pas
-- encore lu.
ALTER TABLE domaines ADD COLUMN registre TEXT NOT NULL DEFAULT '';
-- Notes écrites à la main. Table à part : « domaines » suit les sondes, une
-- ligne y disparaît quand la dernière sonde est retirée.
CREATE TABLE domaines_notes (
	nom TEXT PRIMARY KEY,                      -- « example.org »
	prix INTEGER NOT NULL DEFAULT 0,           -- centimes par an ; 0 : pas écrit
	renouvellement TEXT NOT NULL DEFAULT '',   -- auto, manuel ; vide : pas écrit
	responsable TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	par TEXT NOT NULL,
	le INTEGER NOT NULL
) WITHOUT ROWID;
