#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# mirador-collector-install.sh — installation de mirador-collector
#
# Le collecteur du LAN (SPEC.md § 23.13) relève les équipements sans agent
# (Synology, UniFi, imprimante…) et envoie au serveur mirador en HTTPS. À
# installer sur une machine Linux du LAN avec systemd (Debian, Ubuntu, Rocky,
# openSUSE, Raspberry Pi OS… ; un LXC suffit) :
#   - utilisateur système « mirador-collector » (sans droits root) ;
#   - binaire dans /var/lib/mirador-collector/bin (lien « current ») ;
#   - configuration dans /etc/mirador-collector ;
#   - unités systemd durcies : collecteur, retour arrière, compagnon des
#     processus (sans réseau, compte « mirador-processus », binaire posé par
#     root dans /usr/local/libexec : le collecteur ne peut pas le remplacer) ;
#   - ping sans droits pour son groupe (net.ipv4.ping_group_range, sondes).
#
# Usage :
#   MIRADOR_JETON=mirador_enrol_… bash mirador-collector-install.sh \
#       --serveur https://mirador.example.org --nom collecteur-lan
#   (script et binaire téléchargés depuis le serveur :
#    curl -fsSL https://…/api/agent/v1/install/collecteur -o mirador-collector-install.sh)
#
# Options :
#   --serveur URL        adresse de mirador-server (https://…)       OBLIGATOIRE
#   --nom NOM            nom du collecteur (celui choisi dans l'interface)
#   --jeton VALEUR       jeton d'enrôlement (« Ajouter un collecteur ») ; mieux :
#                        variable MIRADOR_JETON (invisible dans « ps »)
#   --binaire FICHIER    binaire à installer (sinon téléchargé depuis le serveur,
#                        empreinte vérifiée)
#   --auto-update        mises à jour signées automatiques ; gardé d'un passage à
#                        l'autre (--sans-auto-update pour les couper)
#   --ca FICHIER         autorité de certification interne (PEM) du serveur, en plus
#                        de celles du système ; copiée dans /etc/mirador-collector/ca.pem
#   --proxy URL          proxy HTTP(S) sortant (http://hôte:port, https://, socks5://,
#                        identifiant facultatif), ou « direct » : pour les
#                        téléchargements et pour le collecteur (MIRADOR_PROXY), gardé
#                        d'un passage à l'autre
#   --dhcp               chercher les serveurs DHCP inconnus : toutes les 15 min, un
#                        petit service à part (compte « mirador-dhcp », seul droit :
#                        le port UDP 68) demande qui distribue des adresses sur les
#                        réseaux de cette machine, sans jamais en prendre une ; gardé
#                        d'un passage à l'autre (--sans-dhcp pour le retirer)
#   --cle-publique CLE   clé PUBLIQUE de signature (base64) ; sinon demandée au
#                        serveur à la première installation, puis jamais changée
#   --sans-verification-signature
#                        DÉCONSEILLÉ : installer le binaire téléchargé sans vérifier
#                        sa signature, même si une clé publique est connue (par
#                        défaut, la signature est vérifiée avec openssl 3 avant
#                        tout lancement du binaire ; refus si impossible)
#   --accepter-version-ancienne
#                        accepter un binaire signé PLUS ANCIEN que celui en place
#   --afficher-config    affiche la configuration et les unités, et s'arrête
#   --desinstaller       arrête et supprime mirador-collector
#   --langue fr|en       langue des messages (défaut : français si la langue du
#                        système est le français, anglais sinon)
#
# Rejouable : un second passage garde le token, le nom et les réglages en place,
# y compris ceux ajoutés à la main dans collector.conf (ils sont cités).

set -euo pipefail
export PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
umask 022

# ---------------------------------------------------------------- constantes
UTILISATEUR=mirador-collector
ETC=/etc/mirador-collector
VARLIB=/var/lib/mirador-collector
BIN_DIR=$VARLIB/bin
UNITES=/etc/systemd/system
# Compagnon des processus (SPEC § 120.1) : voit tous les processus, sans
# réseau, sous son propre compte. Binaire à root : remis à jour à chaque
# passage de ce script (pas par la mise à jour automatique du collecteur).
UTILISATEUR_PROC=mirador-processus
BIN_PROC=/usr/local/libexec/mirador-collector-processus
# Recherche des serveurs DHCP (SPEC § 409, option --dhcp) : même binaire à
# root, autre compte, lancé par un timer.
UTILISATEUR_DHCP=mirador-dhcp

BINAIRE=""; SERVEUR=""; NOM=""; JETON=""; CLE_PUBLIQUE=""; MAJ_AUTO=""; MODE=installer; CA=""; PROXY_SORTANT=""; DHCP=""
VERIF_SIGNATURE=oui; VERSION_ANCIENNE=non

# Langue des messages (français ou anglais) : français si la langue du
# système est le français (première valeur non vide de LC_ALL, LC_MESSAGES,
# LANG), anglais sinon. --langue fr|en l'impose ; elle est lue ici, avant les
# autres options, pour que leurs messages d'erreur soient déjà dans la bonne
# langue. (Lancé par sudo ou curl, LANG est souvent vide : anglais.)
LANGUE=en
for _l in "${LC_ALL:-}" "${LC_MESSAGES:-}" "${LANG:-}"; do
  if [ -n "$_l" ]; then
    case "$_l" in fr*) LANGUE=fr ;; esac
    break
  fi
done
_prec=""
for _l in "$@"; do
  if [ "$_prec" = --langue ]; then
    case "$_l" in fr|en) LANGUE=$_l ;; esac
  fi
  _prec=$_l
done
unset _l _prec

# m FR EN : le texte dans la langue choisie (ex. echo "$(m "Bonjour" "Hello")").
m() { if [ "$LANGUE" = fr ]; then printf '%s' "$1"; else printf '%s' "$2"; fi; }
# die / info : un texte en français, suivi de sa traduction anglaise
# (die "texte" "text") ; avec un seul texte, celui-ci est affiché tel quel.
# sous_compte COMMANDE… : lance la commande sous le compte du collecteur, dans une
# session à part. Sans setsid, elle partagerait le terminal de root : un collecteur
# compromis (même compte) aurait pu s'en servir pour y taper des commandes
# (SPEC § 435).
sous_compte() { setsid -w runuser -u "$UTILISATEUR" -- "$@"; }

die()  { local t=${1:-}; [ $# -lt 2 ] || t=$(m "$1" "$2"); echo "$(m "ERREUR :" "ERROR:") $t" >&2; exit 1; }
info() { local t=${1:-}; [ $# -lt 2 ] || t=$(m "$1" "$2"); echo "==> $t"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --serveur)         SERVEUR="${2:-}"; shift 2 ;;
    --nom)             NOM="${2:-}"; shift 2 ;;
    --jeton)           JETON="${2:-}"; shift 2 ;;
    --binaire)         BINAIRE="${2:-}"; shift 2 ;;
    --auto-update)     MAJ_AUTO=oui; shift ;;
    --sans-auto-update) MAJ_AUTO=non; shift ;;
    --dhcp)            DHCP=oui; shift ;;
    --sans-dhcp)       DHCP=non; shift ;;
    --ca)              CA="${2:-}"; shift 2 ;;
    --proxy)           PROXY_SORTANT="${2:-}"; shift 2 ;;
    --cle-publique)    CLE_PUBLIQUE="${2:-}"; shift 2 ;;
    --afficher-config) MODE=afficher; shift ;;
    --desinstaller)    MODE=desinstaller; shift ;;
    --sans-verification-signature) VERIF_SIGNATURE=non; shift ;;
    --accepter-version-ancienne)   VERSION_ANCIENNE=oui; shift ;;
    --langue)          case "${2:-}" in fr|en) LANGUE=$2 ;; *) die "--langue : fr ou en" "--langue: fr or en" ;; esac; shift 2 ;;
    -h|--help)         sed -n '2,/^$/p' "$0"; exit 0 ;;
    *)                 die "option inconnue : $1 (voir --help)" "unknown option: $1 (see --help)" ;;
  esac
done
if [ -z "$JETON" ] && [ -n "${MIRADOR_JETON:-}" ]; then
  JETON=$MIRADOR_JETON
fi
unset MIRADOR_JETON

[ "$(id -u)" -eq 0 ] || die "à lancer en root (sudo)" "must be run as root (sudo)"

# ---------------------------------------------------------------- désinstallation
if [ "$MODE" = desinstaller ]; then
  info "Arrêt et suppression de mirador-collector" "Stopping and removing mirador-collector"
  systemctl disable --now mirador-collector.service mirador-collector-processus.service mirador-collector-dhcp.timer >/dev/null 2>&1 || true
  rm -f "$UNITES/mirador-collector.service" "$UNITES/mirador-collector-retour.service" "$UNITES/mirador-collector-processus.service"
  rm -f "$UNITES/mirador-collector-dhcp.service" "$UNITES/mirador-collector-dhcp.timer"
  rm -f "$BIN_PROC"
  rm -f /etc/sysctl.d/60-mirador-collector-ping.conf
  systemctl daemon-reload
  rm -rf -- "$ETC" "$VARLIB"
  if id "$UTILISATEUR" >/dev/null 2>&1; then userdel "$UTILISATEUR" 2>/dev/null || true; fi
  if id "$UTILISATEUR_PROC" >/dev/null 2>&1; then userdel "$UTILISATEUR_PROC" 2>/dev/null || true; fi
  if id "$UTILISATEUR_DHCP" >/dev/null 2>&1; then userdel "$UTILISATEUR_DHCP" 2>/dev/null || true; fi
  if command -v semanage >/dev/null 2>&1; then semanage fcontext -d "$BIN_DIR(/.*)?" 2>/dev/null || true; fi
  info "Fait. Retirer aussi le collecteur dans l'interface (Machines)." "Done. Also remove the collector in the web interface (Machines)."
  exit 0
fi

# ---------------------------------------------------------------- contrôles
[ -n "$SERVEUR" ] || die "--serveur est obligatoire" "--serveur is required"
echo "$SERVEUR" | grep -Eq '^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?$' || die "--serveur : https://nom[:port] attendu, sans chemin" "--serveur: https://name[:port] expected, without a path"
# Mises à jour automatiques : choix déjà en place gardé (SPEC § 274 ; avant,
# relancer le script les coupait).
if [ -z "$MAJ_AUTO" ] && [ -r "$ETC/collector.conf" ]; then
  MAJ_AUTO=$(sed -n 's/^MIRADOR_MAJ_AUTO=\(oui\|non\)[[:space:]]*$/\1/p' "$ETC/collector.conf" | head -1)
fi
: "${MAJ_AUTO:=non}"
# Recherche des serveurs DHCP : gardée si elle est déjà en place.
if [ -z "$DHCP" ] && [ -e "$UNITES/mirador-collector-dhcp.timer" ]; then DHCP=oui; fi
if [ -z "$NOM" ] && [ -r "$ETC/collector.conf" ]; then
  NOM=$(sed -n 's/^MIRADOR_NOM=//p' "$ETC/collector.conf" | head -1)
fi
[ -n "$NOM" ] || NOM=$(hostname -s 2>/dev/null || true)
# Autorité interne (--ca, SPEC § 169) : gardée d'un passage à l'autre.
if [ -z "$CA" ] && [ -r "$ETC/collector.conf" ]; then
  CA=$(sed -n 's/^MIRADOR_CA=//p' "$ETC/collector.conf" | head -1)
fi
if [ -n "$CA" ]; then
  [ -r "$CA" ] && grep -q -- "-----BEGIN CERTIFICATE-----" "$CA" || die "--ca : « $CA » n'est pas un fichier PEM lisible" "--ca: '$CA' is not a readable PEM file"
fi
# Proxy sortant (--proxy, SPEC § 174) : gardé d'un passage à l'autre ; même
# forme que celle acceptée par le collecteur ; jamais affiché.
if [ -z "$PROXY_SORTANT" ] && [ -r "$ETC/collector.conf" ]; then
  PROXY_SORTANT=$(sed -n 's/^MIRADOR_PROXY=//p' "$ETC/collector.conf" | head -1)
fi
if [ -n "$PROXY_SORTANT" ]; then
  case "$PROXY_SORTANT" in
    direct|aucun|none) ;;
    *) printf '%s' "$PROXY_SORTANT" | grep -Eq '^(https?|socks5)://([^/@[:space:]"]+@)?([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\]):[0-9]{1,5}/?$' \
         || die "--proxy : http://hôte:port (ou https://, socks5://), ou « direct »" "--proxy: http://host:port (or https://, socks5://), or 'direct'" ;;
  esac
fi
echo "$NOM" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$' || die "--nom : lettres, chiffres, . _ - (63 caractères)" "--nom: letters, digits, . _ - only (63 characters)"

# ---------------------------------------------------------------- dossiers du collecteur
# SPEC § 181 (revue du 10/12) : $VARLIB et tout ce qu'il contient appartiennent
# au collecteur. Un collecteur compromis peut y remplacer un fichier ou un
# dossier par un lien symbolique (ex. bin -> /etc/systemd/system,
# token -> /etc/shadow). Root ne suit donc jamais un chemin de ce dossier : il
# refuse les liens, et lit ou crée sous l'identité du collecteur (runuser).

# dossier_sans_lien DOSSIER : refus si DOSSIER est un lien symbolique, ou
# existe sans être un dossier.
dossier_sans_lien() {
  if [ -L "$1" ] || { [ -e "$1" ] && [ ! -d "$1" ]; }; then
    die "$1 : lien symbolique ou pas un dossier : refusé (le collecteur a peut-être été compromis, à examiner)" "$1: symbolic link or not a directory: refused (the collector may have been compromised, check it)"
  fi
}

# lire_collecteur FICHIER : contenu (4 Kio au plus) d'un fichier du
# collecteur, lu SOUS SON IDENTITÉ : un lien vers un fichier de root ne donne
# rien. Vide si le compte ou le fichier n'existe pas.
lire_collecteur() {
  id "$UTILISATEUR" >/dev/null 2>&1 || return 0
  sous_compte head -c 4096 -- "$1" 2>/dev/null || true
}

# secret_collecteur FICHIER : token ou jeton du collecteur (lu par
# lire_collecteur), vide s'il est absent ou mal formé (il part dans un en-tête
# HTTP).
secret_collecteur() {
  local s
  s=$(lire_collecteur "$1" | tr -d '[:space:]')
  if printf '%s' "$s" | grep -Eq '^[A-Za-z0-9_-]{20,256}$'; then printf '%s' "$s"; fi
}
if [ -n "$JETON" ]; then
  echo "$JETON" | grep -Eq '^mirador_enrol_[A-Za-z0-9_-]{20,200}$' || die "jeton d'enrôlement illisible" "unreadable enrolment token"
fi

# config_collecteur : la configuration de ce script, puis les réglages posés à
# la main dans celle en place (REPRIS, calculé plus bas).
config_collecteur() {
  config_collecteur_script
  if [ -n "$REPRIS" ]; then
    printf '\n# Réglages posés à la main, repris de la configuration précédente.\n%s\n' "$REPRIS"
  fi
}

config_collecteur_script() {
  cat <<EOF
# /etc/mirador-collector/collector.conf — généré par mirador-collector-install.sh
# Format CLE=valeur. Une clé inconnue empêche le démarrage (sécurité).
# Le token est dans $VARLIB/token, jamais ici. Les réglages (équipements,
# syslog, SNMP…) viennent de l'interface de Mirador.

MIRADOR_NOM=$NOM
MIRADOR_SERVEUR=$SERVEUR
$([ -n "$CA" ] && echo "MIRADOR_CA=$ETC/ca.pem" || true)
$([ -n "$PROXY_SORTANT" ] && echo "MIRADOR_PROXY=$PROXY_SORTANT" || true)
MIRADOR_FICHIER_TOKEN=$VARLIB/token
MIRADOR_FICHIER_JETON=$VARLIB/jeton
MIRADOR_FICHIER_CLES=$ETC/cles-publiques.txt
MIRADOR_FICHIER_CONFIG_DISTANTE=$VARLIB/config-distante.json
MIRADOR_DOSSIER_BIN=$BIN_DIR
MIRADOR_MAJ_AUTO=$MAJ_AUTO
EOF
}

# reglages_repris ANCIEN EXCLUES < NOUVELLE : réglages « MIRADOR_… » posés à la
# main par l'administrateur dans la configuration ANCIEN et que la NOUVELLE
# (celle de ce script) n'écrit pas : MIRADOR_CHECKS=non, MIRADOR_SONDES=non…
# Avant, relancer le script les effaçait (bug n° 6 du 25/12). Une ligne par
# réglage, la première s'il y en a deux ; jamais une clé d'EXCLUES, ni un
# token ou un jeton.
reglages_repris() {
  if [ ! -r "$1" ]; then cat >/dev/null; return 0; fi # tout lire : « pipefail »
  { cat; echo "= ancien ="; cat -- "$1"; } | awk -v exclues=" $2 " '
    $0 == "= ancien =" { ancien = 1; next }
    { sub(/^[ \t]+/, ""); sub(/[ \t\r]+$/, "") }
    !/^MIRADOR_[A-Z0-9_]+[ \t]*=/ { next }
    { cle = $0; sub(/[ \t]*=.*/, "", cle); valeur = $0; sub(/^[^=]*=[ \t]*/, "", valeur) }
    !ancien { vues[cle] = 1; next }
    cle in vues || cle ~ /TOKEN|JETON/ || index(exclues, " " cle " ") { next }
    { vues[cle] = 1; print cle "=" valeur }
  '
}

# noms_reglages REGLAGES : leurs noms sur une ligne, avec la valeur pour les
# « oui » et « non » seulement (une autre valeur n'est jamais affichée).
noms_reglages() {
  printf '%s\n' "$1" | sed -E 's/^([A-Z0-9_]+)=(oui|non)$/\1:\2/; s/=.*//; s/:/=/' | tr '\n' ' ' | sed 's/ *$//'
}

# cle_inconnue MESSAGE : clé que ce binaire refuse, d'après son message (« clé
# inconnue "MIRADOR_X" »), si elle vient des réglages repris ; vide sinon.
cle_inconnue() {
  inconnue=$(printf '%s\n' "$1" | sed -n 's/.*inconnue "\(MIRADOR_[A-Z0-9_]*\)".*/\1/p' | head -1)
  if [ -n "$inconnue" ] && printf '%s\n' "$REPRIS" | grep -q "^$inconnue="; then echo "$inconnue"; fi
}

# Clés gérées ici autrement (--ca, --proxy ; adresses données par --serveur).
REPRIS=$(config_collecteur_script | reglages_repris "$ETC/collector.conf" "MIRADOR_URL_METRIQUES MIRADOR_URL_LOGS MIRADOR_CA MIRADOR_PROXY")

unite_collecteur() {
  cat <<'EOF'
# mirador-collector — collecteur du LAN (sans root)
[Unit]
Description=mirador-collector (équipements du LAN)
Documentation=https://github.com/prohand/mirador-stack
Wants=network-online.target
After=network-online.target
# Après 5 échecs en 5 minutes (nouvelle version qui ne démarre pas) :
# retour à la version précédente.
StartLimitIntervalSec=300
StartLimitBurst=5
OnFailure=mirador-collector-retour.service

[Service]
User=mirador-collector
Group=mirador-collector
# Ping sans droits (sondes, SPEC § 67) : réglage réappliqué à chaque démarrage
# (« + » : en root, hors du bac à sable ; « - » : sans fichier, rien). Un
# conteneur LXC n'applique pas /etc/sysctl.d au démarrage.
ExecStartPre=-+/usr/sbin/sysctl -q -p /etc/sysctl.d/60-mirador-collector-ping.conf
ExecStart=/var/lib/mirador-collector/bin/current -config /etc/mirador-collector/collector.conf -dossier-bin /var/lib/mirador-collector/bin
Restart=always
RestartSec=10
Environment=GOMEMLIMIT=35MiB

Nice=10
CPUWeight=20
MemoryMax=120M

# Durcissement. Le syslog (partie 4) écoute sur un port > 1024 : aucun droit
# particulier n'est nécessaire.
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=yes
# Dossier de données (écriture) : token, configuration reçue, binaires et
# tampon disque des coupures (tampon/, 20 Mio au plus, SPEC § 100).
ReadWritePaths=/var/lib/mirador-collector
StateDirectory=mirador-collector
StateDirectoryMode=0750
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
ProtectProc=invisible
# Repère du direct pour le compagnon des processus (fichier vide ; le
# compagnon n'en lit que la date).
RuntimeDirectory=mirador-collector
RuntimeDirectoryMode=0755
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RemoveIPC=yes
# AF_NETLINK : lecture des voisins IPv6 (NDP) pour l'IPAM (SPEC § 163).
# Sans droit CAP_NET_ADMIN (CapabilityBoundingSet vide), netlink ne sert
# qu'à lire : aucune route, adresse ni règle ne peut être changée.
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
# Ports d'écoute (revue du 28/11, B15) : le collecteur écoute en TCP
# (syslog TLS) sur le port réglé dans l'interface, de 1024 à 65535 (même
# borne que la vérification de la configuration), et en UDP sur le seul
# port 2055 (NetFlow, SPEC § 146 ; seul port accepté par la configuration).
# Toute autre écoute (autre port UDP, port TCP < 1024) est refusée par le
# noyau.
# Pas de « SocketBindDeny=any » : « any » refuserait aussi le bind explicite
# sur le port 0 (port choisi par le noyau) que fait la bibliothèque SNMP
# (0.0.0.0:0 en UDP, vérifié avec strace) : le SNMP serait cassé. Les ports
# 1 à 65535 en UDP sont refusés, le port 0 reste permis. Le ping (socket
# ICMP) n'est pas concerné. SocketBindAllow l'emporte sur SocketBindDeny :
# udp:2055 seulement (IPv4 et IPv6), rien d'autre. systemd 249 ou plus
# (sinon lignes ignorées).
SocketBindAllow=udp:2055
SocketBindDeny=udp:1-65535
SocketBindDeny=tcp:1-1023
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged
SystemCallErrorNumber=EPERM

[Install]
WantedBy=multi-user.target
EOF
}

unite_retour() {
  cat <<'EOF'
# mirador-collector-retour — remet la version précédente si la nouvelle ne
# démarre pas (OnFailure= de mirador-collector.service). Action locale :
# jamais commandée par le serveur.
[Unit]
Description=mirador-collector : retour à la version précédente
ConditionPathExists=/var/lib/mirador-collector/bin/essai.json

[Service]
Type=oneshot
User=mirador-collector
Group=mirador-collector
ExecStart=/var/lib/mirador-collector/bin/precedent -retour-arriere -dossier-bin /var/lib/mirador-collector/bin -config /etc/mirador-collector/collector.conf
ExecStartPost=+/usr/bin/systemctl reset-failed mirador-collector.service
ExecStartPost=+/usr/bin/systemctl start mirador-collector.service

# Durcissement : celui du collecteur (revue du 28/11, B15), sans aucun
# réseau (le retour arrière ne fait que changer le lien « current »). Les
# deux lignes « + » ci-dessus (systemctl, en root) n'y sont pas soumises.
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/var/lib/mirador-collector
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
ProtectProc=invisible
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RestrictAddressFamilies=AF_UNIX
IPAddressDeny=any
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged
SystemCallErrorNumber=EPERM
EOF
}

unite_processus() {
  cat <<'EOF'
# mirador-collector-processus — compagnon du collecteur : relève les
# processus de la machine (nom, CPU, mémoire, compte ; jamais les lignes de
# commande) pour sa page « Machine » et la « cause probable » des alertes.
# Aucun réseau, aucun token, aucune configuration ; écrit seulement dans
# /run/mirador-processus (lisible par tous, comme « ps »).
[Unit]
Description=mirador-collector : relevé des processus (sans réseau)
Documentation=https://github.com/prohand/mirador-stack

[Service]
User=mirador-processus
Group=mirador-processus
ExecStart=/usr/local/libexec/mirador-collector-processus -processus
Restart=always
RestartSec=10
Environment=GOMEMLIMIT=12MiB
Nice=10
CPUWeight=10
MemoryMax=40M
RuntimeDirectory=mirador-processus
RuntimeDirectoryMode=0755
UMask=0022

# Aucun réseau : ni IPv4/IPv6 (familles refusées), ni adresse permise.
RestrictAddressFamilies=AF_UNIX
IPAddressDeny=any
# Rien du collecteur n'est visible (token, configuration).
InaccessiblePaths=-/var/lib/mirador-collector -/etc/mirador-collector
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RemoveIPC=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged
SystemCallErrorNumber=EPERM

[Install]
WantedBy=multi-user.target
EOF
}

unite_dhcp() {
  cat <<'EOF'
# mirador-collector-dhcp — qui distribue des adresses sur le réseau ? Envoie
# une demande DHCP en diffusion, note qui répond, n'accepte jamais l'adresse
# proposée, et s'arrête (8 s). Lancé toutes les 15 min par son timer. Aucun
# token, aucune configuration ; écrit seulement dans /run/mirador-dhcp.
[Unit]
Description=mirador-collector : recherche des serveurs DHCP
Documentation=https://github.com/prohand/mirador-stack
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
User=mirador-dhcp
Group=mirador-dhcp
ExecStart=/usr/local/libexec/mirador-collector-processus -dhcp
TimeoutStartSec=60
Environment=GOMEMLIMIT=12MiB
Nice=10
CPUWeight=10
MemoryMax=40M
# Le résultat reste lisible par le collecteur entre deux passages.
RuntimeDirectory=mirador-dhcp
RuntimeDirectoryMode=0755
RuntimeDirectoryPreserve=yes
UMask=0022

# Un seul droit : ouvrir un port réservé, et seulement UDP 68 (réponses des
# serveurs DHCP). AF_NETLINK : liste des interfaces.
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
SocketBindAllow=udp:68
SocketBindDeny=any
RestrictAddressFamilies=AF_INET AF_NETLINK
# Rien du collecteur n'est visible (token, configuration).
InaccessiblePaths=-/var/lib/mirador-collector -/etc/mirador-collector
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
ProtectProc=invisible
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RemoveIPC=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged
SystemCallErrorNumber=EPERM
EOF
}

timer_dhcp() {
  cat <<'EOF'
# mirador-collector-dhcp : toutes les 15 min.
[Unit]
Description=mirador-collector : recherche des serveurs DHCP toutes les 15 min

[Timer]
OnActiveSec=5s
OnUnitActiveSec=15min
RandomizedDelaySec=30s
AccuracySec=30s

[Install]
WantedBy=timers.target
EOF
}

if [ "$MODE" = afficher ]; then
  # Mot de passe éventuel du proxy masqué à l'affichage.
  echo "----- $ETC/collector.conf"; config_collecteur | sed -E 's#^(MIRADOR_PROXY=[a-z0-9]+://)[^@/]*@#\1***@#'
  echo "----- mirador-collector.service"; unite_collecteur
  echo "----- mirador-collector-retour.service"; unite_retour
  echo "----- mirador-collector-processus.service"; unite_processus
  if [ "$DHCP" = oui ]; then
    echo "----- mirador-collector-dhcp.service"; unite_dhcp
    echo "----- mirador-collector-dhcp.timer"; timer_dhcp
  fi
  exit 0
fi

# ---------------------------------------------------------------- binaire
# Téléchargé en HTTPS depuis mirador-server avec le jeton (ou le token déjà
# en place), empreinte SHA-256 vérifiée. Le jeton passe par un fichier de
# configuration de curl / wget (dossier root 0700), jamais par la ligne de
# commande (lisible avec « ps »).
umask 077
TELE=$(mktemp -d)
umask 022
ESSAI=""
nettoyer() { # dossiers temporaires, effacés à la sortie du script
  rm -rf -- "$TELE"
  if [ -n "$ESSAI" ]; then rm -rf -- "$ESSAI"; fi
}
trap nettoyer EXIT
# Proxy sortant des téléchargements (--proxy) : dans les fichiers de
# configuration de curl / wget, pas sur la ligne de commande (« ps »).
case "$PROXY_SORTANT" in
  "") : > "$TELE/proxy.curl"; : > "$TELE/proxy.wget" ;;
  direct|aucun|none) printf 'noproxy = "*"\n' > "$TELE/proxy.curl"; printf 'use_proxy = off\n' > "$TELE/proxy.wget" ;;
  *) printf 'proxy = "%s"\n' "$PROXY_SORTANT" > "$TELE/proxy.curl"; printf 'use_proxy = on\nhttps_proxy = %s\n' "$PROXY_SORTANT" > "$TELE/proxy.wget"
     case "$PROXY_SORTANT" in socks5://*) command -v curl >/dev/null 2>&1 || die "--proxy socks5:// : curl est nécessaire" "--proxy socks5://: curl is required" ;; esac ;;
esac
telecharger() { # URL FICHIER ENTETES
  if command -v curl >/dev/null 2>&1; then
    printf 'header = "Authorization: Bearer %s"\n' "$AUTH" > "$TELE/curl.conf"
    curl -fsS --proto =https --tlsv1.2 --retry 3 ${CA:+--cacert "$CA"} -K "$TELE/proxy.curl" -K "$TELE/curl.conf" -D "$3" -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    { printf 'header = Authorization: Bearer %s\n' "$AUTH"; cat "$TELE/proxy.wget"; } > "$TELE/wgetrc"
    WGETRC="$TELE/wgetrc" wget -q --https-only ${CA:+--ca-certificate="$CA"} -S -O "$2" "$1" 2>"$3"
  else
    die "curl ou wget est nécessaire (ou utiliser --binaire)" "curl or wget is required (or use --binaire)"
  fi
}

# ---------------------------------------------------------------- signature du binaire
# Revue de sécurité du 28/11 (M2) : quand une clé PUBLIQUE de signature est
# déjà connue sur cette machine (--cle-publique, ou fichier posé par une
# installation précédente), le binaire téléchargé n'est lancé et installé
# qu'après vérification de son manifeste signé (Ed25519), envoyé par le
# serveur avec lui (en-tête X-Mirador-Manifeste). Un serveur piraté ne peut
# donc plus faire installer, en root, un binaire qui n'a pas été signé sur le
# poste de l'administrateur. Vérification faite par openssl (3.0 ou plus).
# Ces fonctions sont les mêmes dans mirador-agent-install.sh et
# mirador-collector-install.sh (vérifié par deploy/agent/script_test.go).

# valeur_entete FICHIER NOM : valeur du dernier en-tête NOM (en minuscules)
# du fichier d'en-têtes écrit par curl (-D) ou wget (-S).
valeur_entete() {
  tr -d '\r' < "$1" | sed 's/^ *//' | awk -F': ' -v n="$2" 'tolower($1)==n{print $2}' | tail -1
}

# champ_json JSON CLE : valeur d'un champ du manifeste (JSON écrit par
# mirador-server sur une ligne, sans espace) : texte entre guillemets, nombre
# ou true/false. Vide si le champ est absent.
champ_json() {
  printf '%s' "$1" | grep -oE "\"$2\":(\"[^\"]*\"|[a-z0-9]+)" | head -1 | sed -E 's/^"[a-z0-9_]+"://; s/^"(.*)"$/\1/' || true
}

# openssl_recent : openssl 3.0 ou plus est-il là ? (« pkeyutl -rawin »,
# nécessaire pour vérifier une signature Ed25519, n'existe pas avant.)
openssl_recent() {
  local v
  command -v openssl >/dev/null 2>&1 || return 1
  v=$(openssl version 2>/dev/null | awk '$1=="OpenSSL"{print $2}')
  [ "${v%%.*}" -ge 3 ] 2>/dev/null
}

# --- nouvelle signature, P-384 et ML-DSA (SPEC § 577 et 580)
# cle_double_valide CLE : « mirador2: » puis 2 049 octets en base64.
cle_double_valide() {
  local k=${1#mirador2:}
  [ "$k" != "$1" ] && [ "${#k}" -eq 2732 ] && printf '%s' "$k" | grep -Eq '^[A-Za-z0-9+/]+$'
}

# openssl_mldsa : cet openssl sait-il vérifier ML-DSA ? (3.5 ou plus)
openssl_mldsa() { openssl list -public-key-algorithms 2>/dev/null | grep -i 'ML-DSA-65' >/dev/null; }

# verifier_ed25519 MESSAGE SIGNATURE CLES : le fichier MESSAGE est-il signé
# (SIGNATURE en base64) par une des clés Ed25519 (une par ligne, en base64) ?
verifier_ed25519() {
  local dir k ok=1
  printf '%s' "$2" | grep -Eq '^[A-Za-z0-9+/]{86}==$' || return 1
  dir=$(mktemp -d)
  printf '%s' "$2" | base64 -d > "$dir/signature" 2>/dev/null || true
  for k in $3; do
    # Clé publique brute (32 octets) -> format DER lu par openssl : en-tête
    # fixe des clés Ed25519 (RFC 8410), puis la clé.
    { printf '\060\052\060\005\006\003\053\145\160\003\041\000'; printf '%s' "$k" | base64 -d 2>/dev/null; } > "$dir/cle.der" || true
    if openssl pkeyutl -verify -pubin -keyform DER -inkey "$dir/cle.der" -rawin \
         -in "$1" -sigfile "$dir/signature" >/dev/null 2>&1; then
      ok=0
      break
    fi
  done
  rm -rf -- "$dir"
  return "$ok"
}

# verifier_double MESSAGE SUPPLEMENT CLE : les deux signatures du fichier
# MESSAGE (champs p384 et mldsa65 de SUPPLEMENT) sont-elles bonnes ? Avant
# openssl 3.5, seule P-384 peut être vérifiée ici ; l'agent installé, lui,
# exige toujours les deux.
verifier_double() {
  local dir p q ok=1
  cle_double_valide "$3" || return 1
  p=$(champ_json "$2" p384); q=$(champ_json "$2" mldsa65)
  [ -n "$p" ] && [ -n "$q" ] || return 1
  dir=$(mktemp -d)
  printf '%s' "${3#mirador2:}" | base64 -d > "$dir/cle" 2>/dev/null || true
  printf '%s' "$p" | base64 -d > "$dir/p384" 2>/dev/null || true
  printf '%s' "$q" | base64 -d > "$dir/mldsa" 2>/dev/null || true
  # En-têtes DER fixes des clés publiques P-384 (RFC 5480) et ML-DSA-65
  # (RFC 9881), puis les octets de chaque clé.
  { printf '\060\166\060\020\006\007\052\206\110\316\075\002\001\006\005\053\201\004\000\042\003\142\000'; head -c 97 "$dir/cle"; } > "$dir/p384.der"
  { printf '\060\202\007\262\060\013\006\011\140\206\110\001\145\003\004\003\022\003\202\007\241\000'; tail -c +98 "$dir/cle"; } > "$dir/mldsa.der"
  if openssl dgst -sha384 -verify "$dir/p384.der" -keyform DER -signature "$dir/p384" "$1" >/dev/null 2>&1; then
    if ! openssl_mldsa || openssl pkeyutl -verify -pubin -keyform DER -inkey "$dir/mldsa.der" -rawin \
         -in "$1" -sigfile "$dir/mldsa" >/dev/null 2>&1; then
      ok=0
    fi
  fi
  rm -rf -- "$dir"
  return "$ok"
}

# cle_annoncee DOCUMENT CLES : clé double du document « nouvelle clé », s'il
# est signé par une des clés Ed25519 connues (SPEC § 579). Vide sinon.
cle_annoncee() {
  local k f
  k=$(champ_json "$1" cle)
  cle_double_valide "$k" || return 0
  f=$(mktemp)
  printf 'mirador-nouvelle-cle-v1\n%s\n' "$k" > "$f"
  if verifier_ed25519 "$f" "$(champ_json "$1" signature)" "$2"; then printf '%s\n' "$k"; fi
  rm -f -- "$f"
}

# verifier_manifeste ENTETES BINAIRE PRODUIT ARCH CLES [SUPPLEMENT [GARDE [FICHIER]]] : vérifie, SANS lancer
# le binaire :
#   1. la signature du manifeste, avec une des clés publiques (CLES : une
#      par ligne, en base64) ;
#   2. que le manifeste décrit bien CE binaire : produit, architecture,
#      empreinte SHA-256 et taille.
# Les octets signés sont refaits comme Manifeste.MessageSigne() (fichier
# internal/protocole/protocole.go) : une ligne par champ, dans cet ordre :
#   produit, version, architecture, sha256, taille, oui|non (retour
#   autorisé), puis la date de fin du retour arrière si elle existe.
# Nouvelle signature (SPEC § 580), comme l'agent : dès qu'une clé double est
# connue, elle est exigée et Ed25519 ne suffit plus. Elle vient de FICHIER
# (posé par root), sinon du document gardé par le programme (GARDE), sinon de
# celui que le serveur joint à cette version (SUPPLEMENT, avec les deux
# signatures) ; un document n'est cru que s'il est signé par une des CLES.
# Résultat : VERSION_SIGNEE (version du manifeste), RETOUR_SIGNE (oui|non),
# RETOUR_JUSQUA (date Unix, 0 sans date) et CLE_DOUBLE (clé double à écrire
# par root, vide sinon). Arrêt du script sinon.
verifier_manifeste() {
  local entetes=$1 binaire=$2 produit=$3 arch=$4 cles=$5 supplement=${6:-} garde=${7:-} fichier=${8:-}
  local brut json p v a s t r j sig k dir doubles="" ok=non
  CLE_DOUBLE=""
  brut=$(valeur_entete "$entetes" x-mirador-manifeste)
  if [ -z "$brut" ]; then
    if [ "$(valeur_entete "$entetes" x-mirador-signe)" = non ]; then
      die "le serveur n'a qu'un binaire « embarqué » NON SIGNÉ, alors qu'une clé de signature est connue sur cette machine. Publier une version signée (Machines › Mises à jour des agents) puis relancer ; ou, en connaissance de cause, --sans-verification-signature (déconseillé)" "the server only has an 'embedded' UNSIGNED binary, but a signing key is known on this machine. Publish a signed version (Machines › Agent updates) then run again; or, knowing the risk, --sans-verification-signature (not recommended)"
    fi
    die "le serveur n'a pas envoyé de manifeste signé (mirador-server trop ancien ?). Le mettre à jour puis relancer ; ou --sans-verification-signature (déconseillé)" "the server did not send a signed manifest (mirador-server too old?). Update it then run again; or --sans-verification-signature (not recommended)"
  fi
  # (Longueur testée à part : un « {20,4000} » rend grep très lent.)
  [ "${#brut}" -le 4000 ] && printf '%s' "$brut" | grep -Eq '^[A-Za-z0-9+/]+={0,2}$' || die "manifeste signé illisible" "unreadable signed manifest"
  json=$(printf '%s' "$brut" | base64 -d 2>/dev/null | head -c 4096 | tr -d '\n') || die "manifeste signé illisible" "unreadable signed manifest"
  # Un JSON piégé ne peut rien obtenir : ce sont ces MÊMES valeurs qui sont
  # vérifiées par la signature, puis comparées au binaire.
  p=$(champ_json "$json" produit); v=$(champ_json "$json" version)
  a=$(champ_json "$json" architecture); s=$(champ_json "$json" sha256)
  t=$(champ_json "$json" taille); r=$(champ_json "$json" retour_autorise)
  j=$(champ_json "$json" retour_jusqua); sig=$(champ_json "$json" signature)
  [ -n "$p" ] || p=mirador-agent # produit absent : manifeste de l'agent
  echo "$v" | grep -Eq '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$' || die "manifeste : version invalide « $v »" "manifest: invalid version '$v'"
  echo "$s" | grep -Eq '^[0-9a-f]{64}$' || die "manifeste : empreinte invalide" "manifest: invalid fingerprint"
  echo "$t" | grep -Eq '^[0-9]{1,9}$' || die "manifeste : taille invalide" "manifest: invalid size"
  case "$r" in true) r=oui ;; false) r=non ;; *) die "manifeste : champ retour_autorise invalide" "manifest: invalid retour_autorise field" ;; esac
  [ -n "$j" ] || j=0
  echo "$j" | grep -Eq '^[0-9]{1,12}$' || die "manifeste : date de retour invalide" "manifest: invalid rollback date"
  # Octets signés, puis vérification avec les clés connues.
  dir=$(mktemp -d)
  printf '%s\n' "$p" "$v" "$a" "$s" "$t" "$r" > "$dir/message"
  [ "$j" = 0 ] || printf '%s\n' "$j" >> "$dir/message"
  if [ -n "$fichier" ] && [ -s "$fichier" ]; then
    doubles=$(grep -v '^#' "$fichier" | sed '/^$/d' || true)
    for k in $doubles; do cle_double_valide "$k" || die "fichier de clés abîmé : $fichier (le remplacer : --cle-publique)" "damaged key file: $fichier (to replace it: --cle-publique)"; done
  fi
  if [ -z "$doubles" ] && [ -n "$garde" ]; then
    doubles=$(cle_annoncee "$garde" "$cles"); CLE_DOUBLE=$doubles
  fi
  if [ -z "$doubles" ]; then
    k=$(cle_annoncee "$supplement" "$cles")
    if [ -n "$k" ] && verifier_double "$dir/message" "$supplement" "$k"; then doubles=$k; CLE_DOUBLE=$k; fi
  fi
  if [ -z "$doubles" ] && [ -n "$garde" ]; then
    rm -rf -- "$dir"
    die "nouvelle clé de signature gardée sur cette machine, mais illisible : relancer avec --cle-publique" "new signing key kept on this machine, but unreadable: run again with --cle-publique"
  fi
  if [ -n "$doubles" ]; then
    for k in $doubles; do
      if verifier_double "$dir/message" "$supplement" "$k"; then ok=oui; break; fi
    done
    if [ "$ok" = oui ] && ! openssl_mldsa; then
      echo "$(m "    (openssl 3.5 ou plus absent : signature P-384 vérifiée, ML-DSA vérifiée plus tard par le programme)" "    (openssl 3.5 or later missing: P-384 signature verified, ML-DSA checked later by the program)")"
    fi
  elif verifier_ed25519 "$dir/message" "$sig" "$cles"; then
    ok=oui
  fi
  rm -rf -- "$dir"
  if [ "$ok" = non ] && [ -n "$doubles" ]; then
    die "SIGNATURE INVALIDE : cette machine connaît la nouvelle clé, et la version envoyée n'est pas signée avec elle (P-384 et ML-DSA). Rien n'a été installé. (Serveur trop ancien ou piraté, ou clé changée : voir --cle-publique.)" "INVALID SIGNATURE: this machine knows the new key, and the version sent is not signed with it (P-384 and ML-DSA). Nothing was installed. (Server too old or compromised, or key changed: see --cle-publique.)"
  fi
  [ "$ok" = oui ] || die "SIGNATURE INVALIDE : le binaire envoyé par le serveur n'est signé par aucune clé connue de cette machine. Rien n'a été installé. (Serveur piraté, ou clé changée : voir --cle-publique.)" "INVALID SIGNATURE: the binary sent by the server is not signed by any key known to this machine. Nothing was installed. (Server compromised, or key changed: see --cle-publique.)"
  # Le manifeste (authentique) décrit-il bien le fichier reçu ?
  [ "$p" = "$produit" ] || die "manifeste signé d'un autre produit ($p, attendu $produit)" "signed manifest of another product ($p, expected $produit)"
  [ "$a" = "$arch" ] || die "manifeste signé d'une autre architecture ($a, attendu $arch)" "signed manifest of another architecture ($a, expected $arch)"
  [ "$(sha256sum "$binaire" | awk '{print $1}')" = "$s" ] || die "le binaire reçu ne correspond pas au manifeste signé (empreinte)" "the received binary does not match the signed manifest (fingerprint)"
  [ "$(stat -c %s "$binaire")" = "$t" ] || die "le binaire reçu ne correspond pas au manifeste signé (taille)" "the received binary does not match the signed manifest (size)"
  VERSION_SIGNEE=$v; RETOUR_SIGNE=$r; RETOUR_JUSQUA=$j
}

# supplement_signatures PRODUIT SHA256 : signatures P-384 et ML-DSA de ce
# binaire et document « nouvelle clé », si le serveur en a (SPEC § 580).
supplement_signatures() {
  [ "$(valeur_entete "$TELE/entetes" x-mirador-signatures)" = oui ] || return 0
  telecharger "$SERVEUR/api/agent/v1/install/signatures?arch=$ARCH&produit=$1&sha256=$2" "$TELE/signatures" "$TELE/entetes-signatures" || return 1
  head -c 16384 "$TELE/signatures" | tr -d '\n'
}

# version_plus_ancienne A B : A est-elle strictement plus ancienne que B ?
# (versions 1.2.3 ; sinon : non)
version_plus_ancienne() {
  echo "$1" | grep -Eq '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$' || return 1
  echo "$2" | grep -Eq '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$' || return 1
  [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -1)" = "$1" ]
}

# plus_recente A B : la plus récente des versions 1.2.3 valables parmi A et B
# (vide si aucune ne l'est).
plus_recente() {
  if version_plus_ancienne "$1" "$2"; then
    echo "$2"
  elif echo "$1" | grep -Eq '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$'; then
    echo "$1"
  elif echo "$2" | grep -Eq '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$'; then
    echo "$2"
  fi
}

# Clés publiques DÉJÀ connues sur cette machine : --cle-publique, sinon le
# fichier posé par une installation précédente. (À la toute première
# installation sans --cle-publique, la clé vient du serveur lui-même : elle
# ne prouverait rien sur son binaire, la vérification n'a donc pas lieu.)
FICHIER_CLES="$ETC/cles-publiques.txt"
FICHIER_DOUBLES="$ETC/cles-publiques-v2.txt" # écrit seulement par ce script (SPEC § 580)
cle_valide() { echo "$1" | grep -Eq '^[A-Za-z0-9+/]{43}=$' && [ "$(printf '%s' "$1" | base64 -d 2>/dev/null | wc -c)" -eq 32 ]; }
CLES_CONNUES=""
if [ -n "$CLE_PUBLIQUE" ]; then
  CLES_CONNUES=$(echo "$CLE_PUBLIQUE" | tr ', ' '\n\n' | sed '/^$/d')
  for k in $CLES_CONNUES; do cle_valide "$k" || die "clé publique invalide : $k" "invalid public key: $k"; done
elif [ -s "$FICHIER_CLES" ]; then
  CLES_CONNUES=$(grep -v '^#' "$FICHIER_CLES" | sed '/^$/d' || true)
fi
SIGNATURE_VERIFIEE=non; VERSION_SIGNEE=""; RETOUR_SIGNE=non; RETOUR_JUSQUA=0; CLE_DOUBLE=""

AUTH="$JETON"
# Le token en place est un fichier du collecteur : jamais lu par root (un lien
# token -> /etc/shadow l'enverrait au serveur), mais sous son identité
# (secret_collecteur, SPEC § 181 (revue du 10/12)).
if [ -z "$AUTH" ]; then
  AUTH=$(secret_collecteur "$VARLIB/token")
fi
if [ -z "$BINAIRE" ]; then
  [ -n "$AUTH" ] || die "jeton d'enrôlement absent (MIRADOR_JETON=… ou --jeton), ou --binaire" "enrolment token missing (MIRADOR_JETON=… or --jeton), or --binaire"
  case "$(uname -m)" in
    x86_64|amd64)  ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
    armv7l|armv7*|armv8l) ARCH=arm ;; # ARMv7 32 bits (Raspberry Pi en 32 bits, SPEC § 169)
    *) die "architecture $(uname -m) non prise en charge (amd64, arm64 ou armv7)" "architecture $(uname -m) not supported (amd64, arm64 or armv7)" ;;
  esac
  info "Téléchargement de mirador-collector ($ARCH) depuis $SERVEUR" "Downloading mirador-collector ($ARCH) from $SERVEUR"
  telecharger "$SERVEUR/api/agent/v1/install/binary?arch=$ARCH&produit=mirador-collector" "$TELE/mirador-collector" "$TELE/entetes" \
    || die "téléchargement impossible : jeton expiré ou déjà utilisé, ou adresse de cette machine pas autorisée dans nginx" "download failed: enrolment token expired or already used, or the address of this machine is not allowed in nginx"
  ATTENDU=$(valeur_entete "$TELE/entetes" x-mirador-sha256)
  OBTENU=$(sha256sum "$TELE/mirador-collector" | awk '{print $1}')
  [ -n "$ATTENDU" ] && [ "$ATTENDU" = "$OBTENU" ] || die "empreinte du binaire téléchargé fausse (attendu ${ATTENDU:-?}, obtenu $OBTENU)" "wrong fingerprint for the downloaded binary (expected ${ATTENDU:-?}, got $OBTENU)"
  # Signature : vérifiée AVANT tout lancement du binaire.
  if [ -n "$CLES_CONNUES" ] && [ "$VERIF_SIGNATURE" = oui ]; then
    openssl_recent || die "openssl 3.0 ou plus est nécessaire pour vérifier la signature du binaire (ici : $(openssl version 2>/dev/null || echo 'openssl absent')). Installer openssl 3 (Debian 12, Ubuntu 22.04 ou plus récents), ou, en connaissance de cause, --sans-verification-signature (déconseillé)" "openssl 3.0 or later is required to check the binary signature (here: $(openssl version 2>/dev/null || echo 'openssl missing')). Install openssl 3 (Debian 12, Ubuntu 22.04 or later), or, knowing the risk, --sans-verification-signature (not recommended)"
    SUPPLEMENT=$(supplement_signatures mirador-collector "$OBTENU") || die "signatures de cette version pas reçues : relancer le script" "signatures of this version not received: run the script again"
    GARDE=""; FICHIER_CONNU=""
    if [ -z "$CLE_PUBLIQUE" ]; then # --cle-publique : la clé d'avant ne compte plus
      FICHIER_CONNU=$FICHIER_DOUBLES
      # Fichier du programme : lu sous son identité, jamais par root.
      GARDE=$(sous_compte head -c 4096 -- "$BIN_DIR/nouvelle-cle.json" 2>/dev/null | tr -d '\n' || true)
    fi
    verifier_manifeste "$TELE/entetes" "$TELE/mirador-collector" mirador-collector "$ARCH" "$CLES_CONNUES" "$SUPPLEMENT" "$GARDE" "$FICHIER_CONNU"
    SIGNATURE_VERIFIEE=oui
    info "Signature du binaire vérifiée (version $VERSION_SIGNEE)" "Binary signature verified (version $VERSION_SIGNEE)"
  elif [ -n "$CLES_CONNUES" ]; then
    echo "$(m "ATTENTION : signature du binaire NON vérifiée (--sans-verification-signature)." "WARNING: binary signature NOT verified (--sans-verification-signature).")"
  fi
  BINAIRE="$TELE/mirador-collector"
else
  [ -f "$BINAIRE" ] || die "binaire introuvable : $BINAIRE" "binary not found: $BINAIRE"
  cp -- "$BINAIRE" "$TELE/mirador-collector"
  BINAIRE="$TELE/mirador-collector"
  if [ -n "$CLES_CONNUES" ] && [ "$VERIF_SIGNATURE" = oui ]; then
    echo "$(m "    (binaire local donné par --binaire : signature non vérifiée, c'est votre fichier)" "    (local binary given with --binaire: signature not verified, it is your own file)")"
  fi
fi
chmod 0755 "$BINAIRE"

# ---------------------------------------------------------------- utilisateur et dossiers
info "Utilisateur système $UTILISATEUR" "System user $UTILISATEUR"
if ! id "$UTILISATEUR" >/dev/null 2>&1; then
  useradd --system --no-create-home --home-dir "$VARLIB" --shell /usr/sbin/nologin "$UTILISATEUR"
fi
install -d -o root -g "$UTILISATEUR" -m 0750 "$ETC"
if [ -n "$CA" ] && [ "$CA" != "$ETC/ca.pem" ]; then
  install -o root -g root -m 0644 "$CA" "$ETC/ca.pem" # public : le collecteur le lit
  CA=$ETC/ca.pem
fi
if ! id "$UTILISATEUR_PROC" >/dev/null 2>&1; then
  useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$UTILISATEUR_PROC"
fi
if [ "$DHCP" = oui ] && ! id "$UTILISATEUR_DHCP" >/dev/null 2>&1; then
  useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$UTILISATEUR_DHCP"
fi

# ---------------------------------------------------------------- version du binaire
# Lancé SOUS LE COMPTE du collecteur, jamais en root (revue du 28/11), et
# seulement après la vérification de signature. Copie à root dans un dossier
# lisible par lui (celui du téléchargement est réservé à root).
ESSAI=$(mktemp -d)
chmod 0755 "$ESSAI"
install -o root -g root -m 0755 "$BINAIRE" "$ESSAI/mirador-collector"
VERSION=$(sous_compte timeout 30 "$ESSAI/mirador-collector" -version 2>/dev/null | awk '$1=="mirador-collector"{print $2}') || true
[ -n "$VERSION" ] || die "ce n'est pas mirador-collector, ou il ne se lance pas (cette machine : $(uname -m))" "this is not mirador-collector, or it does not start (this machine: $(uname -m))"
echo "$VERSION" | grep -Eq '^[A-Za-z0-9._-]{1,40}$' || die "version illisible : $VERSION" "unreadable version: $VERSION"
if [ "$SIGNATURE_VERIFIEE" = oui ]; then
  [ "$VERSION" = "$VERSION_SIGNEE" ] || die "le binaire annonce la version $VERSION, son manifeste signé la version $VERSION_SIGNEE : refusé" "the binary reports version $VERSION, its signed manifest version $VERSION_SIGNEE: refused"
  # Pas de retour vers une version plus ancienne que celle en place, sauf
  # retour arrière signé encore valable, ou --accepter-version-ancienne.
  # Version en place : celle du compagnon ($BIN_PROC, copie root du même
  # binaire, remise à jour à chaque passage de ce script), lancé sous le
  # compte du collecteur comme plus haut. Le lien bin/current est choisi par
  # le collecteur : compromis, il y mettrait « mirador-collector-0.0.1 » pour
  # faire accepter une vieille version. Il ne sert donc qu'à RELEVER le seuil
  # (plus_recente : suit les mises à jour automatiques) ; au pire,
  # l'installation est refusée, jamais une version plus ancienne que le
  # compagnon acceptée (SPEC § 181 (revue du 10/12)).
  EN_PLACE=""
  if [ -f "$BIN_PROC" ]; then
    EN_PLACE=$(sous_compte timeout 30 "$BIN_PROC" -version 2>/dev/null | awk '$1=="mirador-collector"{print $2; exit}' || true)
  fi
  LIEN_COLL=""
  if [ -d "$BIN_DIR" ] && [ ! -L "$BIN_DIR" ]; then
    LIEN_COLL=$(sous_compte readlink -- "$BIN_DIR/current" 2>/dev/null | sed -n '1s/^mirador-collector-//p' || true)
  fi
  EN_PLACE=$(plus_recente "$EN_PLACE" "$LIEN_COLL")
  if [ "$VERSION_ANCIENNE" = non ] && version_plus_ancienne "$VERSION" "$EN_PLACE"; then
    if [ "$RETOUR_SIGNE" = oui ] && [ "$RETOUR_JUSQUA" -gt "$(date +%s)" ]; then
      info "Retour à la version $VERSION (retour arrière signé)" "Going back to version $VERSION (signed rollback)"
    else
      die "le serveur envoie la version $VERSION, plus ancienne que celle en place ($EN_PLACE) : refusé. Si c'est voulu : --accepter-version-ancienne" "the server sends version $VERSION, older than the installed one ($EN_PLACE): refused. If this is intended: --accepter-version-ancienne"
    fi
  fi
fi

# ---------------------------------------------------------------- ping sans droits
# Sondes ping (SPEC § 48, § 67) : le collecteur, sans droits, ouvre un socket
# ICMP « datagramme ». Le noyau ne l'accepte que pour les groupes de
# net.ipv4.ping_group_range ; souvent vide (« 1 0 ») dans un conteneur LXC.
# La plage est élargie au groupe du collecteur, jamais réduite ; gardée dans
# /etc/sysctl.d et réappliquée au démarrage du collecteur (unité).
FICHIER_PING=/etc/sysctl.d/60-mirador-collector-ping.conf
GID_COLL=$(id -g "$UTILISATEUR")
PLAGE=$(sysctl -n net.ipv4.ping_group_range 2>/dev/null | tr -s ' \t' ' ' || true)
BAS=${PLAGE%% *}; HAUT=${PLAGE##* }
if [ -n "$PLAGE" ] && [ "$BAS" -le "$GID_COLL" ] && [ "$GID_COLL" -le "$HAUT" ]; then
  info "Ping sans droits déjà permis au groupe $UTILISATEUR ($PLAGE)" "Unprivileged ping already allowed for group $UTILISATEUR ($PLAGE)"
elif [ -n "$PLAGE" ]; then
  if [ "$BAS" -gt "$HAUT" ]; then
    BAS=$GID_COLL; HAUT=$GID_COLL # plage vide : le seul groupe du collecteur
  else
    if [ "$GID_COLL" -lt "$BAS" ]; then BAS=$GID_COLL; fi
    if [ "$GID_COLL" -gt "$HAUT" ]; then HAUT=$GID_COLL; fi
  fi
  { echo "# mirador-collector : ping sans droits pour le groupe $UTILISATEUR (sondes ping)"
    echo "net.ipv4.ping_group_range = $BAS $HAUT"; } > "$FICHIER_PING"
  chmod 0644 "$FICHIER_PING"
  if sysctl -q -p "$FICHIER_PING"; then
    info "Ping sans droits permis au groupe $UTILISATEUR (net.ipv4.ping_group_range = $BAS $HAUT)" "Unprivileged ping allowed for group $UTILISATEUR (net.ipv4.ping_group_range = $BAS $HAUT)"
  else
    echo "$(m "ATTENTION : réglage net.ipv4.ping_group_range refusé : les sondes ping de ce collecteur échoueront." "WARNING: net.ipv4.ping_group_range setting refused: the ping probes of this collector will fail.")"
  fi
fi
# $VARLIB (dans /var/lib, à root : le collecteur ne peut pas le remplacer) :
# jamais un lien. bin, à l'intérieur, appartient au collecteur : créé et réglé
# SOUS SON IDENTITÉ, jamais par « install -d » en root, qui suivrait un lien
# bin -> /etc/systemd/system et donnerait sa cible au collecteur (SPEC § 181
# (revue du 10/12)).
dossier_sans_lien "$VARLIB"
install -d -o "$UTILISATEUR" -g "$UTILISATEUR" -m 0750 "$VARLIB"
dossier_sans_lien "$BIN_DIR"
sous_compte sh -c 'if [ ! -d "$1" ]; then mkdir -m 0750 -- "$1"; fi && chmod 0750 -- "$1"' sh "$BIN_DIR" \
  || die "dossier $BIN_DIR inutilisable par $UTILISATEUR" "folder $BIN_DIR not usable by $UTILISATEUR"
dossier_sans_lien "$BIN_DIR"

# Écritures dans les dossiers du collecteur : SOUS SON IDENTITÉ (runuser), un
# lien posé par un collecteur compromis ne peut toucher que ses fichiers.
ecrire_collecteur() { # FICHIER MODE < contenu
  sous_compte sh -c 'umask 077; rm -f -- "$1.tmp" && cat > "$1.tmp" && chmod "$2" "$1.tmp" && mv -f -- "$1.tmp" "$1"' sh "$1" "$2"
}

info "Binaire $VERSION" "Binary $VERSION"
# Mise à jour automatique encore à l'essai (10 min) : oubliée. Sinon le
# collecteur, en la confirmant ou en l'annulant, reviendrait sur la version
# posée ici (bug n° 8 du 25/12).
sous_compte rm -f -- "$BIN_DIR/essai.json"
ecrire_collecteur "$BIN_DIR/mirador-collector-$VERSION" 0755 < "$BINAIRE" || die "copie du binaire impossible" "cannot copy the binary"
sous_compte sh -c 'ln -sfn "$1" "$2/current.nouveau" && mv -Tf "$2/current.nouveau" "$2/current"' \
  sh "mirador-collector-$VERSION" "$BIN_DIR" || die "lien current impossible" "cannot create the current link"

# Compagnon : copie à root, jamais dans les dossiers du collecteur.
install -d -o root -g root -m 0755 "$(dirname "$BIN_PROC")"
install -o root -g root -m 0755 "$BINAIRE" "$BIN_PROC.nouveau" && mv -f "$BIN_PROC.nouveau" "$BIN_PROC" \
  || die "copie du compagnon des processus impossible" "cannot copy the process companion"

# SELinux (Rocky, Alma, RHEL, Fedora ; SPEC § 169) : systemd refuse de lancer
# un binaire étiqueté var_lib_t. Le dossier des binaires est étiqueté bin_t
# (une mise à jour prend l'étiquette du dossier). Règle durable avec semanage,
# sinon chcon.
if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled; then
  dossier_sans_lien "$BIN_DIR" # restorecon / chcon : jamais à travers un lien
  if command -v semanage >/dev/null 2>&1; then
    semanage fcontext -a -t bin_t "$BIN_DIR(/.*)?" 2>/dev/null || semanage fcontext -m -t bin_t "$BIN_DIR(/.*)?"
    restorecon -R "$BIN_DIR" "$BIN_PROC"
  else
    chcon -R -t bin_t "$BIN_DIR" || die "SELinux : étiquette bin_t impossible (installer policycoreutils-python-utils)" "SELinux: cannot set the bin_t label (install policycoreutils-python-utils)"
  fi
fi

if [ -n "$JETON" ]; then
  if [ -n "$(secret_collecteur "$VARLIB/token")" ]; then
    info "Token déjà présent : jeton ignoré (collecteur déjà enrôlé)" "Token already present: enrolment token ignored (collector already enrolled)"
  else
    printf '%s\n' "$JETON" | ecrire_collecteur "$VARLIB/jeton" 0600 || die "écriture du jeton impossible" "cannot write the enrolment token"
  fi
fi

# ---------------------------------------------------------------- clés de signature
# Clés PUBLIQUES qui vérifient les mises à jour : fichier root 0644, jamais
# modifiable par le collecteur ni par le serveur ; posées une fois.
# (FICHIER_CLES et cle_valide : définis plus haut, section « binaire ».)
empreinte_cle() { printf '%s' "$1" | base64 -d | sha256sum | cut -c1-16; }
# poser_cle_double : nouvelle clé vérifiée plus haut, dans un fichier de root.
poser_cle_double() {
  [ -n "$CLE_DOUBLE" ] || return 0
  { echo "# Clé PUBLIQUE de signature (P-384 et ML-DSA), vérifiée par root (SPEC § 579)"; echo "$CLE_DOUBLE"; } > "$FICHIER_DOUBLES.tmp"
  chown root:root "$FICHIER_DOUBLES.tmp"; chmod 0644 "$FICHIER_DOUBLES.tmp"
  mv -f "$FICHIER_DOUBLES.tmp" "$FICHIER_DOUBLES"
  info "Nouvelle clé de signature posée (P-384 et ML-DSA), empreinte $(empreinte_cle "${CLE_DOUBLE#mirador2:}")" "New signing key installed (P-384 and ML-DSA), fingerprint $(empreinte_cle "${CLE_DOUBLE#mirador2:}")"
}
CLES=""; ORIGINE=""
if [ -n "$CLE_PUBLIQUE" ]; then
  CLES=$(echo "$CLE_PUBLIQUE" | tr ', ' '\n\n' | sed '/^$/d'); ORIGINE="option --cle-publique"
elif [ ! -s "$FICHIER_CLES" ]; then
  if command -v curl >/dev/null 2>&1; then
    CLES=$(curl -fsS --proto =https --tlsv1.2 --retry 3 ${CA:+--cacert "$CA"} -K "$TELE/proxy.curl" "$SERVEUR/api/agent/v1/cles" 2>/dev/null | head -c 1024 | tr -d '\r' | sed '/^$/d' || true)
  else
    CLES=$(WGETRC="$TELE/proxy.wget" wget -q --https-only ${CA:+--ca-certificate="$CA"} -O - "$SERVEUR/api/agent/v1/cles" 2>/dev/null | head -c 1024 | tr -d '\r' | sed '/^$/d' || true)
  fi
  ORIGINE="serveur $SERVEUR"
fi
if [ -n "$ORIGINE" ]; then
  if [ -z "$CLES" ]; then
    echo "$(m "ATTENTION : aucune clé publique de signature : le collecteur refusera toute mise à jour." "WARNING: no public signing key: the collector will refuse all updates.")"
  else
    [ "$(echo "$CLES" | wc -l)" -le 2 ] || die "deux clés publiques au plus" "two public keys at most"
    for k in $CLES; do cle_valide "$k" || die "clé publique invalide : $k" "invalid public key: $k"; done
    { echo "# Clés PUBLIQUES de signature des versions de Mirador ($ORIGINE)"; echo "$CLES"; } > "$FICHIER_CLES.tmp"
    chown root:root "$FICHIER_CLES.tmp"; chmod 0644 "$FICHIER_CLES.tmp"
    mv -f "$FICHIER_CLES.tmp" "$FICHIER_CLES"
    # Clé changée à la main : la clé double annoncée par l'ancienne ne vaut plus
    # (SPEC § 579), sinon le collecteur refuserait toutes les versions.
    rm -f "$FICHIER_DOUBLES"
    sous_compte rm -f -- "$BIN_DIR/nouvelle-cle.json"
    info "Clé de signature posée ($ORIGINE)" "Signing key installed ($ORIGINE)"
  fi
fi
poser_cle_double

# ---------------------------------------------------------------- configuration
umask 027
info "Vérification de la configuration (en tant que $UTILISATEUR)" "Checking the configuration (as $UTILISATEUR)"
# Depuis la copie root du binaire ($ESSAI, à root), jamais bin/current : un
# collecteur compromis pourrait réécrire ce dernier (SPEC § 181 (revue du
# 10/12)). Même contenu.
# La nouvelle configuration ne remplace l'ancienne qu'une fois acceptée. Un
# réglage repris que cette version ne connaît pas est retiré (et cité) : une
# clé inconnue empêche le démarrage.
while :; do
  config_collecteur > "$ETC/collector.conf.tmp"
  chown root:"$UTILISATEUR" "$ETC/collector.conf.tmp"; chmod 0640 "$ETC/collector.conf.tmp"
  if sortie=$(sous_compte "$ESSAI/mirador-collector" -verifier -config "$ETC/collector.conf.tmp" 2>&1); then
    printf '%s\n' "$sortie"
    break
  fi
  k=$(cle_inconnue "$sortie")
  if [ -z "$k" ]; then
    printf '%s\n' "$sortie" >&2
    rm -f -- "$ETC/collector.conf.tmp"
    die "configuration refusée (voir le message ci-dessus)" "configuration refused (see the message above)"
  fi
  REPRIS=$(printf '%s\n' "$REPRIS" | grep -v "^$k=" || true)
  echo "$(m "ATTENTION : $k, inconnu de la version $VERSION, n'est pas repris." "WARNING: $k is unknown to version $VERSION and is not kept.")"
done
mv -f "$ETC/collector.conf.tmp" "$ETC/collector.conf"
umask 022
if [ -n "$REPRIS" ]; then
  info "Réglages posés à la main, repris : $(noms_reglages "$REPRIS")" "Settings made by hand, kept: $(noms_reglages "$REPRIS")"
fi

# ---------------------------------------------------------------- unités systemd
info "Unités systemd" "systemd units"
unite_collecteur > "$UNITES/mirador-collector.service"
unite_retour     > "$UNITES/mirador-collector-retour.service"
unite_processus  > "$UNITES/mirador-collector-processus.service"
if [ "$DHCP" = oui ]; then
  unite_dhcp > "$UNITES/mirador-collector-dhcp.service"
  timer_dhcp > "$UNITES/mirador-collector-dhcp.timer"
  chmod 0644 "$UNITES/mirador-collector-dhcp.timer"
elif [ -e "$UNITES/mirador-collector-dhcp.timer" ]; then # --sans-dhcp
  systemctl disable --now mirador-collector-dhcp.timer >/dev/null 2>&1 || true
  systemctl stop mirador-collector-dhcp.service >/dev/null 2>&1 || true
  rm -f "$UNITES/mirador-collector-dhcp.service" "$UNITES/mirador-collector-dhcp.timer"
  rm -rf /run/mirador-dhcp
  if id "$UTILISATEUR_DHCP" >/dev/null 2>&1; then userdel "$UTILISATEUR_DHCP" 2>/dev/null || true; fi
  info "Recherche des serveurs DHCP retirée" "DHCP server search removed"
fi
chmod 0644 "$UNITES"/mirador-collector*.service
systemctl daemon-reload
if [ "$DHCP" = oui ]; then
  systemctl enable mirador-collector-dhcp.timer >/dev/null
  systemctl restart mirador-collector-dhcp.timer
  info "Recherche des serveurs DHCP toutes les 15 min (résultat dans l'interface : IPAM)" "DHCP server search every 15 min (result in the web interface: IPAM)"
fi
systemctl enable mirador-collector.service mirador-collector-processus.service >/dev/null
systemctl reset-failed mirador-collector.service mirador-collector-processus.service 2>/dev/null || true
systemctl restart mirador-collector.service mirador-collector-processus.service
sleep 5
systemctl is-active --quiet mirador-collector.service \
  || die "mirador-collector ne tourne pas : journalctl -u mirador-collector -n 40 --no-pager" "mirador-collector is not running: journalctl -u mirador-collector -n 40 --no-pager"
# Le compagnon n'est pas indispensable : sans lui, la page « Machine » ne
# montre que le collecteur dans la liste des processus.
systemctl is-active --quiet mirador-collector-processus.service \
  || echo "$(m "ATTENTION : compagnon des processus arrêté : journalctl -u mirador-collector-processus -n 40 --no-pager" "WARNING: process companion stopped: journalctl -u mirador-collector-processus -n 40 --no-pager")"

echo
echo "================================================================"
echo "$(m " mirador-collector $VERSION installé ($NOM)" " mirador-collector $VERSION installed ($NOM)")"
echo "================================================================"
if [ -n "$(secret_collecteur "$VARLIB/jeton")" ]; then
  echo "$(m " Il attend son approbation : Machines › en attente, dans l'interface." " It is waiting for approval: Machines › To approve, in the web interface.")"
fi
echo "$(m " Mises à jour automatiques : $MAJ_AUTO" " Automatic updates: $([ "$MAJ_AUTO" = oui ] && echo yes || echo no)")"
echo "$(m " Suivi : journalctl -u mirador-collector -f" " Follow the logs: journalctl -u mirador-collector -f")"
echo "$(m " Processus (compagnon sans réseau) : systemctl status mirador-collector-processus" " Processes (companion without network): systemctl status mirador-collector-processus")"
echo
