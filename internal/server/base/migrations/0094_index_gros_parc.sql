-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0094 (SPEC § 625) : lectures courtes sur une grosse base.
-- Mesuré sur 1 million de lignes d'audit, 300 000 changements et 51 000
-- alertes : 8 Mo de plus en tout, moins d'une seconde.

-- Dernier export et dernier dossier de reprise (Réglages, Reprise) : toute la
-- table était lue. Seules ces deux actions sont rangées : l'index complet
-- prenait 25 Mo et coûtait une écriture à chaque ligne du journal.
CREATE INDEX audit_dernier ON audit(action, le)
    WHERE action = 'export_configuration' OR action = 'reprise_telechargee';

-- Changements d'un type, les plus récents d'abord (Conteneurs, Cybersécurité).
CREATE INDEX changements_type_le ON changements(type, le);

-- Alertes d'une machine, d'une sonde, d'un conteneur ou d'une application.
-- L'expression doit rester, au caractère près, celle de alertes.ExprMachine
-- et de HistoriqueFiltre (TestMigrationIndexGrosParc). Étiquettes illisibles
-- (jamais écrites par mirador) : vidées, sinon l'index ne se ferait pas.
UPDATE alertes SET etiquettes = '{}' WHERE NOT json_valid(etiquettes);
CREATE INDEX alertes_machine ON alertes(COALESCE(NULLIF(json_extract(etiquettes, '$.instance'), ''), NULLIF(json_extract(etiquettes, '$.host'), ''), json_extract(etiquettes, '$.src_ip')), id);
CREATE INDEX alertes_sonde ON alertes(json_extract(etiquettes, '$.sonde'), id) WHERE json_extract(etiquettes, '$.sonde') IS NOT NULL;
CREATE INDEX alertes_conteneur ON alertes(json_extract(etiquettes, '$.name'), id) WHERE json_extract(etiquettes, '$.name') IS NOT NULL;
CREATE INDEX alertes_service ON alertes(json_extract(etiquettes, '$.service'), id) WHERE json_extract(etiquettes, '$.service') IS NOT NULL;
