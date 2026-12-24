-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0073 (SPEC § 310) : identités de connexion unique retirées quand
-- un compte a été repris en main. Elles ne sont plus liées d'office par leur
-- nom ; la personne peut les lier de nouveau depuis « Mon compte ».
CREATE TABLE oidc_retirees (
    sujet  TEXT    PRIMARY KEY,
    compte TEXT    NOT NULL,
    le     INTEGER NOT NULL
);
