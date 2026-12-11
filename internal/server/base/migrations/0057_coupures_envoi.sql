-- SPDX-License-Identifier: GPL-3.0-or-later
-- Coupures d'envoi (SPEC § 195) : périodes sans envoi réussi vues par
-- l'agent, avec leur cause (codes fixes du protocole), envoyées quand la
-- liaison revient. Montrées sur la fiche machine. 30 jours gardés, 100
-- lignes au plus par machine. Heures du serveur (décalage d'horloge de
-- l'agent retiré s'il est connu), en secondes.
CREATE TABLE coupures_envoi (
    id         INTEGER PRIMARY KEY,
    machine_id INTEGER NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    debut      INTEGER NOT NULL,
    fin        INTEGER NOT NULL,
    causes     TEXT    NOT NULL, -- codes séparés par des virgules (dns, delai…)
    http       INTEGER NOT NULL DEFAULT 0, -- dernier code HTTP vu (0 : aucun)
    echecs     INTEGER NOT NULL,
    UNIQUE (machine_id, debut) -- un envoi répété (réponse perdue) n'est pas compté deux fois
);
CREATE INDEX coupures_envoi_fin ON coupures_envoi(fin);
