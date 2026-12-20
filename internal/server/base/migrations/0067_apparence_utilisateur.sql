-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0067 (demande du 20/12, SPEC § 253) : apparence de l'interface
-- choisie par chaque compte dans « Mon compte » : '' = classique,
-- « ardoise », « sobre » ou « editorial ».
ALTER TABLE utilisateurs ADD COLUMN apparence TEXT NOT NULL DEFAULT '';
