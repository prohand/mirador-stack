-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0056 (SPEC § 182, revue de l'interface du 10/12) : vues
-- retenues par le compte, comme le thème. Avant : gardées par le navigateur
-- (localStorage) et appliquées par une redirection après le chargement (la
-- page était construite deux fois). '' = défaut de la page.
--   periode        : période des fiches machine et des tableaux (1h … 30d) ;
--   vue_accueil    : onglet de la vue d'ensemble (resume, ruche) ;
--   vue_conteneurs : vue de la page Conteneurs (projet, liste) ;
--   vue_alertes    : vue de la page Alertes (machine, regle, site, liste).
ALTER TABLE utilisateurs ADD COLUMN periode TEXT NOT NULL DEFAULT '';
ALTER TABLE utilisateurs ADD COLUMN vue_accueil TEXT NOT NULL DEFAULT '';
ALTER TABLE utilisateurs ADD COLUMN vue_conteneurs TEXT NOT NULL DEFAULT '';
ALTER TABLE utilisateurs ADD COLUMN vue_alertes TEXT NOT NULL DEFAULT '';
