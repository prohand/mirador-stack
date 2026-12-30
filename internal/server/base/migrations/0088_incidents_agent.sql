-- SPDX-License-Identifier: GPL-3.0-or-later
-- Erreurs de l'agent et du collecteur (SPEC § 559) : arrêts que personne n'a
-- demandés (cause erreur, machine, inconnu) et tâches relancées seules (cause
-- tache). Envoyées après un battement, montrées sur la fiche machine. 30 jours
-- gardés, 100 lignes au plus par machine. Heures du serveur, en secondes.
CREATE TABLE incidents_agent (
    id         INTEGER PRIMARY KEY,
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    cause      TEXT    NOT NULL,
    le         INTEGER NOT NULL,
    repris     INTEGER NOT NULL DEFAULT 0, -- arrêt : démarrage suivant
    tache      TEXT    NOT NULL DEFAULT '',
    detail     TEXT    NOT NULL DEFAULT '',
    version    TEXT    NOT NULL DEFAULT '',
    UNIQUE (machine_id, cause, le, tache) -- redit à chaque démarrage : compté une fois
);
CREATE INDEX incidents_agent_repris ON incidents_agent(repris);
