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

# requete SQL : modifie le MSI. Sous Linux : msibuild. Sous Windows (MSYS2,
# en CI) msibuild ne réécrit pas le fichier (vu le 09/12 : aucune erreur,
# aucun changement) : même requête par Windows Installer lui-même (COM).
requete() {
  if [[ $(uname -o 2>/dev/null) == Msys ]]; then
    MSI_FICHIER=$(cygpath -w "$sortie") MSI_SQL=$1 powershell.exe -NoProfile -NonInteractive -Command \
      '$ErrorActionPreference = "Stop"
       function A($o, $m, $a) { $o.GetType().InvokeMember($m, "InvokeMethod", $null, $o, $a) }
       $i = New-Object -ComObject WindowsInstaller.Installer
       $d = A $i OpenDatabase @($env:MSI_FICHIER, 1)
       $v = A $d OpenView @($env:MSI_SQL)
       A $v Execute $null | Out-Null; A $v Close $null | Out-Null; A $d Commit $null | Out-Null'
  else
    msibuild "$sortie" -q "$1"
  fi
}
# Réinstallation d'une même version (développement : 0.0.0) : elle remplace
# l'ancienne au lieu de s'installer à côté (AllowSameVersionUpgrades, que
# wixl 0.101 ne connaît pas).
requete "INSERT INTO Upgrade (UpgradeCode, VersionMin, VersionMax, Language, Attributes, Remove, ActionProperty) VALUES ('{6F1D2C1E-3A51-4B7E-9D0A-5C2F7E8B9A10}', '$version', '$version', '', 769, '', 'WIX_SAME_VERSION_UPGRADE_DETECTED')"
# wixl ne connaît pas HideTarget : posé ici (0x2000), pour que la ligne de
# commande de l'action (qui contient le jeton) n'aille jamais au journal.
# Propriétés « sûres » : transmises à la partie qui tourne en SYSTEM.
requete "UPDATE CustomAction SET Type = 11282 WHERE Action = 'Configurer'"
requete "UPDATE Property SET Value = 'WIX_DOWNGRADE_DETECTED;WIX_UPGRADE_DETECTED;WIX_SAME_VERSION_UPGRADE_DETECTED;SERVEUR;JETON;NOM;SITE;ENV;CA;PROXY;SANSLOGS;SANSMETRIQUES' WHERE Property = 'SecureCustomProperties'"
# Place des actions : wixl range parfois « Before=InstallFinalize » juste
# après InstallValidate, hors de la transaction (erreur 2762, vue en CI).
# Numéros fixés ici : Retirer avant RemoveFiles (3500), Configurer après
# PublishProduct (6400) et avant InstallFinalize (6600).
# Ancienne version retirée DANS la transaction (wixl la met avant) : si la
# nouvelle échoue, Windows remet l'ancienne (SPEC § 625). Retablir se place
# avant Retirer : il est rejoué après le retour du programme.
requete "UPDATE InstallExecuteSequence SET Sequence = 1501 WHERE Action = 'RemoveExistingProducts'"
requete "UPDATE InstallExecuteSequence SET Sequence = 3440 WHERE Action = 'Retablir'"
requete "UPDATE InstallExecuteSequence SET Sequence = 3450 WHERE Action = 'Retirer'"
requete "UPDATE InstallExecuteSequence SET Sequence = 6500 WHERE Action = 'Configurer'"
# Contrôle : les actions entre InstallInitialize et InstallFinalize.
if command -v msiinfo >/dev/null; then
  # tr : fins de ligne Windows (msiinfo sous MSYS2).
  sequence=$(msiinfo export "$sortie" InstallExecuteSequence | tr -d '\r')
  if ! awk -F'\t' '
    { n = $NF + 0 }
    $1 == "InstallInitialize" { debut = n } $1 == "InstallFinalize" { fin = n }
    $1 == "RemoveFiles" { rf = n } $1 == "Configurer" { c = n } $1 == "Retirer" { r = n }
    $1 == "RemoveExistingProducts" { rep = n } $1 == "ProcessComponents" { pc = n } $1 == "Retablir" { rt = n }
    END { exit !(debut > 0 && debut < rep && rep < pc && pc < rt && rt < r && r < rf && c > debut && c < fin) }' <<<"$sequence"; then
    echo "séquence MSI incorrecte :" >&2
    echo "$sequence" >&2
    exit 1
  fi
fi
echo "MSI $version : $sortie"
