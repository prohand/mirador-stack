-- SPDX-License-Identifier: GPL-3.0-or-later
-- Nettoyage des restes de machines supprimées (SPEC § 181, revue du 10/12) :
-- avant, la suppression d'une machine laissait sa configuration d'agent
-- (« config_agent:machine:<id> », avec les secrets chiffrés du collecteur),
-- ses modèles (« machine:<id> ») et ses pannes. Une nouvelle machine qui
-- reprenait le numéro en héritait ; l'export montrait une portée
-- « machine: » sans nom. La suppression les retire désormais elle-même.
DELETE FROM reglages
    WHERE cle GLOB 'config_agent:machine:*'
      AND substr(cle, 22) NOT IN (SELECT CAST(id AS TEXT) FROM machines);
DELETE FROM modeles_attribues
    WHERE portee GLOB 'machine:*'
      AND substr(portee, 9) NOT IN (SELECT CAST(id AS TEXT) FROM machines);
DELETE FROM pannes
    WHERE machine_id NOT IN (SELECT id FROM machines);
