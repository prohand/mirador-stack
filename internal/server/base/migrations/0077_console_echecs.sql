-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0077 (SPEC § 350) : connexions ratées à l'interface de mirador,
-- par jour (UTC) et par adresse. Gardées 7 jours, 1 000 adresses par jour au
-- plus. Jamais le nom tapé : c'est parfois un mot de passe.
CREATE TABLE console_echecs (
	jour     INTEGER NOT NULL,
	ip       TEXT NOT NULL,
	n        INTEGER NOT NULL,
	derniere INTEGER NOT NULL,
	PRIMARY KEY (jour, ip)
) WITHOUT ROWID;
