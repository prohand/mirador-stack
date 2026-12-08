-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0045 (demande du 08/12, SPEC § 159) : langue de l'interface
-- choisie par chaque compte (« fr », « en » ; vide : langue du navigateur).
ALTER TABLE utilisateurs ADD COLUMN langue TEXT NOT NULL DEFAULT '';
