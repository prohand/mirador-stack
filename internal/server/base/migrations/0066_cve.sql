-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0066 (demande du 20/12, SPEC § 248.7) : failles corrigées par
-- les mises à jour de sécurité en attente, lues sur OSV.dev (désactivé par
-- défaut : Réglages › Interface).
--
-- cve_paquets : une ligne par (distribution, paquet source, version
-- installée, nouvelle version). corrigees : identifiants OSV séparés par
-- des espaces (DEBIAN-CVE-2024-0727…) ; vu_le : dernière fois qu'une
-- machine attendait cette mise à jour (ménage après 7 jours).
CREATE TABLE cve_paquets (
	ecosysteme TEXT NOT NULL,
	paquet     TEXT NOT NULL,
	avant      TEXT NOT NULL,
	apres      TEXT NOT NULL,
	corrigees  TEXT NOT NULL DEFAULT '',
	verifie_le INTEGER NOT NULL DEFAULT 0,
	erreur     TEXT NOT NULL DEFAULT '',
	vu_le      INTEGER NOT NULL,
	PRIMARY KEY (ecosysteme, paquet, avant, apres)
) WITHOUT ROWID;

-- cve_gravites : gravité de chaque faille (faible, moyenne, haute,
-- critique ; vide : pas encore évaluée), relue au bout de 7 jours si elle
-- est inconnue, 30 jours sinon.
CREATE TABLE cve_gravites (
	id      TEXT PRIMARY KEY,
	gravite TEXT NOT NULL DEFAULT '',
	score   REAL NOT NULL DEFAULT 0,
	lu_le   INTEGER NOT NULL
) WITHOUT ROWID;
