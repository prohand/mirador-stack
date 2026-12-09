-- Connexion unique OIDC (SPEC § 177) : identité du fournisseur liée au
-- compte (« émetteur|sujet ») à sa première connexion par ce moyen. Une
-- autre identité ne peut plus ouvrir ce compte.
ALTER TABLE utilisateurs ADD COLUMN oidc_sujet TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX utilisateurs_oidc ON utilisateurs(oidc_sujet) WHERE oidc_sujet != '';
