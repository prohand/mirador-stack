-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0052 (SPEC § 176) : périmètre d'un compte « lecture » :
-- « site:a,b » ou « groupe:x » ; vide = tout le parc.
ALTER TABLE utilisateurs ADD COLUMN perimetre TEXT NOT NULL DEFAULT '';
