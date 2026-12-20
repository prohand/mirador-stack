-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0068 (demande du 20/12, SPEC § 256) : webhooks entrants.
-- D'autres outils (Uptime Kuma, Alertmanager, HetrixTools, tout outil qui
-- envoie du JSON) envoient leurs alertes à mirador. Un message ne
-- fait qu'ouvrir ou fermer une alerte : jamais de commande.

-- Un webhook : son format et son jeton (empreinte SHA-256, jamais en clair).
CREATE TABLE webhooks_entrants (
	id INTEGER PRIMARY KEY,
	nom TEXT NOT NULL UNIQUE,
	format TEXT NOT NULL,                      -- uptime-kuma, alertmanager, hetrixtools, json
	gravite TEXT NOT NULL DEFAULT 'critical',  -- gravité quand le message n'en dit rien
	fin_auto INTEGER NOT NULL DEFAULT 3600,    -- secondes : fin d'une alerte sans message de fin (0 = jamais)
	jeton TEXT NOT NULL UNIQUE,
	actif INTEGER NOT NULL DEFAULT 1,
	cree_le INTEGER NOT NULL,
	cree_par TEXT NOT NULL DEFAULT '',
	recus INTEGER NOT NULL DEFAULT 0,          -- messages acceptés (depuis la création)
	refuses INTEGER NOT NULL DEFAULT 0,        -- messages refusés (illisibles, trop gros)
	dernier_le INTEGER NOT NULL DEFAULT 0      -- dernier message accepté
);

-- Nom d'une source (sonde, client…) → machine du parc, choisi à la main.
CREATE TABLE webhooks_entrants_machines (
	webhook_id INTEGER NOT NULL REFERENCES webhooks_entrants(id) ON DELETE CASCADE,
	source TEXT NOT NULL,
	machine TEXT NOT NULL,                     -- '' : aucune machine (ne pas deviner)
	PRIMARY KEY (webhook_id, source)
);

-- Alertes reçues : ouvertes (ferme_le = 0) ou fermées depuis peu (la série
-- passe à 0 quelques minutes, puis la ligne est effacée).
CREATE TABLE webhooks_entrants_alertes (
	webhook_id INTEGER NOT NULL REFERENCES webhooks_entrants(id) ON DELETE CASCADE,
	cle TEXT NOT NULL,
	titre TEXT NOT NULL,
	source TEXT NOT NULL DEFAULT '',
	gravite TEXT NOT NULL,
	texte TEXT NOT NULL DEFAULT '',
	depuis INTEGER NOT NULL,
	vu_le INTEGER NOT NULL,
	expire_le INTEGER NOT NULL DEFAULT 0,      -- fin automatique (0 = attendre le message de fin)
	ferme_le INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (webhook_id, cle)
);

-- Derniers messages reçus (50 par webhook) : ce qui est arrivé et son effet.
CREATE TABLE webhooks_entrants_recus (
	id INTEGER PRIMARY KEY,
	webhook_id INTEGER NOT NULL REFERENCES webhooks_entrants(id) ON DELETE CASCADE,
	le INTEGER NOT NULL,
	statut INTEGER NOT NULL,                   -- code HTTP rendu
	source TEXT NOT NULL DEFAULT '',
	resume TEXT NOT NULL,
	effet TEXT NOT NULL
);
CREATE INDEX webhooks_entrants_recus_webhook ON webhooks_entrants_recus(webhook_id, id);
