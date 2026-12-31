#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Nouvelle signature des versions, P-384 et ML-DSA (SPEC § 577 et 580). Lancé
# par release.yml, après la signature Ed25519 (essayé par
# cmd/mirador-release/main_test.go) :
#
#   signature-double.sh MIRADOR-RELEASE DOSSIER [CLE_ACTUELLE]
#
# À côté de chaque manifeste du DOSSIER, il écrit le fichier .signatures.json,
# puis le vérifie. Avec CLE_ACTUELLE (fichier de la clé Ed25519), il écrit
# aussi mirador-nouvelle-cle.json : la clé actuelle y annonce la nouvelle.
#
# Secrets, dans l'environnement :
#   MIRADOR_CLE_DOUBLE    : contenu de cle-mirador-double.json (chiffré)
#   MIRADOR_PHRASE_DOUBLE : sa phrase de passe
#   MIRADOR_PHRASE        : phrase de passe de la clé actuelle
# Sans la nouvelle clé : rien n'est fait, la version reste signée en Ed25519.
set -euo pipefail
outil=$1 dossier=$2 actuelle=${3:-}

if [ -z "${MIRADOR_CLE_DOUBLE:-}" ] && [ -z "${MIRADOR_PHRASE_DOUBLE:-}" ]; then
  echo "Secrets MIRADOR_CLE_DOUBLE et MIRADOR_PHRASE_DOUBLE absents : version signée en Ed25519 seulement"
  exit 0
fi
# Un seul des deux : oubli. Une version signée à moitié passerait inaperçue.
if [ -z "${MIRADOR_CLE_DOUBLE:-}" ] || [ -z "${MIRADOR_PHRASE_DOUBLE:-}" ]; then
  echo "::error::Il manque un des deux secrets MIRADOR_CLE_DOUBLE et MIRADOR_PHRASE_DOUBLE"
  exit 1
fi

umask 077
d=$(mktemp -d)
trap 'rm -rf -- "$d"' EXIT
printf '%s' "$MIRADOR_CLE_DOUBLE" > "$d/cle.json"
python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["publique"])' "$d/cle.json" > "$d/cle.publique.txt"
publique=$(cat "$d/cle.publique.txt")

n=0
for manifeste in "$dossier"/*.manifeste.json; do
  binaire=${manifeste%.manifeste.json}
  if [ -f "$binaire" ]; then
    MIRADOR_PHRASE=$MIRADOR_PHRASE_DOUBLE "$outil" signer-double -cle "$d/cle.json" "$manifeste" "$binaire"
    "$outil" verifier -publique "$publique" "$manifeste" "$binaire"
  else # image Docker : son manifeste ne contient que son empreinte
    MIRADOR_PHRASE=$MIRADOR_PHRASE_DOUBLE "$outil" signer-double -cle "$d/cle.json" "$manifeste"
  fi
  n=$((n + 1))
done
[ "$n" -gt 0 ] || { echo "::error::Aucun manifeste à signer dans $dossier"; exit 1; }

if [ -n "$actuelle" ]; then
  "$outil" annoncer-cle -cle "$actuelle" -sortie "$dossier/mirador-nouvelle-cle.json" "$d/cle.publique.txt"
fi
chmod 0644 "$dossier"/*.signatures.json
echo "$n fichier(s) signé(s) avec la nouvelle clé"
