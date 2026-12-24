-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0075 (SPEC § 318) : qui a fait connaître une adresse ou un
-- sous-réseau (machine, ou source commune), pour qu'une seule machine ne
-- prenne pas toute la place. Vide : ligne d'avant, comptée à part.
ALTER TABLE ipam_adresses ADD COLUMN origine TEXT NOT NULL DEFAULT '';
ALTER TABLE ipam_reseaux ADD COLUMN origine TEXT NOT NULL DEFAULT '';
