-- SPDX-License-Identifier: GPL-3.0-or-later
-- Numéro de VLAN saisi à la main sur un sous-réseau trouvé (SPEC § 447) :
-- passe devant celui de Leazone. Un réseau où les serveurs DHCP sont
-- branchés sans étiquette VLAN n'a de numéro nulle part.
CREATE TABLE ipam_vlans (
	prefixe TEXT PRIMARY KEY,
	vlan INTEGER NOT NULL,
	par TEXT NOT NULL,
	le INTEGER NOT NULL
) WITHOUT ROWID;
