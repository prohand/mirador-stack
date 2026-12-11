-- SPDX-License-Identifier: GPL-3.0-or-later
-- Renouvellement automatique des tokens d'agent (SPEC § 196).
--   expire_le   : fin du délai de grâce d'un token remplacé (0 : aucune) ;
--                 posée quand son remplaçant sert pour la première fois.
--   remplace_id : token neuf remis à l'agent mais pas encore utilisé : id
--                 du token qu'il remplace (0 ensuite, ou pour un token
--                 ordinaire).
ALTER TABLE tokens ADD COLUMN expire_le INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tokens ADD COLUMN remplace_id INTEGER NOT NULL DEFAULT 0;
