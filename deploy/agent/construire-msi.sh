#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
# construire-msi.sh EXE VERSION SORTIE : paquet MSI de mirador-agent (Windows
# amd64) avec wixl et msibuild (paquets Debian/Ubuntu « wixl » et « msitools »).
# SPEC § 170. Utilisé par le Makefile, le Dockerfile du serveur et la CI.
set -euo pipefail
exe=$1 version=$2 sortie=$3
ici=$(cd "$(dirname "$0")" && pwd)

# Version du MSI : trois nombres (v1.4.2-rc1 → 1.4.2 ; version de
# développement → 0.0.0, réinstallable grâce à AllowSameVersionUpgrades).
version=${version#v}
version=${version%%[-+]*}
[[ $version =~ ^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,5}$ ]] || version=0.0.0

# wixl 0.101 (Debian 12) ne trouve le binaire que par un chemin relatif.
sortie=$(realpath -m "$sortie")
mkdir -p "$(dirname "$sortie")"
cd "$(dirname "$exe")"
wixl -a x64 -D VERSION="$version" -D EXE="$(basename "$exe")" -o "$sortie" "$ici/mirador-agent.wxs"
# Réinstallation d'une même version (développement : 0.0.0) : elle remplace
# l'ancienne au lieu de s'installer à côté (AllowSameVersionUpgrades, que
# wixl 0.101 ne connaît pas).
msibuild "$sortie" -q "INSERT INTO Upgrade (UpgradeCode, VersionMin, VersionMax, Language, Attributes, Remove, ActionProperty) VALUES ('{6F1D2C1E-3A51-4B7E-9D0A-5C2F7E8B9A10}', '$version', '$version', '', 769, '', 'WIX_SAME_VERSION_UPGRADE_DETECTED')"
# wixl ne connaît pas HideTarget : posé ici (0x2000), pour que la ligne de
# commande de l'action (qui contient le jeton) n'aille jamais au journal.
# Propriétés « sûres » : transmises à la partie qui tourne en SYSTEM.
msibuild "$sortie" -q "UPDATE CustomAction SET Type = 11282 WHERE Action = 'Configurer'"
msibuild "$sortie" -q "UPDATE Property SET Value = 'WIX_DOWNGRADE_DETECTED;WIX_UPGRADE_DETECTED;WIX_SAME_VERSION_UPGRADE_DETECTED;SERVEUR;JETON;NOM;SITE;ENV;CA;SANSLOGS;SANSMETRIQUES' WHERE Property = 'SecureCustomProperties'"
# Place des actions : wixl range parfois « Before=InstallFinalize » juste
# après InstallValidate, hors de la transaction (erreur 2762, vue en CI).
# Numéros fixés ici : Retirer avant RemoveFiles (3500), Configurer après
# PublishProduct (6400) et avant InstallFinalize (6600).
msibuild "$sortie" -q "UPDATE InstallExecuteSequence SET Sequence = 3450 WHERE Action = 'Retirer'"
msibuild "$sortie" -q "UPDATE InstallExecuteSequence SET Sequence = 6500 WHERE Action = 'Configurer'"
# Contrôle : les deux actions entre InstallInitialize et InstallFinalize.
if command -v msiinfo >/dev/null; then
  msiinfo export "$sortie" InstallExecuteSequence | awk -F'\t' '
    $1 == "InstallInitialize" { debut = $3 } $1 == "InstallFinalize" { fin = $3 }
    $1 == "RemoveFiles" { rf = $3 } $1 == "Configurer" { c = $3 } $1 == "Retirer" { r = $3 }
    END { if (!(debut < r && r < rf && c > debut && c < fin)) { print "séquence MSI incorrecte" > "/dev/stderr"; exit 1 } }'
fi
echo "MSI $version : $sortie"
