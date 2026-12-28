-- SPDX-License-Identifier: GPL-3.0-or-later
-- Domaines (SPEC § 472) : date d'expiration écrite à la main, « 2027-05-31 » ;
-- sert seulement quand le registre ne la donne pas (.eu, .de…).
ALTER TABLE domaines_notes ADD COLUMN expire TEXT NOT NULL DEFAULT '';
