-- SPDX-License-Identifier: GPL-3.0-or-later
-- Numéros de machine jamais réutilisés (SPEC § 181, revue du 10/12).
-- « machines.id » est un INTEGER PRIMARY KEY sans AUTOINCREMENT : après la
-- suppression de la dernière machine, la suivante reprenait son numéro, et
-- avec lui ce qui restait rangé sous « machine:<id> » (configuration de
-- l'agent avec les secrets du collecteur, modèles, seuils).
--
-- SQLite ne sait pas ajouter AUTOINCREMENT à une table existante, et la
-- recréer ferait jouer les « ON DELETE CASCADE » des tables liées (jetons,
-- équipements, certificats, trafic). On garde donc à part le plus grand
-- numéro jamais donné : le serveur crée chaque machine avec ce numéro + 1,
-- et un déclencheur refuse toute création qui reprendrait un numéro.
CREATE TABLE machines_ids (
    seul    INTEGER PRIMARY KEY CHECK (seul = 1), -- une seule ligne
    dernier INTEGER NOT NULL                      -- plus grand numéro déjà donné
);

-- Départ : le plus grand numéro connu, y compris ceux des réglages restés
-- après une suppression (ils sont retirés par la migration suivante, mais
-- leur numéro n'est jamais redonné).
INSERT INTO machines_ids(seul, dernier) VALUES (1, max(
    coalesce((SELECT max(id) FROM machines), 0),
    coalesce((SELECT max(CAST(substr(cle, 22) AS INTEGER)) FROM reglages
              WHERE cle GLOB 'config_agent:machine:[0-9]*'), 0),
    coalesce((SELECT max(CAST(substr(portee, 9) AS INTEGER)) FROM modeles_attribues
              WHERE portee GLOB 'machine:[0-9]*'), 0),
    coalesce((SELECT max(machine_id) FROM pannes), 0),
    coalesce((SELECT max(machine_id) FROM jetons_enrolement), 0)
));

-- Toute création doit prendre un numéro neuf.
CREATE TRIGGER machines_id_neuf AFTER INSERT ON machines
BEGIN
    SELECT RAISE(ABORT, 'numéro de machine déjà utilisé')
        WHERE NEW.id <= (SELECT dernier FROM machines_ids);
    UPDATE machines_ids SET dernier = NEW.id;
END;

-- Le numéro d'une machine ne change jamais.
CREATE TRIGGER machines_id_fixe BEFORE UPDATE OF id ON machines
    WHEN NEW.id != OLD.id
BEGIN
    SELECT RAISE(ABORT, 'numéro de machine non modifiable');
END;
