#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Vérifie deux choses (SPEC.md § 14) :
#  1. chaque fichier Go porte l'en-tête SPDX GPL-3.0-or-later ;
#  2. chaque dépendance Go COMPILÉE dans un binaire (./cmd/...) figure dans
#     THIRD-PARTY.md (licence relue et
#     compatible GPL-3.0), y compris pour Windows et FreeBSD. Une dépendance absente fait échouer la vérification.
set -euo pipefail
cd "$(dirname "$0")/.."

erreur=0
# Exception : le client Olvid généré depuis Olvid-Bot-Protobuf (AGPL-3.0,
# accord de l'utilisateur du 10/11, SPEC § 17.11) porte l'en-tête AGPL.
OLVID_PB=./internal/server/notif/olvid/pb/
while IFS= read -r f; do
  attendu='^// SPDX-License-Identifier: GPL-3.0-or-later$'
  case "$f" in "$OLVID_PB"*) attendu='^// SPDX-License-Identifier: AGPL-3.0-only$' ;; esac
  if ! head -1 "$f" | grep -q "$attendu"; then
    echo "en-tête SPDX absent : $f"
    erreur=1
  fi
done < <(find . -name '*.go' -not -path './dist/*')

# Modules compilés, système par système : certains ne servent que sous Windows.
# Hors de « < <(…) », où un échec de go list passait pour « rien à vérifier ».
modele='{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}'
modules=$(go list -deps -f "$modele" ./cmd/...)
modules+=$'\n'$(GOOS=windows GOARCH=amd64 go list -deps -f "$modele" ./cmd/mirador-agent ./cmd/mirador-release)
modules+=$'\n'$(GOOS=freebsd GOARCH=amd64 go list -deps -f "$modele" ./cmd/mirador-agent)

while IFS= read -r mod; do
  [ -n "$mod" ] || continue
  if ! grep -q -- "\`$mod\`" THIRD-PARTY.md; then
    echo "dépendance non déclarée dans THIRD-PARTY.md : $mod"
    erreur=1
  fi
done < <(sort -u <<<"$modules")

if [ "$erreur" -ne 0 ]; then
  exit 1
fi
echo "licences : OK"
