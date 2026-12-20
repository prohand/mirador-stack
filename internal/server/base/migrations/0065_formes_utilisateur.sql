-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0065 (demande du 20/12, SPEC § 248.6) : « formes en plus des
-- couleurs » (daltonisme) choisi par chaque compte dans « Mon compte » ;
-- 1 = un signe (✓ ▲ ✕) accompagne chaque état coloré.
ALTER TABLE utilisateurs ADD COLUMN formes INTEGER NOT NULL DEFAULT 0;
