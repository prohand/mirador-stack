-- Signatures P-384 et ML-DSA d'une version (SPEC § 578), en JSON ; vide : la
-- version n'a que la signature Ed25519.
ALTER TABLE versions_binaires ADD COLUMN signatures TEXT NOT NULL DEFAULT '';
