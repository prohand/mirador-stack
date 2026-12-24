-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0074 (SPEC § 316) : date de suppression de chaque nom de machine
-- (et de ses anciens noms). Si le nom resservait, un compte limité à un site
-- ou à un groupe ne voit que ce qui date d'après.
CREATE TABLE noms_supprimes (
    nom TEXT    PRIMARY KEY,
    le  INTEGER NOT NULL -- millisecondes Unix
);
