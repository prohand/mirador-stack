#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# mirador-agent-install.sh — installation de mirador-agent
#
# Installe l'agent sur une machine Linux avec systemd (Debian, Ubuntu,
# Rocky, Alma, RHEL, Fedora, openSUSE, Arch… ; amd64, arm64, armv7) :
#   - utilisateur système « mirador-agent » (sans droits root) ;
#   - binaire dans /var/lib/mirador-agent/bin (lien « current ») ;
#   - copie root de l'assistant dans /usr/local/lib/mirador-agent ;
#   - configuration et token dans /etc/mirador-agent ;
#   - unités systemd durcies : agent, assistant root (timer 15 min),
#     retour arrière ;
#   - si Docker est présent : relais de socket en lecture seule (conteneur),
#     sur son propre réseau Docker à adresse fixe (une seule règle de
#     pare-feu, la même sur toutes les machines).
#
# Deux modes :
#   - mirador-server (défaut) : enrôlement (jeton), configuration distante,
#     mises à jour signées (avec --auto-update) ;
#   - direct (--direct) : envoi direct vers VictoriaMetrics / VictoriaLogs (sans
#     mirador-server), derrière un proxy qui contrôle le token (ex. une « map »
#     nginx) ; site et env obligatoires. Une installation déjà en mode direct
#     y reste quand le script est relancé.
#
# Usage :
#   MIRADOR_JETON=mirador_enrol_… mirador-agent-install.sh --serveur https://mirador.example.org
#   mirador-agent-install.sh --serveur https://mirador.example.org --jeton mirador_enrol_…
#       (binaire téléchargé depuis le serveur ; le script aussi :
#        curl -fsSL https://…/api/agent/v1/install -o mirador-agent-install.sh)
#       (jeton par variable : invisible dans « ps » ; --jeton reste accepté)
#   mirador-agent-install.sh --direct --binaire ./mirador-agent-linux-amd64 \
#       --serveur https://ingest.example.org --site siege --env vm --nom web-01
#
# Options :
#   --binaire FICHIER    binaire mirador-agent à installer (sinon, avec --jeton,
#                        téléchargé depuis mirador-server, empreinte vérifiée)
#   --serveur URL        adresse de mirador-server (--direct : d'ingestion) OBLIGATOIRE
#   --site NOM           étiquette « site »   (obligatoire avec --direct ; sinon
#                        proposée, l'interface choisit)
#   --env NOM            étiquette « env »    (idem)
#   --nom NOM            nom de la machine (défaut : nom mémorisé, sinon
#                        hostname court ; refusé s'il est générique)
#   --token VALEUR       token imposé (mode mirador-server : donné par
#                        « mirador-server token NOM » ; --direct : défaut = reprend
#                        l'existant, sinon en génère un)
#   --jeton VALEUR       jeton d'enrôlement (*Machines › Ajouter*, ou
#                        « mirador-server jeton »)
#   --direct             mode direct (sans mirador-server, voir plus haut)
#   --ca FICHIER         autorité de certification interne (PEM) du serveur, en plus
#                        de celles du système (PKI d'entreprise) ; copiée dans
#                        /etc/mirador-agent/ca.pem (MIRADOR_CA), gardée d'un passage à l'autre
#   --proxy URL          proxy HTTP(S) sortant (http://hôte:port, https://, socks5://,
#                        identifiant facultatif : http://utilisateur:mdp@hôte:port),
#                        ou « direct » (jamais de proxy) : pour les téléchargements de
#                        ce script et pour l'agent (MIRADOR_PROXY), gardé d'un passage
#                        à l'autre. Modifiable ensuite dans l'interface (Configuration
#                        des agents)
#   --mirador            mode mirador-server (défaut ; utile pour quitter le mode
#                        direct d'une installation existante)
#   --docker MODE        auto | oui | non   (défaut auto : oui si Docker est présent)
#                        --docker, --pare-feu, --smart : un choix imposé (option, ou
#                        agent.conf modifié à la main) est gardé quand le script est
#                        relancé ; « auto » pour revenir à la détection
#   --docker-proxy URL   utiliser un proxy de socket existant (http://127.0.0.1:PORT)
#                        au lieu d'en créer un
#   --docker-reseau PLAGE  plage PRIVÉE du réseau du relais Docker (/24 à /29 ;
#                        défaut : celle du réseau déjà en place, sinon
#                        172.31.254.0/29 : passerelle .1, relais .2)
#   --pare-feu MODE      auto | oui | non   (défaut auto : oui si --env vps ou INPUT restrictif)
#   --smart MODE         auto | oui | non   (défaut auto : oui sur machine physique)
#   --trafic-web         Trafic web (SPEC § 219.9) : droit de LECTURE ciblé (ACL)
#                        pour l'agent sur les seuls dossiers des journaux des
#                        serveurs web (/var/log/nginx, apache2, httpd, caddy,
#                        traefik, haproxy), y compris les fichiers recréés par
#                        la rotation. Seul (sans --serveur ni --jeton) sur une
#                        machine où l'agent est déjà installé : pose les droits
#                        et s'arrête. Jamais tout /var/log.
#   --trafic-web-dossier DOSSIER  dossier de journaux de plus (ex. logs de
#                        Nginx Proxy Manager : /opt/npm/data/logs) ; répétable ;
#                        chemin absolu contenant « log », hors /var/lib/docker.
#   --sans-logs          ne pas envoyer les logs (métriques seulement)
#   --sans-metriques     ne pas envoyer les métriques de la machine (logs seulement ;
#                        l'agent envoie encore ses propres métriques) ; mode mirador
#                        mirador-server seulement. Réglable ensuite dans l'interface (Configuration
#                        des agents : « Métriques de la machine », « Logs du journal »)
#   --auto-update        mises à jour signées automatiques (mode mirador-server seulement)
#   --avec-logs, --avec-metriques, --sans-auto-update
#                        l'inverse des trois options ci-dessus : sans aucune
#                        d'elles, le choix fait à l'installation est gardé quand
#                        le script est relancé
#   --sans-maj-racine    l'assistant root ne se met PAS à jour lui-même (il ne
#                        change alors qu'en relançant ce script) ; par défaut, avec
#                        --auto-update, il se met à jour depuis la version signée
#                        et confirmée de l'agent (SPEC § 22.5). Gardé d'un passage
#                        à l'autre (MIRADOR_MAJ_RACINE dans agent.conf)
#   --cle-publique CLE   clé PUBLIQUE de signature des versions (base64 ; deux au
#                        plus, séparées par une virgule). Sans cette option, en mode
#                        mirador, elle est demandée au serveur à la première
#                        installation, puis jamais changée (sauf avec cette option)
#   --sans-verification-signature
#                        DÉCONSEILLÉ : installer le binaire téléchargé sans vérifier
#                        sa signature, même si une clé publique est connue (par
#                        défaut, la signature est vérifiée avec openssl 3 avant
#                        tout lancement du binaire ; refus si impossible)
#   --accepter-version-ancienne
#                        accepter un binaire signé PLUS ANCIEN que celui en place
#                        (refusé par défaut : une vieille version signée peut
#                        avoir une faille connue)
#   --sans-filtre-relais ne pas réserver le relais Docker aux comptes mirador-agent
#                        et root (règles iptables, unité mirador-agent-relais)
#   --detection          affiche la détection et s'arrête
#   --afficher-config    affiche la configuration et les unités, et s'arrête
#   --desinstaller       arrête et supprime mirador-agent
#   --langue fr|en       langue des messages (défaut : français si la langue du
#                        système est le français, anglais sinon)
#
# Rejouable : un second passage reprend le token, le nom et les réglages déjà
# en place, y compris ceux ajoutés à la main dans agent.conf (ils sont cités).
# Le token n'est jamais affiché (mode direct : seulement dans la ligne finale
# à copier dans le proxy).

set -euo pipefail
export PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
umask 022

# ---------------------------------------------------------------- constantes
UTILISATEUR=mirador-agent
ETC=/etc/mirador-agent
VARLIB=/var/lib/mirador-agent
BIN_DIR=$VARLIB/bin
ROOT_DIR=/usr/local/lib/mirador-agent
UNITES=/etc/systemd/system
TMPFILES=/etc/tmpfiles.d/mirador-agent.conf
# Image du proxy de socket Docker, version figée (vérifiée le 08/11/2026),
# épinglée par son empreinte (revue du 28/11, M1 : un tag peut être déplacé).
# Empreinte de l'index multi-architecture de v0.5.0, vérifiée le 28/11/2026
# (Docker Hub, registre et « docker pull » : mêmes octets). L'image ne sert
# que de programme HAProxy : sa configuration est celle écrite par ce script.
PROXY_IMAGE="tecnativa/docker-socket-proxy:v0.5.0@sha256:1f5038b54f06c3e18422902cf00ba21803d1c97805aae032e5e6673d532d3459"
# Configuration HAProxy du relais (liste blanche, voir config_relais).
PROXY_CONFIG=$ETC/relais-docker.cfg
PROXY_NOM=mirador-docker-proxy
PROXY_PORT=12375
# Mémoire du relais : 64 Mio (retour du 25/11 : 29,8 Mio utilisés pour une
# limite de 32 Mio ; le même relais sans limite en prend autant).
PROXY_MEMOIRE=64m
# Réseau dédié au relais, adresse fixe (retour du 24/11 : avec une sortie
# filtrée, l'adresse variable du pont par défaut obligeait à ouvrir toute sa
# plage). L'agent passe toujours par 127.0.0.1:$PROXY_PORT (il refuse toute
# autre adresse : le relais n'est pas chiffré) ; Docker relaie vers l'adresse
# fixe : c'est cette sortie-là que le pare-feu doit laisser passer.
PROXY_RESEAU=mirador-docker
PROXY_PONT=br-mirador
PROXY_PLAGE=""                 # plage_en_place, ou --docker-reseau

BINAIRE=""; SERVEUR=""; SITE=""; ENV_=""; NOM=""; TOKEN=""; CLE_PUBLIQUE=""; MAJ_RACINE=""; SECURITE=""; CA=""
PROXY_SORTANT="" # --proxy (SPEC § 174) ; PROXY_* : relais de socket Docker
DOCKER_MODE=""; DOCKER_PROXY=""; PAREFEU_MODE=""; SMART_MODE="" # vides : choix déjà en place, sinon auto
TRAFIC_WEB=non; TRAFIC_WEB_DOSSIERS=()
LOGS=""; METRIQUES=""; MODE=installer; MIRADOR=auto; JETON=""; MAJ_AUTO="" # vides : réglage déjà en place, sinon défaut
VERIF_SIGNATURE=oui; VERSION_ANCIENNE=non; FILTRE_RELAIS=oui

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
# sous_compte COMMANDE… : lance la commande sous le compte de l'agent, dans une
# session à part. Sans setsid, elle partagerait le terminal de root : un agent
# compromis (même compte) aurait pu s'en servir pour y taper des commandes
# (SPEC § 435).
sous_compte() { setsid -w runuser -u "$UTILISATEUR" -- "$@"; }

die()  { local t=${1:-}; [ $# -lt 2 ] || t=$(m "$1" "$2"); echo "$(m "ERREUR :" "ERROR:") $t" >&2; exit 1; }
info() { local t=${1:-}; [ $# -lt 2 ] || t=$(m "$1" "$2"); echo "==> $t"; }

# architecture : nom Go de l'architecture (amd64, arm64, arm = armv7).
architecture() {
  case "$(uname -m)" in
    x86_64|amd64)  echo amd64 ;;
    aarch64|arm64) echo arm64 ;;
    armv7l|armv7*|armv8l) echo arm ;; # 32 bits, ARMv7 (Raspberry Pi 2 et plus en 32 bits)
    *) return 1 ;;
  esac
}

while [ $# -gt 0 ]; do
  case "$1" in
    --binaire)         BINAIRE="${2:-}"; shift 2 ;;
    --serveur)         SERVEUR="${2:-}"; shift 2 ;;
    --site)            SITE="${2:-}"; shift 2 ;;
    --env)             ENV_="${2:-}"; shift 2 ;;
    --nom)             NOM="${2:-}"; shift 2 ;;
    --cle-publique)    CLE_PUBLIQUE="${2:-}"; shift 2 ;;
    --sans-maj-racine) MAJ_RACINE=non; shift ;;
    --token)           TOKEN="${2:-}"; shift 2 ;;
    --mirador)         MIRADOR=oui; shift ;;
    --direct)          MIRADOR=non; shift ;;
    --ca)              CA="${2:-}"; shift 2 ;;
    --proxy)           PROXY_SORTANT="${2:-}"; shift 2 ;;
    --jeton)           JETON="${2:-}"; shift 2 ;;
    --docker)          DOCKER_MODE="${2:-}"; shift 2 ;;
    --docker-proxy)    DOCKER_PROXY="${2:-}"; shift 2 ;;
    --docker-reseau)   PROXY_PLAGE="${2:-}"; shift 2 ;;
    --pare-feu)        PAREFEU_MODE="${2:-}"; shift 2 ;;
    --smart)           SMART_MODE="${2:-}"; shift 2 ;;
    --trafic-web)      TRAFIC_WEB=oui; shift ;;
    --trafic-web-dossier) TRAFIC_WEB=oui; TRAFIC_WEB_DOSSIERS+=("${2:-}"); shift 2 ;;
    --sans-logs)       LOGS=non; shift ;;
    --sans-metriques)  METRIQUES=non; shift ;;
    --auto-update)     MAJ_AUTO=oui; shift ;;
    --avec-logs)       LOGS=oui; shift ;;
    --avec-metriques)  METRIQUES=oui; shift ;;
    --sans-auto-update) MAJ_AUTO=non; shift ;;
    --detection)       MODE=detection; shift ;;
    --afficher-config) MODE=afficher; shift ;;
    --desinstaller)    MODE=desinstaller; shift ;;
    --sans-verification-signature) VERIF_SIGNATURE=non; shift ;;
    --accepter-version-ancienne)   VERSION_ANCIENNE=oui; shift ;;
    --sans-filtre-relais)          FILTRE_RELAIS=non; shift ;;
    --langue)          case "${2:-}" in fr|en) LANGUE=$2 ;; *) die "--langue : fr ou en" "--langue: fr or en" ;; esac; shift 2 ;;
    -h|--help)         sed -n '2,/^$/p' "$0"; exit 0 ;;
    *)                 die "option inconnue : $1 (voir --help)" "unknown option: $1 (see --help)" ;;
  esac
done
# Jeton par variable d'environnement (MIRADOR_JETON=… bash …) : il n'apparaît
# alors ni dans la liste des processus (ps), ni dans les arguments du script
# (revue de sécurité du 11/11).
if [ -z "$JETON" ] && [ -n "${MIRADOR_JETON:-}" ]; then
  JETON=$MIRADOR_JETON
fi
unset MIRADOR_JETON

# Mode : mirador-server par défaut (SPEC § 169). Une installation existante
# en mode direct (agent.conf sans MIRADOR_SERVEUR) y reste quand le script
# est relancé sans --jeton ni --mirador : rien ne change sans le demander.
if [ "$MIRADOR" = auto ]; then
  MIRADOR=oui
  if [ -z "$JETON" ] && [ -r "$ETC/agent.conf" ] && grep -q '^MIRADOR_URL_METRIQUES=' "$ETC/agent.conf" \
     && ! grep -q '^MIRADOR_SERVEUR=' "$ETC/agent.conf"; then
    MIRADOR=non
    info "Installation existante en mode direct : mode gardé (--mirador pour passer à mirador-server)" "Existing installation in direct mode: mode kept (--mirador to switch to mirador-server)"
  fi
fi

# Script relancé sans ces options : choix déjà en place gardés (SPEC § 274 ;
# avant, relancer le script coupait les mises à jour automatiques et
# renvoyait les logs malgré --sans-logs).
# deja CLE : valeur « oui » ou « non » de agent.conf, sinon vide.
deja() {
  [ -r "$ETC/agent.conf" ] || return 0
  sed -n "s/^$1=\"\{0,1\}\(oui\|non\)\"\{0,1\}[[:space:]]*\$/\1/p" "$ETC/agent.conf" | head -1
}
LOGS_DEMANDES=$LOGS # --avec-logs ou --sans-logs donné
if [ "$MIRADOR" = oui ]; then
  [ -n "$MAJ_AUTO" ]  || MAJ_AUTO=$(deja MIRADOR_MAJ_AUTO)
  [ -n "$METRIQUES" ] || METRIQUES=$(deja MIRADOR_METRIQUES)
  [ -n "$LOGS" ]      || LOGS=$(deja MIRADOR_JOURNAL)
elif [ -z "$LOGS" ] && [ -r "$ETC/agent.conf" ] && grep -q '^MIRADOR_URL_LOGS=$' "$ETC/agent.conf"; then
  LOGS=non # mode direct : adresse des logs vide
fi
: "${MAJ_AUTO:=non}" "${METRIQUES:=oui}" "${LOGS:=oui}"
# Logs des conteneurs seuls coupés (ou gardés) à la main : gardé aussi.
LOGS_DOCKER=""
[ -n "$LOGS_DEMANDES" ] || LOGS_DOCKER=$(deja MIRADOR_LOGS_DOCKER)
: "${LOGS_DOCKER:=$LOGS}"

# Plage du relais Docker : privée (RFC 1918), de /24 à /29, alignée ;
# passerelle = 1re adresse (l'hôte), relais = 2e.
plage_relais() {
  local p=$1 a b c d l taille
  [[ "$p" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})/(2[4-9])$ ]] \
    || die "--docker-reseau : plage invalide « $p » (ex. 172.31.254.0/29, de /24 à /29)" "--docker-reseau: invalid range '$p' (e.g. 172.31.254.0/29, from /24 to /29)"
  a=${BASH_REMATCH[1]}; b=${BASH_REMATCH[2]}; c=${BASH_REMATCH[3]}; d=${BASH_REMATCH[4]}; l=${BASH_REMATCH[5]}
  { [ "$a" -le 255 ] && [ "$b" -le 255 ] && [ "$c" -le 255 ] && [ "$d" -le 255 ]; } \
    || die "--docker-reseau : plage invalide « $p »" "--docker-reseau: invalid range '$p'"
  if ! { [ "$a" -eq 10 ] || { [ "$a" -eq 172 ] && [ "$b" -ge 16 ] && [ "$b" -le 31 ]; } \
         || { [ "$a" -eq 192 ] && [ "$b" -eq 168 ]; }; }; then
    die "--docker-reseau : « $p » n'est pas une plage privée (10.x, 172.16 à 172.31, 192.168.x)" "--docker-reseau: '$p' is not a private range (10.x, 172.16 to 172.31, 192.168.x)"
  fi
  taille=$(( 1 << (32 - l) ))
  [ $(( d % taille )) -eq 0 ] || die "--docker-reseau : « $p » ne commence pas au début d'un bloc /$l" "--docker-reseau: '$p' does not start at the beginning of a /$l block"
  PROXY_PASSERELLE="$a.$b.$c.$(( d + 1 ))"
  PROXY_IP="$a.$b.$c.$(( d + 2 ))"
}
# plage_en_place : celle du réseau du relais s'il existe déjà (script relancé
# sans --docker-reseau), sinon 172.31.254.0/29.
plage_en_place() {
  local p
  p=$(docker network inspect "$PROXY_RESEAU" -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' 2>/dev/null) || p=""
  if (plage_relais "$p") >/dev/null 2>&1; then echo "$p"; else echo 172.31.254.0/29; fi
}
[ -n "$PROXY_PLAGE" ] || PROXY_PLAGE=$(plage_en_place)
plage_relais "$PROXY_PLAGE"

[ "$(id -u)" -eq 0 ] || die "à lancer en root (sudo)" "must be run as root (sudo)"

# ---------------------------------------------------------------- trafic web
# Droit de lecture ciblé (SPEC § 219.9) : ACL pour l'agent sur les seuls
# dossiers des journaux des serveurs web, plus une ACL « par défaut » pour
# que les fichiers recréés par la rotation (logrotate) restent lisibles.
# Lecture seulement ; liens symboliques jamais suivis (-P, find -P). La
# liste des dossiers traités est gardée pour la désinstallation.
LISTE_TRAFIC_WEB=$ETC/trafic-web.dossiers
DOSSIERS_WEB_HABITUELS=(/var/log/nginx /var/log/apache2 /var/log/httpd /var/log/caddy /var/log/traefik /var/log/haproxy)

# dossier_web_valide : dossier donné avec --trafic-web-dossier.
dossier_web_valide() {
  local d=$1
  [[ "$d" == /* ]] && [[ "$d" != *"/../"* ]] && [[ "$d" != *"/.." ]] && [[ "$d" == *log* ]] \
    || die "--trafic-web-dossier : « $d » : chemin absolu contenant « log » attendu" "--trafic-web-dossier: '$d': absolute path containing 'log' expected"
  case "$d" in
    /var/lib/docker|/var/lib/docker/*) die "--trafic-web-dossier : pas dans /var/lib/docker (envoyer le journal d'accès vers la sortie du conteneur, ou un dossier monté)" "--trafic-web-dossier: not under /var/lib/docker (send the access log to the container output, or to a mounted folder)" ;;
    /etc|/etc/*|/root|/root/*|/home|/proc/*|/sys/*|/dev/*) die "--trafic-web-dossier : « $d » refusé" "--trafic-web-dossier: '$d' refused" ;;
  esac
  [ -d "$d" ] && [ ! -L "$d" ] || die "--trafic-web-dossier : « $d » n'est pas un dossier" "--trafic-web-dossier: '$d' is not a folder"
}

acl_trafic_web() {
  local d p n=0 echec=0
  if ! command -v setfacl >/dev/null 2>&1; then
    echo "$(m "  setfacl absent : installer le paquet « acl » (apt install acl / dnf install acl), puis relancer avec --trafic-web." "  setfacl missing: install the 'acl' package (apt install acl / dnf install acl), then run again with --trafic-web.")"
    return 0
  fi
  # Dossier de la configuration : jamais retouché s'il existe (il garde le
  # token, groupe de l'agent, 0750).
  [ -d "$ETC" ] || install -d -o root -g "$UTILISATEUR" -m 0750 "$ETC"
  touch "$LISTE_TRAFIC_WEB"; chmod 0644 "$LISTE_TRAFIC_WEB"
  for d in "${TRAFIC_WEB_DOSSIERS[@]}"; do dossier_web_valide "$d"; done
  for d in "${DOSSIERS_WEB_HABITUELS[@]}" "${TRAFIC_WEB_DOSSIERS[@]}"; do
    [ -d "$d" ] && [ ! -L "$d" ] || continue
    # Lecture des fichiers, traversée des dossiers (X), sans suivre les liens.
    if setfacl -R -P -m "u:$UTILISATEUR:rX" -- "$d" \
       && find -P "$d" -type d -exec setfacl -d -m "u:$UTILISATEUR:rX" -- {} +; then
      # Dossiers parents : traversée seulement (x, sans lister), s'il le faut.
      p=$(dirname -- "$d")
      while [ "$p" != / ]; do
        sous_compte test -x "$p" || setfacl -m "u:$UTILISATEUR:x" -- "$p"
        p=$(dirname -- "$p")
      done
      if sous_compte test -r "$d"; then
        echo "$(m "  lecture permise : $d" "  read access granted: $d")"
        grep -qxF -- "$d" "$LISTE_TRAFIC_WEB" || echo "$d" >> "$LISTE_TRAFIC_WEB"
        n=$((n + 1))
        continue
      fi
    fi
    echec=1
    echo "$(m "  ACL impossible sur $d (système de fichiers sans ACL ? ZFS : acltype=posixacl)" "  ACL not possible on $d (file system without ACL? ZFS: acltype=posixacl)")"
  done
  if [ "$n" -eq 0 ] && [ "$echec" -eq 0 ]; then
    echo "$(m "  aucun dossier de journaux de serveur web trouvé (conteneurs : rien à faire si le journal va vers la sortie standard)" "  no web server log folder found (containers: nothing to do if the log goes to standard output)")"
  fi
  if [ "$echec" -eq 1 ]; then
    echo "$(m "  Autres moyens (SPEC § 219.9) : journal du système (nginx : access_log syslog:server=unix:/dev/log;), ou en dernier le groupe adm (ouvre tout /var/log)." "  Other ways: system journal (nginx: access_log syslog:server=unix:/dev/log;), or as a last resort the adm group (opens all of /var/log).")"
  fi
  echo "$(m "  Le trafic web s'active dans l'interface : Réglages › Interface › Modules." "  Web traffic is turned on in the web interface: Settings › Interface › Modules.")"
}

# retirer_acl_trafic_web : désinstallation (dossiers habituels et ceux notés).
retirer_acl_trafic_web() {
  local d p
  command -v setfacl >/dev/null 2>&1 || return 0
  # « if » et pas « && » : sans liste, le « && » rendait 1 et, avec pipefail,
  # la désinstallation s'arrêtait là, sans rien dire (SPEC § 612).
  { printf '%s\n' "${DOSSIERS_WEB_HABITUELS[@]}"; if [ -r "$LISTE_TRAFIC_WEB" ]; then cat -- "$LISTE_TRAFIC_WEB"; fi; } | sort -u |
  while IFS= read -r d; do
    [ -n "$d" ] && [ -d "$d" ] && [ ! -L "$d" ] || continue
    setfacl -R -P -x "u:$UTILISATEUR" -- "$d" 2>/dev/null || true
    find -P "$d" -type d -exec setfacl -x "d:u:$UTILISATEUR" -- {} + 2>/dev/null || true
    # Traversée posée sur les dossiers parents (dossiers donnés en plus).
    p=$(dirname -- "$d")
    while [ "$p" != / ]; do
      setfacl -x "u:$UTILISATEUR" -- "$p" 2>/dev/null || true
      p=$(dirname -- "$p")
    done
  done
}

# --trafic-web seul, agent déjà installé : droits posés, rien d'autre.
if [ "$TRAFIC_WEB" = oui ] && [ "$MODE" = installer ] && [ -z "$SERVEUR" ] && [ -z "$JETON" ]; then
  id "$UTILISATEUR" >/dev/null 2>&1 || die "--trafic-web seul : l'agent n'est pas installé (ajouter --serveur ou --jeton)" "--trafic-web alone: the agent is not installed (add --serveur or --jeton)"
  info "Trafic web : droit de lecture des journaux d'accès" "Web traffic: read access to access logs"
  acl_trafic_web
  exit 0
fi

# ---------------------------------------------------------------- désinstallation
if [ "$MODE" = desinstaller ]; then
  retirer_acl_trafic_web
  info "Arrêt et suppression de mirador-agent" "Stopping and removing mirador-agent"
  # mirador-agent-relais : son arrêt retire ses règles iptables.
  systemctl disable --now mirador-agent.service mirador-agent-root.timer mirador-agent-root.path \
    mirador-agent-relais.service >/dev/null 2>&1 || true
  rm -f "$UNITES/mirador-agent.service" "$UNITES/mirador-agent-root.service" \
        "$UNITES/mirador-agent-root.timer" "$UNITES/mirador-agent-root.path" "$UNITES/mirador-agent-retour.service" \
        "$UNITES/mirador-agent-relais.service"
  systemctl daemon-reload
  if command -v docker >/dev/null 2>&1 && docker inspect "$PROXY_NOM" >/dev/null 2>&1; then
    docker rm -f "$PROXY_NOM" >/dev/null
  fi
  if command -v docker >/dev/null 2>&1 && docker network inspect "$PROXY_RESEAU" >/dev/null 2>&1; then
    docker network rm "$PROXY_RESEAU" >/dev/null || true
  fi
  rm -f "$TMPFILES"
  rm -rf /run/mirador-agent
  rm -f "$ETC/agent.conf" "$ETC/token" "$ETC/cles-publiques.txt" "$ETC/ca.pem" "$PROXY_CONFIG" "$LISTE_TRAFIC_WEB" "$ETC"/*.tmp
  rmdir "$ETC" 2>/dev/null || true
  # Copie root de l'assistant, sa version précédente et un reste de mise à
  # jour (internal/agent/racine/maj.go).
  rm -f "$ROOT_DIR/mirador-agent" "$ROOT_DIR/mirador-agent.precedent" "$ROOT_DIR/mirador-agent.nouveau" "$ROOT_DIR/cles-publiques-v2.txt" \
    "$ROOT_DIR/mirador-blocage.sh" "$ROOT_DIR/mirador-blocage.sh.nouveau"
  rmdir "$ROOT_DIR" 2>/dev/null || true
  # bin appartient à l'agent : supprimé d'un bloc. « rm -rf » sur le dossier
  # lui-même ne suit aucun lien (un lien bin -> /etc/systemd/system est retiré,
  # sa cible reste intacte) ; jamais « $BIN_DIR/* », qui passerait par le
  # lien (SPEC § 181 (revue du 10/12)).
  rm -rf -- "$BIN_DIR"
  # Puis tout son dossier : token, jeton, curseur, tampon, configuration reçue,
  # et les fichiers ajoutés par les versions suivantes (n° 62 du 25/12 :
  # « actualiser-racine » et « jeton.id » restaient). Dans /var/lib, à root.
  rm -rf -- "$VARLIB"
  userdel "$UTILISATEUR" 2>/dev/null || true
  if command -v semanage >/dev/null 2>&1; then # règles SELinux posées à l'installation
    semanage fcontext -d "$BIN_DIR(/.*)?" 2>/dev/null || true
    semanage fcontext -d "$ROOT_DIR(/.*)?" 2>/dev/null || true
  fi
  echo "$(m "mirador-agent supprimé. Pensez à supprimer la machine dans l'interface de Mirador" "mirador-agent removed. Remember to delete the machine in the Mirador web interface")"
  echo "$(m "(ou, en mode direct, à retirer son token du proxy)." "(or, in direct mode, to remove its token from the proxy).")"
  exit 0
fi

# ---------------------------------------------------------------- vérifications
# Toute distribution Linux avec systemd (SPEC § 169) : l'agent est un
# binaire statique ; le script n'utilise que systemd, useradd, runuser,
# setsid, install, sha256sum et curl ou wget.
[ "$(uname -s)" = Linux ] || die "Linux uniquement (Windows : mirador-agent-install.ps1)" "Linux only (Windows: mirador-agent-install.ps1)"
[ -d /run/systemd/system ] || die "systemd est nécessaire (non détecté : /run/systemd/system absent)" "systemd is required (not detected: /run/systemd/system is missing)"
for outil in useradd runuser setsid install sha256sum; do
  command -v "$outil" >/dev/null 2>&1 || die "commande « $outil » introuvable" "command '$outil' not found"
done
OS_NOM=$( (. /etc/os-release 2>/dev/null && echo "${PRETTY_NAME:-${ID:-?}}") || echo "?")
for v in "$DOCKER_MODE" "$PAREFEU_MODE" "$SMART_MODE"; do
  case "$v" in ""|auto|oui|non) ;; *) die "mode invalide : $v (auto, oui ou non)" "invalid mode: $v (auto, oui or non)" ;; esac
done

# ---------------------------------------------------------------- dossiers de l'agent
# SPEC § 181 (revue du 10/12) : $VARLIB et tout ce qu'il contient appartiennent
# à l'agent. Un agent compromis peut y remplacer un fichier ou un dossier par
# un lien symbolique (ex. bin -> /etc/systemd/system, token -> /etc/shadow).
# Root ne suit donc jamais un chemin de ce dossier : il refuse les liens, et
# lit ou crée sous l'identité de l'agent (runuser), qui n'a que ses droits.

# dossier_sans_lien DOSSIER : refus si DOSSIER est un lien symbolique, ou
# existe sans être un dossier.
dossier_sans_lien() {
  if [ -L "$1" ] || { [ -e "$1" ] && [ ! -d "$1" ]; }; then
    die "$1 : lien symbolique ou pas un dossier : refusé (l'agent a peut-être été compromis, à examiner)" "$1: symbolic link or not a directory: refused (the agent may have been compromised, check it)"
  fi
}

# lire_agent FICHIER : contenu (4 Kio au plus) d'un fichier de l'agent, lu
# SOUS SON IDENTITÉ : un lien vers un fichier de root (token -> /etc/shadow)
# ne donne rien. Vide si le compte ou le fichier n'existe pas.
lire_agent() {
  id "$UTILISATEUR" >/dev/null 2>&1 || return 0
  sous_compte head -c 4096 -- "$1" 2>/dev/null || true
}

# secret_agent FICHIER : token ou jeton de l'agent (lu par lire_agent), vide
# s'il est absent ou mal formé (il part dans un en-tête HTTP).
secret_agent() {
  local s
  s=$(lire_agent "$1" | tr -d '[:space:]')
  if printf '%s' "$s" | grep -Eq '^[A-Za-z0-9_-]{20,256}$'; then printf '%s' "$s"; fi
}

# Site et env : repris de l'installation précédente s'ils ne sont pas donnés
# (un second passage ne fait rien perdre).
if [ -r "$ETC/agent.conf" ]; then
  SECURITE=$(sed -n 's/^MIRADOR_SECURITE=//p' "$ETC/agent.conf" | head -1 | tr -d '"')
  [ -n "$MAJ_RACINE" ] || MAJ_RACINE=$(sed -n 's/^MIRADOR_MAJ_RACINE=//p' "$ETC/agent.conf" | head -1 | tr -d '"')
  [ -n "$SITE" ] || SITE=$(sed -n 's/^MIRADOR_SITE=//p' "$ETC/agent.conf" | head -1 | tr -d '"')
  [ -n "$ENV_" ] || ENV_=$(sed -n 's/^MIRADOR_ENV=//p' "$ETC/agent.conf" | head -1 | tr -d '"')
  [ -n "$CA" ] || CA=$(sed -n 's/^MIRADOR_CA=//p' "$ETC/agent.conf" | head -1)
  [ -n "$PROXY_SORTANT" ] || PROXY_SORTANT=$(sed -n 's/^MIRADOR_PROXY=//p' "$ETC/agent.conf" | head -1)
fi
# Proxy sortant (--proxy, SPEC § 174) : même forme que celle acceptée par
# l'agent ; jamais affiché (il peut contenir un mot de passe).
if [ -n "$PROXY_SORTANT" ]; then
  case "$PROXY_SORTANT" in
    direct|aucun|none) ;;
    *) printf '%s' "$PROXY_SORTANT" | grep -Eq '^(https?|socks5)://([^/@[:space:]"]+@)?([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\]):[0-9]{1,5}/?$' \
         || die "--proxy : http://hôte:port (ou https://, socks5://), ou « direct »" "--proxy: http://host:port (or https://, socks5://), or 'direct'" ;;
  esac
fi
# Autorité interne (--ca, SPEC § 169) : un fichier PEM lisible. Elle sert
# aussi aux téléchargements de ce script (curl --cacert, wget --ca-certificate).
if [ -n "$CA" ]; then
  [ -r "$CA" ] && grep -q -- "-----BEGIN CERTIFICATE-----" "$CA" || die "--ca : « $CA » n'est pas un fichier PEM lisible" "--ca: '$CA' is not a readable PEM file"
fi

# Nom : --nom, sinon nom mémorisé, sinon hostname court (même règle qu'obs-agent-install.sh).
if [ -z "$NOM" ] && [ -r "$ETC/agent.conf" ]; then
  NOM=$(sed -n 's/^MIRADOR_NOM=//p' "$ETC/agent.conf" | head -1)
fi
if [ -z "$NOM" ]; then
  NOM=$(hostname -s 2>/dev/null || cat /etc/hostname)
  case "$(echo "$NOM" | tr '[:upper:]' '[:lower:]')" in
    ""|ubuntu|debian|localhost|localhost.localdomain|ubuntu-server|debian12|debian13|template|\
    fedora|rocky|rockylinux|almalinux|centos|rhel|opensuse|suse|archlinux|alpine|raspberrypi|linux)
      die "hostname générique « $NOM » : indiquez le nom avec --nom" "generic hostname '$NOM': give the name with --nom" ;;
  esac
fi
echo "$NOM" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$' || die "nom invalide « $NOM »" "invalid name '$NOM'"

# Essai en parallèle d'Alloy, mode étape 2 seulement : les deux agents
# écrivent dans la MÊME base VictoriaMetrics, mirador doit donc envoyer sous
# un AUTRE nom, sinon leurs séries se mélangeraient (débits faux).
# Vers mirador-server (--mirador, --jeton), les données vont dans une base
# séparée : le même nom qu'Alloy est permis (comparaison plus simple), et
# le nom final est de toute façon choisi par le serveur (jeton, approbation).
NOM_ALLOY=""
if [ -r /etc/default/alloy ]; then
  NOM_ALLOY=$(sed -n 's/^OBS_NAME=//p' /etc/default/alloy | head -1)
fi
if [ "$MIRADOR" != oui ] && [ -n "$NOM_ALLOY" ] && [ "$NOM" = "$NOM_ALLOY" ]; then
  die "« $NOM » est déjà le nom d'Alloy sur cette machine : choisissez un autre --nom" "'$NOM' is already the Alloy name on this machine: choose another --nom"
fi
# Vers mirador-server : site et env PROPOSÉS au serveur (ceux du jeton ont la
# priorité, l'admin les corrige à l'approbation). À défaut de --site / --env
# ou de l'installation précédente : ceux d'Alloy (valeurs bien formées seulement).
if [ "$MIRADOR" = oui ] && [ -r /etc/default/alloy ]; then
  if [ -z "$SITE" ]; then
    SITE=$(sed -n 's/^OBS_SITE=//p' /etc/default/alloy | head -1 | tr -d '"')
    echo "$SITE" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$' || SITE=""
  fi
  if [ -z "$ENV_" ]; then
    ENV_=$(sed -n 's/^OBS_ENV=//p' /etc/default/alloy | head -1 | tr -d '"')
    echo "$ENV_" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$' || ENV_=""
  fi
fi

# ---------------------------------------------------------------- détection
A_DOCKER=non
[ -S /var/run/docker.sock ] && command -v docker >/dev/null 2>&1 && A_DOCKER=oui

INPUT_RESTRICTIF=non
if command -v iptables >/dev/null 2>&1; then
  case "$(iptables -S INPUT 2>/dev/null | awk '$1=="-P"{print $3; exit}')" in
    DROP|REJECT) INPUT_RESTRICTIF=oui ;;
  esac
fi
if [ "$INPUT_RESTRICTIF" = non ] && command -v nft >/dev/null 2>&1; then
  # Pas « grep -q » : il s'arrête à la première ligne trouvée, nft échoue alors
  # (SIGPIPE) sur un gros jeu de règles et « pipefail » répond non.
  nft list ruleset 2>/dev/null | grep -iE 'hook input .*policy drop' >/dev/null && INPUT_RESTRICTIF=oui
fi

PHYSIQUE=non
if command -v systemd-detect-virt >/dev/null 2>&1 && ! systemd-detect-virt --quiet; then
  PHYSIQUE=oui
fi

# choix_en_place NOM VALEUR DETECTE : VALEUR (oui, non) déjà dans agent.conf si
# elle a été imposée (option, ou fichier modifié à la main) ; « auto » si le
# script l'avait décidée lui-même (ligne « # Décidé par le script »,
# config_decision) ou s'il n'y a rien. Fichier d'avant cette ligne : on ne
# sait pas ; valeur gardée si elle diffère de ce qui est détecté (DETECTE).
choix_en_place() {
  local decide
  case "$2" in oui|non) ;; *) echo auto; return ;; esac
  decide=$3
  if grep -q '^# Décidé par le script :' "$ETC/agent.conf"; then
    decide=$(sed -n "s/^# Décidé par le script :.* $1=\(oui\|non\).*/\1/p" "$ETC/agent.conf" | head -1)
  fi
  if [ "$decide" = "$2" ]; then echo auto; else echo "$2"; fi
}
AUTO_PAREFEU=$INPUT_RESTRICTIF
[ "$ENV_" != vps ] || AUTO_PAREFEU=oui
CHOIX_REPRIS=""
if [ -r "$ETC/agent.conf" ]; then
  if [ -z "$DOCKER_MODE" ] && [ -z "$DOCKER_PROXY" ] && grep -q '^MIRADOR_DOCKER=' "$ETC/agent.conf"; then
    v=$(sed -n 's/^MIRADOR_DOCKER=//p' "$ETC/agent.conf" | head -1 | tr -d '"')
    if [ -z "$v" ]; then
      DOCKER_MODE=$(choix_en_place docker non "$A_DOCKER")
    elif [ "$v" != "http://127.0.0.1:$PROXY_PORT" ] \
         && printf '%s' "$v" | grep -Eq '^(http://(127\.0\.0\.1|localhost|\[::1\]):[0-9]{1,5}|unix:///[^[:space:]]+)$'; then
      DOCKER_PROXY=$v; CHOIX_REPRIS="$CHOIX_REPRIS --docker-proxy $v" # relais de l'administrateur
    elif [ "$A_DOCKER" = oui ]; then
      DOCKER_MODE=$(choix_en_place docker oui "$A_DOCKER")
    fi
    case "$DOCKER_MODE" in oui|non) CHOIX_REPRIS="$CHOIX_REPRIS --docker $DOCKER_MODE" ;; esac
  fi
  if [ -z "$PAREFEU_MODE" ]; then
    PAREFEU_MODE=$(choix_en_place pare-feu "$(deja MIRADOR_PAREFEU)" "$AUTO_PAREFEU")
    [ "$PAREFEU_MODE" = auto ] || CHOIX_REPRIS="$CHOIX_REPRIS --pare-feu $PAREFEU_MODE"
  fi
  if [ -z "$SMART_MODE" ]; then
    SMART_MODE=$(choix_en_place smart "$(deja MIRADOR_SMART)" "$PHYSIQUE")
    [ "$SMART_MODE" = auto ] || CHOIX_REPRIS="$CHOIX_REPRIS --smart $SMART_MODE"
  fi
fi
: "${DOCKER_MODE:=auto}" "${PAREFEU_MODE:=auto}" "${SMART_MODE:=auto}"

decider() { [ "$1" = auto ] && echo "$2" || echo "$1"; }
USE_DOCKER=$(decider "$DOCKER_MODE" "$A_DOCKER")
[ -n "$DOCKER_PROXY" ] && USE_DOCKER=oui
USE_PAREFEU=$(decider "$PAREFEU_MODE" "$AUTO_PAREFEU")
USE_SMART=$(decider "$SMART_MODE" "$PHYSIQUE")
# iptables : pour réserver le relais Docker à l'agent (unite_relais).
IPT=$(command -v iptables 2>/dev/null || true)

afficher_detection() {
  echo
  echo "  Machine         : $NOM ($OS_NOM, $(uname -m))"
  [ -n "$NOM_ALLOY" ] && echo "$(m "  Nom chez Alloy  : " "  Alloy name      : ")$NOM_ALLOY"
  echo "$(m "  Étiquettes      : site=${SITE:-?}  env=${ENV_:-?}" "  Labels          : site=${SITE:-?}  env=${ENV_:-?}")"
  echo "$(m "  Docker          : $A_DOCKER présent -> métriques et logs Docker : $USE_DOCKER" "  Docker          : present: $A_DOCKER -> Docker metrics and logs: $USE_DOCKER")"
  if [ "$USE_DOCKER" = oui ] && [ -z "$DOCKER_PROXY" ]; then
    echo "$(m "  Relais Docker   : 127.0.0.1:$PROXY_PORT -> $PROXY_IP:2375 (réseau $PROXY_RESEAU $PROXY_PLAGE, pont $PROXY_PONT)" "  Docker relay    : 127.0.0.1:$PROXY_PORT -> $PROXY_IP:2375 (network $PROXY_RESEAU $PROXY_PLAGE, bridge $PROXY_PONT)")"
  fi
  echo "$(m "  Pare-feu        : INPUT restrictif : $INPUT_RESTRICTIF -> contrôle : $USE_PAREFEU" "  Firewall        : restrictive INPUT: $INPUT_RESTRICTIF -> check: $USE_PAREFEU")"
  echo "$(m "  Machine physique: $PHYSIQUE -> SMART : $USE_SMART" "  Physical machine: $PHYSIQUE -> SMART: $USE_SMART")"
  echo "$(m "  Métriques       : $METRIQUES" "  Metrics         : $METRIQUES")"
  echo "  Logs            : $LOGS"
  if [ -n "$CHOIX_REPRIS" ]; then
    echo "$(m "  Choix repris    :$CHOIX_REPRIS (« auto » pour revenir à la détection)" "  Choices kept    :$CHOIX_REPRIS ('auto' to go back to detection)")"
  fi
  echo
}

if [ "$MODE" = detection ]; then
  afficher_detection
  exit 0
fi

[ -n "$SERVEUR" ] || die "--serveur est obligatoire" "--serveur is required"
# Avec mirador-server (--jeton / --mirador), site et env se choisissent dans
# l'interface (à la création du jeton ou dans la fiche de la machine).
if [ "$MIRADOR" != oui ]; then
  [ -n "$SITE" ] || die "--site est obligatoire en mode direct" "--site is required in direct mode"
  [ -n "$ENV_" ] || die "--env est obligatoire en mode direct" "--env is required in direct mode"
fi
for v in "$SITE" "$ENV_"; do
  [ -z "$v" ] || echo "$v" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$' || die "site / env « $v » : lettres, chiffres, . _ -" "site / env '$v': letters, digits, . _ - only"
done
case "$SERVEUR" in https://*) ;; *) die "--serveur doit commencer par https://" "--serveur must start with https://" ;; esac
SERVEUR=${SERVEUR%/}
[ "$MAJ_AUTO" = non ] || [ "$MIRADOR" = oui ] || die "--auto-update n'existe pas en mode direct" "--auto-update is not available in direct mode"
[ "$METRIQUES" = oui ] || [ "$MIRADOR" = oui ] || die "--sans-metriques n'existe pas en mode direct" "--sans-metriques is not available in direct mode"
[ "$METRIQUES" = oui ] || [ "$LOGS" = oui ] || [ "$LOGS_DOCKER" = oui ] || die "--sans-metriques et --sans-logs : il ne resterait rien à envoyer" "--sans-metriques and --sans-logs: nothing would be left to send"
if [ "$MIRADOR" = oui ]; then
  [ -z "$JETON" ] || [ -z "$TOKEN" ] || die "--jeton et --token : l'un ou l'autre" "--jeton and --token: use one or the other"
  # Token déjà en place : lu sous l'identité de l'agent (SPEC § 181).
  if [ -z "$JETON" ] && [ -z "$TOKEN" ] && [ -z "$(secret_agent "$VARLIB/token")" ]; then
    die "--jeton requis (jeton d'enrôlement : Machines › Ajouter, dans l'interface) ; ou --direct pour l'envoi direct sans mirador-server" "--jeton required (enrolment token: Machines › Add, in the web interface); or --direct to send data directly without mirador-server"
  fi
  [ -z "$JETON" ] || echo "$JETON" | grep -Eq '^[A-Za-z0-9_-]{20,256}$' || die "jeton mal formé" "malformed enrolment token"
  [ -z "$TOKEN" ] || echo "$TOKEN" | grep -Eq '^[A-Za-z0-9_-]{20,256}$' || die "token mal formé" "malformed token"
fi

if [ -n "$DOCKER_PROXY" ]; then
  URL_DOCKER="$DOCKER_PROXY"
elif [ "$USE_DOCKER" = oui ]; then
  URL_DOCKER="http://127.0.0.1:$PROXY_PORT"
else
  URL_DOCKER=""
fi

# ---------------------------------------------------------------- contenu des fichiers
# config_agent : la configuration de ce script, puis les réglages posés à la
# main dans celle en place (REPRIS, calculé plus bas).
config_agent() {
  config_agent_script
  if [ -n "$REPRIS" ]; then
    printf '\n# Réglages posés à la main, repris de la configuration précédente.\n%s\n' "$REPRIS"
  fi
}

config_agent_script() {
  if [ "$MIRADOR" = oui ]; then
    config_agent_mirador
    config_decision
    return
  fi
  cat <<EOF
# /etc/mirador-agent/agent.conf — généré par mirador-agent-install.sh
# Format CLE=valeur. Une clé inconnue empêche le démarrage (sécurité).
# Le token est dans $ETC/token, jamais ici.

MIRADOR_NOM=$NOM
MIRADOR_SITE=$SITE
MIRADOR_ENV=$ENV_
MIRADOR_URL_METRIQUES=$SERVEUR/api/v1/write
MIRADOR_URL_LOGS=$([ "$LOGS" = oui ] && echo "$SERVEUR/insert/jsonline" || true)
MIRADOR_FICHIER_TOKEN=$ETC/token
$([ -n "$CA" ] && echo "MIRADOR_CA=$ETC/ca.pem" || true)
$([ -n "$PROXY_SORTANT" ] && echo "MIRADOR_PROXY=$PROXY_SORTANT" || true)

# Collecteurs
MIRADOR_DOCKER=$URL_DOCKER
MIRADOR_PAREFEU=$USE_PAREFEU
MIRADOR_SMART=$USE_SMART
$([ "$SECURITE" = non ] && echo "MIRADOR_SECURITE=non" || echo "# MIRADOR_SECURITE=non : ne pas suivre les fichiers sensibles (clés SSH, sudo, serveur SSH)")
# MIRADOR_BASES_FICHIERS=non : ne pas chercher les bases SQLite et DuckDB ouvertes sur la machine
# MIRADOR_PLACE_DISQUE=non : ne pas chercher ce qui remplit les disques (lecture chaque nuit)
# MIRADOR_FICHIERS_SURVEILLES=/etc/nginx,/opt/appli : alerte si un fichier y est ajouté, changé ou effacé
# MIRADOR_FICHIERS_DISTANTS=non : ignorer les dossiers choisis dans l'interface

# Services à ne pas surveiller (« activé mais arrêté »), séparés par des virgules.
# Reprend /etc/obs-systemd-ignore s'il existe.
MIRADOR_SYSTEMD_IGNORER=$(ignorer_systemd)
EOF
  config_decision
}

# config_decision : note ce que le script a décidé seul (« auto »), pour ne
# pas le confondre avec un choix de l'administrateur au passage suivant
# (choix_en_place). Un commentaire : l'agent ne le lit pas.
config_decision() {
  local d=""
  [ "$DOCKER_MODE" != auto ] || [ -n "$DOCKER_PROXY" ] || d="$d docker=$USE_DOCKER"
  [ "$PAREFEU_MODE" != auto ] || d="$d pare-feu=$USE_PAREFEU"
  [ "$SMART_MODE" != auto ] || d="$d smart=$USE_SMART"
  echo
  echo "# Décidé par le script :$d"
}

# Mode mirador-server : adresses de métriques et de logs déduites du serveur,
# token dans le dossier de l'agent (écrit par lui à l'enrôlement).
config_agent_mirador() {
  cat <<EOF
# /etc/mirador-agent/agent.conf — généré par mirador-agent-install.sh (mode mirador-server)
# Format CLE=valeur. Une clé inconnue empêche le démarrage (sécurité).
# Le token est dans $VARLIB/token, jamais ici. Les autres réglages viennent de
# l'interface de Mirador (configuration distante).

MIRADOR_NOM=$NOM
$([ -n "$SITE" ] && echo "MIRADOR_SITE=$SITE" || echo "# Site et env : choisis dans l'interface de Mirador (fiche de la machine).")
$([ -n "$ENV_" ] && echo "MIRADOR_ENV=$ENV_" || true)
MIRADOR_SERVEUR=$SERVEUR
$([ -n "$CA" ] && echo "MIRADOR_CA=$ETC/ca.pem" || true)
$([ -n "$PROXY_SORTANT" ] && echo "MIRADOR_PROXY=$PROXY_SORTANT" || true)
MIRADOR_FICHIER_TOKEN=$VARLIB/token
MIRADOR_FICHIER_JETON=$VARLIB/jeton
MIRADOR_MAJ_AUTO=$MAJ_AUTO
# Assistant root mis à jour par lui-même (version signée et confirmée de
# l'agent, signature revérifiée par root) ; « non » l'interdit sur cette machine.
MIRADOR_MAJ_RACINE=${MAJ_RACINE:-oui}
MIRADOR_METRIQUES=$METRIQUES
MIRADOR_JOURNAL=$LOGS
MIRADOR_LOGS_DOCKER=$LOGS_DOCKER

# Collecteurs
MIRADOR_DOCKER=$URL_DOCKER
MIRADOR_PAREFEU=$USE_PAREFEU
MIRADOR_SMART=$USE_SMART
$([ "$SECURITE" = non ] && echo "MIRADOR_SECURITE=non" || echo "# MIRADOR_SECURITE=non : ne pas suivre les fichiers sensibles (clés SSH, sudo, serveur SSH)")
# MIRADOR_BASES_FICHIERS=non : ne pas chercher les bases SQLite et DuckDB ouvertes sur la machine
# MIRADOR_PLACE_DISQUE=non : ne pas chercher ce qui remplit les disques (lecture chaque nuit)
# MIRADOR_FICHIERS_SURVEILLES=/etc/nginx,/opt/appli : alerte si un fichier y est ajouté, changé ou effacé
# MIRADOR_FICHIERS_DISTANTS=non : ignorer les dossiers choisis dans l'interface

# Services à ne pas surveiller (« activé mais arrêté »), séparés par des virgules.
MIRADOR_SYSTEMD_IGNORER=$(ignorer_systemd)
EOF
}

# ignorer_systemd reprend la liste locale d'obs-systemd.sh (une unité par ligne).
# Sans ce fichier (ancienne stack supprimée), la liste déjà écrite dans
# agent.conf est gardée : relancer le script ne la perd pas (retour du 24/11).
ignorer_systemd() {
  if [ -r /etc/obs-systemd-ignore ]; then
    sed 's/#.*//' /etc/obs-systemd-ignore | tr -s ' \t' '\n' | grep -E '\.service$' | paste -sd, - || true
  elif [ -r "$ETC/agent.conf" ]; then
    sed -n 's/^MIRADOR_SYSTEMD_IGNORER=//p' "$ETC/agent.conf" | head -1 | grep -E '^[A-Za-z0-9@_.:,-]*$' || true
  fi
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

# Clés gérées ici autrement (options --ca, --proxy, --site, --env ; adresses
# données par --serveur) : jamais reprises telles quelles. En changeant de
# mode (direct, mirador-server), celles propres à l'ancien mode non plus.
EXCLUES="MIRADOR_SERVEUR MIRADOR_URL_METRIQUES MIRADOR_URL_LOGS MIRADOR_CA MIRADOR_PROXY MIRADOR_SITE MIRADOR_ENV MIRADOR_SECURITE"
if [ -r "$ETC/agent.conf" ]; then
  MODE_AVANT=non
  if grep -q '^MIRADOR_SERVEUR=' "$ETC/agent.conf"; then MODE_AVANT=oui; fi
  if [ "$MODE_AVANT" != "$MIRADOR" ]; then
    EXCLUES="$EXCLUES MIRADOR_METRIQUES MIRADOR_JOURNAL MIRADOR_LOGS_DOCKER MIRADOR_MAJ_AUTO MIRADOR_MAJ_RACINE"
  fi
fi
REPRIS=$(config_agent_script | reglages_repris "$ETC/agent.conf" "$EXCLUES")

unite_agent() {
  cat <<'EOF'
# mirador-agent — agent de supervision (sans root, aucun port ouvert)
[Unit]
Description=mirador-agent (supervision)
Documentation=https://github.com/prohand/mirador-stack
Wants=network-online.target
After=network-online.target
# Après 5 échecs en 5 minutes (nouvelle version qui ne démarre pas) :
# retour à la version précédente.
StartLimitIntervalSec=300
StartLimitBurst=5
OnFailure=mirador-agent-retour.service

[Service]
User=mirador-agent
Group=mirador-agent
SupplementaryGroups=systemd-journal
ExecStart=/var/lib/mirador-agent/bin/current -config /etc/mirador-agent/agent.conf
Restart=always
RestartSec=10
Environment=GOMEMLIMIT=25MiB

# Priorité basse (SPEC.md § 6.1)
Nice=19
CPUWeight=10
IOSchedulingClass=idle
MemoryMax=150M

# Durcissement
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=/var/lib/mirador-agent
StateDirectory=mirador-agent
StateDirectoryMode=0750
# /tmp et /var/tmp privés : dnf 4 y écrit son journal (SPEC § 169).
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
# AF_NETLINK : lecture des voisins IPv6 (NDP) pour l'IPAM (SPEC § 163).
# Sans droit CAP_NET_ADMIN (CapabilityBoundingSet vide), netlink ne sert
# qu'à lire : aucune route, adresse ni règle ne peut être changée.
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
SystemCallArchitectures=native
# Liste blanche des appels système ; un appel refusé renvoie une erreur au lieu
# de tuer le processus. (@resources n'est pas interdit : Go appelle setrlimit
# au démarrage.)
SystemCallFilter=@system-service
SystemCallFilter=~@privileged
SystemCallErrorNumber=EPERM

[Install]
WantedBy=multi-user.target
EOF
}

unite_root() {
  cat <<'EOF'
# mirador-agent-root — assistant root : pare-feu, SMART, certificats.
# Lancé par mirador-agent-root.timer, écrit /run/mirador-agent/root.json puis
# s'arrête. Binaire root : jamais modifié par l'agent ; il se remplace
# lui-même seulement depuis une version signée (revérifiée par root) et
# confirmée de l'agent (SPEC § 22.5, MIRADOR_MAJ_RACINE).
[Unit]
Description=mirador-agent : mesures réservées à root

[Service]
Type=oneshot
# Groupe root (pas mirador-agent) : Linux ne montre /proc/<pid>/io d'un
# processus root (QEMU) qu'à un appelant du même groupe (disques des VM,
# SPEC § 23.7). root.json reste lisible par l'agent : /run/mirador-agent est
# créé par tmpfiles.d en 2750 root:mirador-agent (les fichiers créés dedans
# prennent le groupe mirador-agent).
User=root
Group=root
ExecStart=/usr/local/lib/mirador-agent/mirador-agent -collecte-root -config /etc/mirador-agent/agent.conf
TimeoutStartSec=5min
Nice=19
IOSchedulingClass=idle
MemoryMax=100M

# Durcissement : pas de réseau sortant, système en lecture seule
NoNewPrivileges=yes
# CAP_SYS_PTRACE : pour lire /proc/<pid>/io des VM Proxmox (QEMU est protégé
# par le noyau, SPEC § 23.7) et la liste des fichiers ouverts, où sont
# trouvées les bases SQLite et DuckDB (SPEC § 427 ; MIRADOR_BASES_FICHIERS=non
# pour s'en passer).
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_SYS_RAWIO CAP_SYS_ADMIN CAP_DAC_READ_SEARCH CAP_SYS_PTRACE
ProtectSystem=strict
# Lecture seule : empreinte des clés SSH autorisées (~/.ssh/authorized_keys,
# SPEC § 346). Le contenu ne sort pas de l'assistant, qui n'a pas de réseau.
ProtectHome=read-only
PrivateTmp=yes
ReadWritePaths=/run/mirador-agent
# Son propre dossier : mise à jour par lui-même (SPEC § 22.5).
ReadWritePaths=/usr/local/lib/mirador-agent
# Verrou d'iptables (mode « legacy ») ; le « - » ignore le chemin s'il n'existe pas.
ReadWritePaths=-/run/xtables.lock
IPAddressDeny=any
RestrictAddressFamilies=AF_UNIX AF_NETLINK AF_INET AF_INET6
ProtectKernelModules=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native
EOF
}

# Relance de l'assistant root à la demande (bouton « Actualiser » de
# l'interface, SPEC § 22) : l'agent touche un fichier de SON dossier, et
# systemd lance l'assistant (même programme, mêmes règles que le minuteur).
# L'agent ne peut que déclencher un passage, jamais choisir ce qui tourne ;
# il se limite à une demande par minute, et systemd coupe au-delà.
chemin_root() {
  cat <<EOF
[Unit]
Description=mirador-agent : mesures root à la demande (Actualiser)

[Path]
PathModified=$VARLIB/actualiser-racine
Unit=mirador-agent-root.service
TriggerLimitIntervalSec=60
TriggerLimitBurst=3

[Install]
WantedBy=paths.target
EOF
}

timer_root() {
  cat <<'EOF'
[Unit]
Description=mirador-agent : mesures root toutes les 15 minutes

[Timer]
OnBootSec=2min
OnUnitActiveSec=15min
RandomizedDelaySec=60
AccuracySec=1min

[Install]
WantedBy=timers.target
EOF
}

unite_retour() {
  cat <<'EOF'
# mirador-agent-retour — remet la version précédente si la nouvelle ne démarre
# pas (déclenché par OnFailure= de mirador-agent.service). Action locale :
# jamais commandée par le serveur.
[Unit]
Description=mirador-agent : retour à la version précédente
ConditionPathExists=/var/lib/mirador-agent/bin/essai.json

[Service]
Type=oneshot
User=mirador-agent
Group=mirador-agent
ExecStart=/var/lib/mirador-agent/bin/precedent -retour-arriere -dossier-bin /var/lib/mirador-agent/bin -config /etc/mirador-agent/agent.conf
ExecStartPost=+/usr/bin/systemctl reset-failed mirador-agent.service
ExecStartPost=+/usr/bin/systemctl start mirador-agent.service

# Durcissement : celui de l'agent (revue du 28/11), sans aucun réseau (le
# retour arrière ne fait que changer le lien « current »). Les deux lignes
# « + » ci-dessus (systemctl, en root) n'y sont pas soumises.
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=/var/lib/mirador-agent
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
RestrictAddressFamilies=AF_UNIX
IPAddressDeny=any
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallFilter=~@privileged
SystemCallErrorNumber=EPERM
EOF
}

# Configuration HAProxy du relais Docker (revue de sécurité du 28/11, M1).
# L'image tecnativa, réglée par ses variables (CONTAINERS=1), laissait passer
# TOUT ce qui commence par /containers en lecture, dont /archive et /export
# (fichiers des conteneurs, volumes compris). Ici : liste blanche exacte des
# chemins dont l'agent a besoin, en GET seulement.
config_relais() {
  cat <<'EOF'
# relais-docker.cfg : configuration HAProxy du relais Docker de mirador-agent
# (écrite par mirador-agent-install.sh, montée en lecture seule).
# Lecture seule, LISTE BLANCHE : les seuls chemins de l'API Docker utilisés
# par l'agent (internal/agent/collect/docker.go, internal/agent/dockerlogs),
# en GET :
#   /_ping                  vérification par le script d'installation
#   /version                moteur : Docker ou Podman (SPEC § 214.10)
#   /containers/json        liste des conteneurs
#   /containers/<id>/json   détail (nom, état, redémarrages, tty)
#   /containers/<id>/stats  CPU, mémoire, réseau, disque
#   /containers/<id>/logs   logs des conteneurs
#   /events                 conteneurs arrêtés, démarrés, malades, vus en
#                           direct (SPEC § 185 ; l'agent ne demande que les
#                           événements des conteneurs)
#   /images/json, /volumes  images et volumes qui ne servent plus, une fois
#                           par heure (SPEC § 496) ; la liste seulement
#   /system/df              taille des images et du cache, avec exactement
#                           « type=image&type=build-cache » : sans cela,
#                           Docker mesurerait tous les volumes (long)
# Tout le reste est refusé (403) : /archive, /export, /attach, /exec,
# /images/<nom>…, et toute écriture (POST, PUT, DELETE).
global
    log stdout format raw daemon info
    maxconn 4000

defaults
    mode http
    log global
    option httplog
    option dontlognull
    option http-server-close
    timeout http-request 10s
    timeout queue 1m
    timeout connect 10s
    # Logs et événements suivis en continu : flux coupé après 10 min sans
    # ligne, l'agent le rouvre (mêmes valeurs que la configuration d'origine
    # de l'image).
    timeout client 10m
    timeout server 10m
    timeout http-keep-alive 10s
    maxconn 3000

backend docker
    server socket /var/run/docker.sock

frontend relais
    bind :2375
    # <id> : identifiant hexadécimal du conteneur (12 à 64 caractères) ;
    # préfixe de version de l'API facultatif (/v1.47/...). Chemin exact.
    acl lecture method GET
    acl chemin_permis path -m reg '^(/v1[.][0-9]{1,3})?/(_ping|version|events|containers/json|containers/[0-9a-f]{12,64}/(json|stats|logs)|images/json|volumes)$'
    acl place path -m reg '^(/v1[.][0-9]{1,3})?/system/df$'
    acl place_permise query -m str 'type=image&type=build-cache'
    http-request deny unless lecture chemin_permis || lecture place place_permise
    # Seuls les refus sont journalisés (docker logs mirador-docker-proxy).
    http-request set-log-level silent
    default_backend docker
EOF
}

# Qui peut joindre le relais (revue de sécurité du 28/11, M1) : sans règle,
# tout compte local de la machine pouvait lire l'API Docker par
# 127.0.0.1:PORT (ou directement par l'adresse du relais). Règles iptables de
# SORTIE, dans une chaîne à part : une connexion NOUVELLE vers le relais
# n'est permise qu'aux comptes root (Docker lui-même) et mirador-agent.
# Ces règles ne font que REFUSER : elles n'ouvrent rien et ne touchent pas
# au reste du pare-feu (lu, jamais modifié, par l'agent : SPEC § 136).
# Unité oneshot : règles remises à chaque démarrage, retirées à l'arrêt.
unite_relais() {
  cat <<EOF
# mirador-agent-relais — relais Docker réservé aux comptes root et
# $UTILISATEUR (règles iptables, chaîne MIRADOR-RELAIS).
[Unit]
Description=mirador-agent : relais Docker réservé à $UTILISATEUR et root
After=docker.service nftables.service netfilter-persistent.service ufw.service firewalld.service

[Service]
Type=oneshot
RemainAfterExit=yes
# « - » devant la commande : erreur ignorée (chaîne déjà créée, règle absente).
ExecStart=-$IPT -w -N MIRADOR-RELAIS
ExecStart=$IPT -w -F MIRADOR-RELAIS
ExecStart=$IPT -w -A MIRADOR-RELAIS -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN
ExecStart=$IPT -w -A MIRADOR-RELAIS -m owner --uid-owner 0 -j RETURN
ExecStart=$IPT -w -A MIRADOR-RELAIS -m owner --uid-owner $UTILISATEUR -j RETURN
ExecStart=$IPT -w -A MIRADOR-RELAIS -p tcp -j REJECT --reject-with tcp-reset
ExecStart=-$IPT -w -D OUTPUT -d 127.0.0.1/32 -p tcp --dport $PROXY_PORT -j MIRADOR-RELAIS
ExecStart=$IPT -w -I OUTPUT 1 -d 127.0.0.1/32 -p tcp --dport $PROXY_PORT -j MIRADOR-RELAIS
ExecStart=-$IPT -w -D OUTPUT -d $PROXY_IP/32 -p tcp --dport 2375 -j MIRADOR-RELAIS
ExecStart=$IPT -w -I OUTPUT 1 -d $PROXY_IP/32 -p tcp --dport 2375 -j MIRADOR-RELAIS
ExecStop=-$IPT -w -D OUTPUT -d 127.0.0.1/32 -p tcp --dport $PROXY_PORT -j MIRADOR-RELAIS
ExecStop=-$IPT -w -D OUTPUT -d $PROXY_IP/32 -p tcp --dport 2375 -j MIRADOR-RELAIS
ExecStop=-$IPT -w -F MIRADOR-RELAIS
ExecStop=-$IPT -w -X MIRADOR-RELAIS

[Install]
WantedBy=multi-user.target
EOF
}

if [ "$MODE" = afficher ]; then
  afficher_detection
  # Mot de passe éventuel du proxy masqué à l'affichage.
  echo "----- $ETC/agent.conf"; config_agent | sed -E 's#^(MIRADOR_PROXY=[a-z0-9]+://)[^@/]*@#\1***@#'
  echo "----- mirador-agent.service"; unite_agent
  echo "----- mirador-agent-root.service"; unite_root
  echo "----- mirador-agent-root.timer"; timer_root
  echo "----- mirador-agent-root.path"; chemin_root
  echo "----- mirador-agent-retour.service"; unite_retour
  if [ "$USE_DOCKER" = oui ] && [ -z "$DOCKER_PROXY" ]; then
    echo "----- $PROXY_CONFIG"; config_relais
    if [ "$FILTRE_RELAIS" = oui ] && [ -n "$IPT" ]; then
      echo "----- mirador-agent-relais.service"; unite_relais
    fi
  fi
  exit 0
fi

# ---------------------------------------------------------------- binaire
# Sans --binaire : téléchargé en HTTPS depuis mirador-server, avec le jeton
# d'enrôlement, ou, pour une machine déjà enrôlée qui relance le script, son
# token (en-tête Authorization, empreinte SHA-256 vérifiée).
# Le jeton passe par un fichier de configuration de curl / wget (dans un
# dossier temporaire root 0700), jamais par la ligne de commande : il serait
# lisible par tout utilisateur local avec « ps » (revue du 11/11).
TELE=""; ESSAI=""
nettoyer() { # dossiers temporaires, effacés à la sortie du script
  if [ -n "$TELE" ]; then rm -rf -- "$TELE"; fi
  if [ -n "$ESSAI" ]; then rm -rf -- "$ESSAI"; fi
}
trap nettoyer EXIT
nouveau_tele() { # dossier temporaire root 0700
  if [ -z "$TELE" ]; then
    umask 077
    TELE=$(mktemp -d)
    umask 022
  fi
}
# Proxy sortant des téléchargements (--proxy) : dans les fichiers de
# configuration de curl / wget, pas sur la ligne de commande (mot de passe
# éventuel invisible dans « ps »). Sans --proxy : variables https_proxy…
proxy_curl() { # écrit $TELE/proxy.curl
  nouveau_tele
  case "$PROXY_SORTANT" in
    "") : > "$TELE/proxy.curl" ;;
    direct|aucun|none) printf 'noproxy = "*"\n' > "$TELE/proxy.curl" ;;
    *) printf 'proxy = "%s"\n' "$PROXY_SORTANT" > "$TELE/proxy.curl" ;;
  esac
}
proxy_wget() { # lignes de wgetrc
  case "$PROXY_SORTANT" in
    "") ;;
    direct|aucun|none) printf 'use_proxy = off\n' ;;
    socks5://*) die "--proxy socks5:// : curl est nécessaire" "--proxy socks5://: curl is required" ;;
    *) printf 'use_proxy = on\nhttps_proxy = %s\n' "$PROXY_SORTANT" ;;
  esac
}
telecharger() { # URL FICHIER ENTETES
  if command -v curl >/dev/null 2>&1; then
    printf 'header = "Authorization: Bearer %s"\n' "$AUTH" > "$TELE/curl.conf"
    proxy_curl
    curl -fsS --proto =https --tlsv1.2 --retry 3 ${CA:+--cacert "$CA"} -K "$TELE/proxy.curl" -K "$TELE/curl.conf" -D "$3" -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    { printf 'header = Authorization: Bearer %s\n' "$AUTH"; proxy_wget; } > "$TELE/wgetrc"
    WGETRC="$TELE/wgetrc" wget -q --https-only ${CA:+--ca-certificate="$CA"} -S -O "$2" "$1" 2>"$3"
  else
    die "curl ou wget est nécessaire pour télécharger l'agent (ou utiliser --binaire)" "curl or wget is required to download the agent (or use --binaire)"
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
FICHIER_DOUBLES="$ROOT_DIR/cles-publiques-v2.txt" # aussi écrit par l'assistant root (SPEC § 579)
cle_valide() { # CLE : base64 de 32 octets
  echo "$1" | grep -Eq '^[A-Za-z0-9+/]{43}=$' && [ "$(printf '%s' "$1" | base64 -d 2>/dev/null | wc -c)" -eq 32 ]
}
CLES_CONNUES=""
if [ -n "$CLE_PUBLIQUE" ]; then
  CLES_CONNUES=$(echo "$CLE_PUBLIQUE" | tr ', ' '\n\n' | sed '/^$/d')
  for k in $CLES_CONNUES; do cle_valide "$k" || die "clé publique invalide : $k" "invalid public key: $k"; done
elif [ -s "$FICHIER_CLES" ]; then
  CLES_CONNUES=$(grep -v '^#' "$FICHIER_CLES" | sed '/^$/d' || true)
fi
SIGNATURE_VERIFIEE=non; VERSION_SIGNEE=""; RETOUR_SIGNE=non; RETOUR_JUSQUA=0; CLE_DOUBLE=""

# Jeton d'enrôlement, sinon token de la machine (--token, ou celui déjà en place).
AUTH="$JETON"
[ -n "$AUTH" ] || AUTH="$TOKEN"
# Le token en place est un fichier de l'agent : jamais lu par root (un lien
# token -> /etc/shadow l'enverrait au serveur), mais sous l'identité de
# l'agent (secret_agent, SPEC § 181 (revue du 10/12)).
if [ -z "$AUTH" ] && [ "$MIRADOR" = oui ]; then
  AUTH=$(secret_agent "$VARLIB/token")
fi
if [ -z "$BINAIRE" ] && [ -n "$AUTH" ]; then
  ARCH=$(architecture) || die "architecture $(uname -m) non prise en charge (amd64, arm64 ou armv7)" "architecture $(uname -m) not supported (amd64, arm64 or armv7)"
  nouveau_tele
  info "Téléchargement de mirador-agent ($ARCH) depuis $SERVEUR" "Downloading mirador-agent ($ARCH) from $SERVEUR"
  telecharger "$SERVEUR/api/agent/v1/install/binary?arch=$ARCH" "$TELE/mirador-agent" "$TELE/entetes" \
    || die "téléchargement impossible : jeton expiré ou déjà utilisé (ou token révoqué), ou adresse de cette machine pas autorisée dans nginx" "download failed: enrolment token expired or already used (or token revoked), or the address of this machine is not allowed in nginx"
  ATTENDU=$(valeur_entete "$TELE/entetes" x-mirador-sha256)
  OBTENU=$(sha256sum "$TELE/mirador-agent" | awk '{print $1}')
  [ -n "$ATTENDU" ] && [ "$ATTENDU" = "$OBTENU" ] || die "empreinte du binaire téléchargé fausse (attendu ${ATTENDU:-?}, obtenu $OBTENU)" "wrong fingerprint for the downloaded binary (expected ${ATTENDU:-?}, got $OBTENU)"
  # Signature : vérifiée AVANT tout lancement du binaire.
  if [ -n "$CLES_CONNUES" ] && [ "$VERIF_SIGNATURE" = oui ]; then
    openssl_recent || die "openssl 3.0 ou plus est nécessaire pour vérifier la signature du binaire (ici : $(openssl version 2>/dev/null || echo 'openssl absent')). Installer openssl 3 (Debian 12, Ubuntu 22.04 ou plus récents), ou, en connaissance de cause, --sans-verification-signature (déconseillé)" "openssl 3.0 or later is required to check the binary signature (here: $(openssl version 2>/dev/null || echo 'openssl missing')). Install openssl 3 (Debian 12, Ubuntu 22.04 or later), or, knowing the risk, --sans-verification-signature (not recommended)"
    SUPPLEMENT=$(supplement_signatures mirador-agent "$OBTENU") || die "signatures de cette version pas reçues : relancer le script" "signatures of this version not received: run the script again"
    GARDE=""; FICHIER_CONNU=""
    if [ -z "$CLE_PUBLIQUE" ]; then # --cle-publique : la clé d'avant ne compte plus
      FICHIER_CONNU=$FICHIER_DOUBLES
      # Fichier du programme : lu sous son identité, jamais par root.
      GARDE=$(sous_compte head -c 4096 -- "$BIN_DIR/nouvelle-cle.json" 2>/dev/null | tr -d '\n' || true)
    fi
    verifier_manifeste "$TELE/entetes" "$TELE/mirador-agent" mirador-agent "$ARCH" "$CLES_CONNUES" "$SUPPLEMENT" "$GARDE" "$FICHIER_CONNU"
    SIGNATURE_VERIFIEE=oui
    info "Signature du binaire vérifiée (version $VERSION_SIGNEE)" "Binary signature verified (version $VERSION_SIGNEE)"
  elif [ -n "$CLES_CONNUES" ]; then
    echo "$(m "ATTENTION : signature du binaire NON vérifiée (--sans-verification-signature)." "WARNING: binary signature NOT verified (--sans-verification-signature).")"
  fi
  BINAIRE="$TELE/mirador-agent"
fi
[ -n "$BINAIRE" ] || die "--binaire est obligatoire (sauf avec --jeton ou une machine déjà enrôlée : téléchargé depuis le serveur)" "--binaire is required (except with --jeton or an already enrolled machine: downloaded from the server)"
[ -f "$BINAIRE" ] || die "binaire introuvable : $BINAIRE" "binary not found: $BINAIRE"
if [ "$SIGNATURE_VERIFIEE" = non ] && [ -n "$CLES_CONNUES" ] && [ "$VERIF_SIGNATURE" = oui ]; then
  echo "$(m "    (binaire local donné par --binaire : signature non vérifiée, c'est votre fichier)" "    (local binary given with --binaire: signature not verified, it is your own file)")"
fi

# SELinux (Rocky, Alma, RHEL, Fedora ; SPEC § 169) : systemd refuse de lancer
# un binaire étiqueté var_lib_t (« 203/EXEC Permission denied »). Les dossiers
# des binaires sont étiquetés bin_t ; une nouvelle version écrite par l'agent
# (mise à jour) prend l'étiquette de son dossier. Règle durable avec semanage
# (policycoreutils-python-utils) ; sinon chcon (perdue après un « restorecon »
# de tout le système : relancer ce script).
selinux_actif() { command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled; }
selinux_binaires() {
  selinux_actif || return 0
  dossier_sans_lien "$BIN_DIR" # restorecon / chcon : jamais à travers un lien
  if command -v semanage >/dev/null 2>&1; then
    for d in "$BIN_DIR" "$ROOT_DIR"; do
      semanage fcontext -a -t bin_t "$d(/.*)?" 2>/dev/null || semanage fcontext -m -t bin_t "$d(/.*)?"
    done
    restorecon -R "$BIN_DIR" "$ROOT_DIR"
  else
    chcon -R -t bin_t "$BIN_DIR" "$ROOT_DIR" \
      || die "SELinux : étiquette bin_t impossible (installer policycoreutils-python-utils)" "SELinux: cannot set the bin_t label (install policycoreutils-python-utils)"
    echo "$(m "   SELinux : étiquette posée avec chcon (semanage absent : relancer ce script après un restorecon complet)" "   SELinux: label set with chcon (semanage missing: run this script again after a full restorecon)")"
  fi
}

# Mémoire maximale du service : dnf5 (Fedora) et zypper (openSUSE) prennent
# ~150 Mo pendant le calcul des mises à jour (moins d'une seconde toutes les
# 6 h), compté avec l'agent : 300 Mo au lieu de 150 (SPEC § 169).
MEMOIRE_MAX=150M
if [ -x /usr/bin/dnf5 ] || [ -x /usr/bin/zypper ]; then
  MEMOIRE_MAX=300M
fi

# ---------------------------------------------------------------- utilisateur et dossiers
info "Utilisateur système $UTILISATEUR" "System user $UTILISATEUR"
if ! id "$UTILISATEUR" >/dev/null 2>&1; then
  useradd --system --no-create-home --home-dir "$VARLIB" --shell /usr/sbin/nologin "$UTILISATEUR"
fi
install -d -o root -g "$UTILISATEUR" -m 0750 "$ETC"
if [ "$TRAFIC_WEB" = oui ]; then
  info "Trafic web : droit de lecture des journaux d'accès" "Web traffic: read access to access logs"
  acl_trafic_web
fi
if [ -n "$CA" ] && [ "$CA" != "$ETC/ca.pem" ]; then
  install -o root -g root -m 0644 "$CA" "$ETC/ca.pem" # public : l'agent le lit
  CA=$ETC/ca.pem
fi
# $VARLIB (dans /var/lib, à root : l'agent ne peut pas le remplacer) : jamais
# un lien. bin, à l'intérieur, appartient à l'agent : créé et réglé SOUS SON
# IDENTITÉ, jamais par « install -d » en root, qui suivrait un lien
# bin -> /etc/systemd/system et donnerait sa cible à l'agent (SPEC § 181
# (revue du 10/12)).
dossier_sans_lien "$VARLIB"
install -d -o "$UTILISATEUR" -g "$UTILISATEUR" -m 0750 "$VARLIB"
dossier_sans_lien "$BIN_DIR"
sous_compte sh -c 'if [ ! -d "$1" ]; then mkdir -m 0750 -- "$1"; fi && chmod 0750 -- "$1"' sh "$BIN_DIR" \
  || die "dossier $BIN_DIR inutilisable par $UTILISATEUR" "folder $BIN_DIR not usable by $UTILISATEUR"
dossier_sans_lien "$BIN_DIR"
install -d -o root -g root -m 0755 "$ROOT_DIR"

# ---------------------------------------------------------------- version du binaire
# Lancé SOUS LE COMPTE de l'agent, jamais en root (revue du 28/11), et
# seulement après la vérification de signature. Copie à root dans un dossier
# lisible par l'agent (celui du téléchargement est réservé à root).
ESSAI=$(mktemp -d)
chmod 0755 "$ESSAI"
install -o root -g root -m 0755 "$BINAIRE" "$ESSAI/mirador-agent"
VERSION=$(sous_compte timeout 30 "$ESSAI/mirador-agent" -version 2>/dev/null | awk '{print $2}') || true
[ -n "$VERSION" ] || die "le binaire ne se lance pas : fichier abîmé, ou mauvaise architecture (cette machine : $(uname -m))" "the binary does not start: damaged file, or wrong architecture (this machine: $(uname -m))"
echo "$VERSION" | grep -Eq '^[A-Za-z0-9._-]{1,40}$' || die "version illisible : $VERSION" "unreadable version: $VERSION"
if [ "$SIGNATURE_VERIFIEE" = oui ]; then
  [ "$VERSION" = "$VERSION_SIGNEE" ] || die "le binaire annonce la version $VERSION, son manifeste signé la version $VERSION_SIGNEE : refusé" "the binary reports version $VERSION, its signed manifest version $VERSION_SIGNEE: refused"
  # Pas de retour vers une version plus ancienne que celle en place (une
  # vieille version signée peut avoir une faille connue), sauf retour
  # arrière signé encore valable, ou --accepter-version-ancienne.
  # Version en place : celle de la copie root de l'assistant ($ROOT_DIR, à
  # root, mise à jour avec l'agent sauf --sans-maj-racine), lancée sous le
  # compte de l'agent comme plus haut. Le lien bin/current est choisi par
  # l'agent : un agent compromis y mettrait « mirador-agent-0.0.1 » pour faire
  # accepter une vieille version. Il ne sert donc qu'à RELEVER le seuil
  # (plus_recente) : au pire, l'installation est refusée, jamais une version
  # plus ancienne que la copie root acceptée (SPEC § 181 (revue du 10/12)).
  EN_PLACE=""
  if [ -f "$ROOT_DIR/mirador-agent" ]; then
    EN_PLACE=$(sous_compte timeout 30 "$ROOT_DIR/mirador-agent" -version 2>/dev/null | awk 'NR==1{print $2}' || true)
  fi
  LIEN_AGENT=$(sous_compte readlink -- "$BIN_DIR/current" 2>/dev/null | sed -n '1s/^mirador-agent-//p' || true)
  EN_PLACE=$(plus_recente "$EN_PLACE" "$LIEN_AGENT")
  if [ "$VERSION_ANCIENNE" = non ] && version_plus_ancienne "$VERSION" "$EN_PLACE"; then
    if [ "$RETOUR_SIGNE" = oui ] && [ "$RETOUR_JUSQUA" -gt "$(date +%s)" ]; then
      info "Retour à la version $VERSION (retour arrière signé)" "Going back to version $VERSION (signed rollback)"
    else
      die "le serveur envoie la version $VERSION, plus ancienne que celle en place ($EN_PLACE) : refusé. Si c'est voulu : --accepter-version-ancienne" "the server sends version $VERSION, older than the installed one ($EN_PLACE): refused. If this is intended: --accepter-version-ancienne"
    fi
  fi
fi

afficher_detection

# Écritures dans les dossiers de l'agent : faites SOUS SON IDENTITÉ (runuser),
# contenu passé par l'entrée standard. Un agent compromis qui y aurait posé
# un lien (ex. token.tmp -> /etc/passwd) ne peut ainsi toucher que ses
# propres fichiers, jamais un fichier de root (revue de sécurité du 11/11).
ecrire_agent() { # FICHIER MODE < contenu
  sous_compte sh -c 'umask 077; rm -f -- "$1.tmp" && cat > "$1.tmp" && chmod "$2" "$1.tmp" && mv -f -- "$1.tmp" "$1"' sh "$1" "$2"
}

info "Binaire $VERSION" "Binary $VERSION"
# Mise à jour automatique encore à l'essai (10 min) : oubliée. Sinon l'agent,
# en la confirmant ou en l'annulant, reviendrait sur la version posée ici
# (bug n° 8 du 25/12).
sous_compte rm -f -- "$BIN_DIR/essai.json"
ecrire_agent "$BIN_DIR/mirador-agent-$VERSION" 0755 < "$BINAIRE" || die "copie du binaire impossible" "cannot copy the binary"
sous_compte sh -c 'ln -sfn "$1" "$2/current.nouveau" && mv -Tf "$2/current.nouveau" "$2/current"' \
  sh "mirador-agent-$VERSION" "$BIN_DIR" || die "lien current impossible" "cannot create the current link"
# Copie root de l'assistant : jamais modifiable par l'agent.
install -o root -g root -m 0755 "$BINAIRE" "$ROOT_DIR/mirador-agent"
selinux_binaires

# ---------------------------------------------------------------- token
if [ "$MIRADOR" = oui ]; then
  # Fichiers de l'agent (il écrit lui-même son token après l'enrôlement),
  # écrits sous son identité (voir ecrire_agent).
  if [ -n "$TOKEN" ]; then
    printf '%s\n' "$TOKEN" | ecrire_agent "$VARLIB/token" 0600 || die "écriture du token impossible" "cannot write the token"
    sous_compte rm -f -- "$VARLIB/jeton"
  elif [ -n "$JETON" ]; then
    if [ -n "$(secret_agent "$VARLIB/token")" ]; then
      info "Token déjà présent : jeton ignoré (machine déjà enrôlée)" "Token already present: enrolment token ignored (machine already enrolled)"
    else
      printf '%s\n' "$JETON" | ecrire_agent "$VARLIB/jeton" 0600 || die "écriture du jeton impossible" "cannot write the enrolment token"
    fi
  fi
else
if [ -z "$TOKEN" ] && [ -r "$ETC/token" ]; then
  TOKEN=$(tr -d '[:space:]' < "$ETC/token")
  [ -n "$TOKEN" ] && info "Token existant repris" "Existing token kept"
fi
if [ -z "$TOKEN" ]; then
  TOKEN=$(openssl rand -hex 24 2>/dev/null || head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  info "Nouveau token généré" "New token generated"
fi
umask 027
printf '%s\n' "$TOKEN" > "$ETC/token.tmp"
chown root:"$UTILISATEUR" "$ETC/token.tmp"; chmod 0640 "$ETC/token.tmp"
mv -f "$ETC/token.tmp" "$ETC/token"

fi

# ---------------------------------------------------------------- clés de signature
# Clés PUBLIQUES qui vérifient les mises à jour (SPEC § 18.25) : fichier root
# 0644, lisible par l'agent, jamais modifiable par lui ni par le serveur.
# Posées une fois ; changées seulement avec --cle-publique (rotation voulue
# par l'administrateur). Une clé publique n'est pas un secret.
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
recuperer_cles() { # adresse publique, sans jeton ; 1 Kio au plus
  if command -v curl >/dev/null 2>&1; then
    proxy_curl
    curl -fsS --proto =https --tlsv1.2 --retry 3 ${CA:+--cacert "$CA"} -K "$TELE/proxy.curl" "$SERVEUR/api/agent/v1/cles" 2>/dev/null | head -c 1024
  elif command -v wget >/dev/null 2>&1; then
    nouveau_tele; proxy_wget > "$TELE/wgetrc.cles"
    WGETRC="$TELE/wgetrc.cles" wget -q --https-only ${CA:+--ca-certificate="$CA"} -O - "$SERVEUR/api/agent/v1/cles" 2>/dev/null | head -c 1024
  fi
}
if [ "$MIRADOR" = oui ]; then
  CLES=""
  if [ -n "$CLE_PUBLIQUE" ]; then
    CLES=$(echo "$CLE_PUBLIQUE" | tr ', ' '\n\n' | sed '/^$/d')
    ORIGINE="option --cle-publique"
  elif [ -s "$FICHIER_CLES" ]; then
    ORIGINE=""
    info "Clé de signature déjà posée : inchangée (--cle-publique pour la changer)" "Signing key already in place: unchanged (--cle-publique to change it)"
  else
    nouveau_tele # créé ici, pas dans le sous-shell (effacé à la sortie)
    CLES=$(recuperer_cles | tr -d '\r' | sed '/^$/d' || true)
    ORIGINE="serveur $SERVEUR"
  fi
  if [ -n "$ORIGINE" ]; then
    if [ -z "$CLES" ]; then
      echo "$(m "ATTENTION : aucune clé publique de signature (à régler dans l'interface :" "WARNING: no public signing key (set it in the web interface:")"
      echo "$(m "  Mises à jour des agents › Clé publique, puis relancer ce script)." "  Agent updates › Public signing key, then run this script again).")"
      echo "$(m "  Sans clé, l'agent refuse toute mise à jour (le reste fonctionne)." "  Without a key, the agent refuses all updates (everything else works).")"
    else
      [ "$(echo "$CLES" | wc -l)" -le 2 ] || die "deux clés publiques au plus" "two public keys at most"
      for k in $CLES; do cle_valide "$k" || die "clé publique invalide : $k" "invalid public key: $k"; done
      { echo "# Clés PUBLIQUES de signature des versions de mirador-agent ($ORIGINE)"
        echo "# Fichier root : l'agent le lit, ne peut pas le modifier."
        echo "$CLES"; } > "$FICHIER_CLES.tmp"
      chown root:root "$FICHIER_CLES.tmp"; chmod 0644 "$FICHIER_CLES.tmp"
      mv -f "$FICHIER_CLES.tmp" "$FICHIER_CLES"
      # Clé changée à la main : la clé double annoncée par l'ancienne ne vaut
      # plus (SPEC § 579), sinon l'agent refuserait toutes les versions.
      rm -f "$FICHIER_DOUBLES"
      sous_compte rm -f -- "$BIN_DIR/nouvelle-cle.json"
      info "Clé de signature posée ($ORIGINE)" "Signing key installed ($ORIGINE)"
    fi
  fi
  poser_cle_double
  if [ -s "$FICHIER_CLES" ]; then
    for k in $(grep -v '^#' "$FICHIER_CLES"); do
      echo "$(m "    empreinte $(empreinte_cle "$k") : à comparer avec l'interface (Mises à jour des agents)" "    fingerprint $(empreinte_cle "$k"): compare it with the web interface (Agent updates)")"
    done
  fi
fi

# ---------------------------------------------------------------- configuration
info "Vérification de la configuration (en tant que $UTILISATEUR)" "Checking the configuration (as $UTILISATEUR)"
# Depuis la copie root du binaire ($ESSAI, à root), jamais bin/current : un
# agent compromis pourrait réécrire ce dernier juste avant que root démarre
# les services (SPEC § 181 (revue du 10/12)). Même contenu.
# La nouvelle configuration ne remplace l'ancienne qu'une fois acceptée. Un
# réglage repris que cette version ne connaît pas est retiré (et cité) : une
# clé inconnue empêche le démarrage.
while :; do
  config_agent > "$ETC/agent.conf.tmp"
  chown root:"$UTILISATEUR" "$ETC/agent.conf.tmp"; chmod 0640 "$ETC/agent.conf.tmp"
  if sortie=$(sous_compte "$ESSAI/mirador-agent" -verifier -config "$ETC/agent.conf.tmp" 2>&1); then
    printf '%s\n' "$sortie"
    break
  fi
  k=$(cle_inconnue "$sortie")
  if [ -z "$k" ]; then
    printf '%s\n' "$sortie" >&2
    rm -f -- "$ETC/agent.conf.tmp"
    die "configuration refusée (voir le message ci-dessus)" "configuration refused (see the message above)"
  fi
  REPRIS=$(printf '%s\n' "$REPRIS" | grep -v "^$k=" || true)
  echo "$(m "ATTENTION : $k, inconnu de la version $VERSION, n'est pas repris." "WARNING: $k is unknown to version $VERSION and is not kept.")"
done
mv -f "$ETC/agent.conf.tmp" "$ETC/agent.conf"
umask 022
if [ -n "$REPRIS" ]; then
  info "Réglages posés à la main, repris : $(noms_reglages "$REPRIS")" "Settings made by hand, kept: $(noms_reglages "$REPRIS")"
fi

# ---------------------------------------------------------------- proxy Docker
# relais_joignable : le relais répond-il à /_ping, par le chemin de l'agent
# (127.0.0.1:PORT, puis Docker vers l'adresse fixe) ? 5 essais, sans curl.
relais_joignable() {
  local i
  for i in 1 2 3 4 5; do
    if timeout 3 bash -c "exec 3<>/dev/tcp/127.0.0.1/$PROXY_PORT && printf 'GET /_ping HTTP/1.0\r\n\r\n' >&3 && head -c 12 <&3" 2>/dev/null \
         | grep -q ' 200'; then
      return 0
    fi
    sleep 1
  done
  return 1
}
# retirer_filtre_relais : arrête l'unité des règles du relais (son arrêt
# retire les règles) et la supprime, si elle existe.
retirer_filtre_relais() {
  if [ -f "$UNITES/mirador-agent-relais.service" ]; then
    systemctl disable --now mirador-agent-relais.service >/dev/null 2>&1 || true
    rm -f "$UNITES/mirador-agent-relais.service"
    systemctl daemon-reload
  fi
}
if [ "$USE_DOCKER" = oui ] && [ -z "$DOCKER_PROXY" ]; then
  # Réseau dédié : adresse fixe, pont nommé, conteneurs isolés entre eux.
  if docker network inspect "$PROXY_RESEAU" >/dev/null 2>&1; then
    plage_actuelle=$(docker network inspect "$PROXY_RESEAU" -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}')
    [ "$plage_actuelle" = "$PROXY_PLAGE" ] \
      || die "le réseau Docker $PROXY_RESEAU existe déjà avec la plage $plage_actuelle (attendue $PROXY_PLAGE) : relancer avec --docker-reseau $plage_actuelle" "the Docker network $PROXY_RESEAU already exists with range $plage_actuelle (expected $PROXY_PLAGE): run again with --docker-reseau $plage_actuelle"
  else
    info "Réseau Docker $PROXY_RESEAU ($PROXY_PLAGE, pont $PROXY_PONT)" "Docker network $PROXY_RESEAU ($PROXY_PLAGE, bridge $PROXY_PONT)"
    docker network create --driver bridge --subnet "$PROXY_PLAGE" --gateway "$PROXY_PASSERELLE" \
      -o com.docker.network.bridge.name="$PROXY_PONT" \
      -o com.docker.network.bridge.enable_icc=false \
      --label mirador=relais-docker "$PROXY_RESEAU" >/dev/null \
      || die "création du réseau $PROXY_RESEAU impossible (plage déjà prise ? --docker-reseau AUTRE_PLAGE)" "cannot create the network $PROXY_RESEAU (range already in use? --docker-reseau OTHER_RANGE)"
  fi
  # Configuration HAProxy (liste blanche) : fichier root 0644, monté en
  # lecture seule dans le conteneur ; son empreinte (avec l'image) est posée
  # en étiquette sur le conteneur pour savoir s'il faut le recréer.
  config_relais > "$PROXY_CONFIG.tmp"
  chown root:root "$PROXY_CONFIG.tmp"; chmod 0644 "$PROXY_CONFIG.tmp"
  mv -f "$PROXY_CONFIG.tmp" "$PROXY_CONFIG"
  EMPREINTE_RELAIS=$({ cat "$PROXY_CONFIG"; echo "$PROXY_IMAGE"; } | sha256sum | cut -c1-16)
  # Relais déjà en place, au bon endroit, même configuration ? Sinon
  # (ancienne installation : pont par défaut, adresse changée, relais réglé
  # par variables avant le 28/11, conteneur arrêté) : recréé.
  place=""; etiquette=""
  if docker inspect "$PROXY_NOM" >/dev/null 2>&1; then
    place=$(docker inspect "$PROXY_NOM" -f '{{range $n, $r := .NetworkSettings.Networks}}{{$n}}={{$r.IPAddress}} {{end}}')
    etiquette=$(docker inspect "$PROXY_NOM" -f '{{index .Config.Labels "mirador.relais"}}' 2>/dev/null || true)
  fi
  if [ "$place" = "$PROXY_RESEAU=$PROXY_IP " ] && [ "$etiquette" = "$EMPREINTE_RELAIS" ]; then
    info "Relais Docker $PROXY_NOM déjà en place ($PROXY_IP)" "Docker relay $PROXY_NOM already in place ($PROXY_IP)"
    # Limite de mémoire remise à jour (ancienne installation : 32 Mio).
    docker update --memory "$PROXY_MEMOIRE" --memory-swap "$PROXY_MEMOIRE" "$PROXY_NOM" >/dev/null \
      || echo "$(m "   (limite de mémoire du relais non changée : docker update a échoué)" "   (relay memory limit not changed: docker update failed)")"
  else
    if docker inspect "$PROXY_NOM" >/dev/null 2>&1; then docker rm -f "$PROXY_NOM" >/dev/null; fi
    info "Relais Docker en lecture seule, liste blanche ($PROXY_IMAGE, 127.0.0.1:$PROXY_PORT -> $PROXY_IP:2375)" "Read-only Docker relay, allow list ($PROXY_IMAGE, 127.0.0.1:$PROXY_PORT -> $PROXY_IP:2375)"
    # L'image lance HAProxy avec NOTRE configuration (-f) au lieu de la
    # sienne : son entrée (docker-entrypoint.sh) ajoute seulement « -W -db ».
    docker run -d --name "$PROXY_NOM" --restart unless-stopped \
      --label "mirador.relais=$EMPREINTE_RELAIS" \
      --network "$PROXY_RESEAU" --ip "$PROXY_IP" \
      -p "127.0.0.1:$PROXY_PORT:2375" \
      --read-only --tmpfs /run --tmpfs /tmp \
      --security-opt no-new-privileges:true --memory "$PROXY_MEMOIRE" --memory-swap "$PROXY_MEMOIRE" \
      -v /var/run/docker.sock:/var/run/docker.sock:ro \
      -v "$PROXY_CONFIG:/usr/local/etc/haproxy/mirador.cfg:ro" \
      "$PROXY_IMAGE" haproxy -f /usr/local/etc/haproxy/mirador.cfg >/dev/null \
      || die "démarrage du relais Docker impossible (docker logs $PROXY_NOM)" "cannot start the Docker relay (docker logs $PROXY_NOM)"
  fi
  # Relais réservé aux comptes root et mirador-agent (règles iptables).
  if [ "$FILTRE_RELAIS" = oui ] && [ -n "$IPT" ]; then
    systemctl stop mirador-agent-relais.service 2>/dev/null || true # anciennes règles retirées
    unite_relais > "$UNITES/mirador-agent-relais.service"
    chmod 0644 "$UNITES/mirador-agent-relais.service"
    systemctl daemon-reload
    if systemctl enable --now mirador-agent-relais.service >/dev/null 2>&1; then
      info "Relais Docker réservé aux comptes root et $UTILISATEUR (iptables, chaîne MIRADOR-RELAIS)" "Docker relay restricted to the root and $UTILISATEUR accounts (iptables, chain MIRADOR-RELAIS)"
    else
      echo "$(m "   ATTENTION : règles iptables du relais refusées (journalctl -u mirador-agent-relais) :" "   WARNING: iptables rules of the relay refused (journalctl -u mirador-agent-relais):")"
      echo "$(m "   tout compte local de cette machine peut lire l'API Docker par le relais." "   any local account on this machine can read the Docker API through the relay.")"
    fi
  else
    retirer_filtre_relais
    if [ "$FILTRE_RELAIS" = oui ]; then
      echo "$(m "   ATTENTION : iptables absent : tout compte local de cette machine peut lire l'API" "   WARNING: iptables missing: any local account on this machine can read the")"
      echo "$(m "   Docker par le relais (127.0.0.1:$PROXY_PORT)." "   Docker API through the relay (127.0.0.1:$PROXY_PORT).")"
    fi
  fi
  if ! relais_joignable; then
    echo "$(m "   ATTENTION : le relais Docker ne répond pas (127.0.0.1:$PROXY_PORT -> $PROXY_IP:2375)." "   WARNING: the Docker relay does not answer (127.0.0.1:$PROXY_PORT -> $PROXY_IP:2375).")"
    echo "$(m "   Cause habituelle : un pare-feu qui bloque la SORTIE (OUTPUT en DROP)." "   Usual cause: a firewall that blocks OUTGOING traffic (OUTPUT policy DROP).")"
    echo "$(m "   Règle à ajouter (puis à rendre permanente) :" "   Rule to add (then make it permanent):")"
    echo "     iptables -I OUTPUT 1 -o $PROXY_PONT -s $PROXY_PASSERELLE -d $PROXY_IP -p tcp --dport 2375 -j ACCEPT"
    echo "$(m "   (sans elle : pas de métriques ni de logs Docker, alerte « Docker : démon injoignable »)" "   (without it: no Docker metrics or logs, and a 'Docker daemon unreachable' alert)")"
  fi
else
  # Pas de relais créé par ce script (sans Docker, ou --docker-proxy) :
  # règles d'une installation précédente retirées.
  retirer_filtre_relais
fi

# ---------------------------------------------------------------- unités systemd
info "Unités systemd" "systemd units"
# Dossier du résultat de l'assistant root : créé à chaque démarrage par
# systemd-tmpfiles (avant les services), groupe mirador-agent transmis aux
# fichiers créés dedans (bit setgid).
printf 'd /run/mirador-agent 2750 root %s -\n' "$UTILISATEUR" > "$TMPFILES"
chmod 0644 "$TMPFILES"
systemd-tmpfiles --create "$TMPFILES"
unite_agent | sed "s/^MemoryMax=150M\$/MemoryMax=$MEMOIRE_MAX/" > "$UNITES/mirador-agent.service"
unite_root   > "$UNITES/mirador-agent-root.service"
timer_root   > "$UNITES/mirador-agent-root.timer"
chemin_root  > "$UNITES/mirador-agent-root.path"
unite_retour > "$UNITES/mirador-agent-retour.service"
chmod 0644 "$UNITES"/mirador-agent*.service "$UNITES/mirador-agent-root.timer" "$UNITES/mirador-agent-root.path"
systemctl daemon-reload
systemctl enable --now mirador-agent-root.timer >/dev/null
systemctl enable --now mirador-agent-root.path >/dev/null || echo "$(m "   (relance à la demande indisponible : l'assistant passe toutes les 15 min)" "   (on-demand refresh unavailable: the root helper runs every 15 min)")"
systemctl start mirador-agent-root.service || echo "$(m "   (assistant root en échec : journalctl -u mirador-agent-root)" "   (root helper failed: journalctl -u mirador-agent-root)")"
systemctl enable mirador-agent.service >/dev/null
systemctl reset-failed mirador-agent.service 2>/dev/null || true
systemctl restart mirador-agent.service

info "Attente du démarrage" "Waiting for startup"
sleep 5
systemctl is-active --quiet mirador-agent.service \
  || die "mirador-agent ne tourne pas : journalctl -u mirador-agent -n 40 --no-pager" "mirador-agent is not running: journalctl -u mirador-agent -n 40 --no-pager"

# ---------------------------------------------------------------- consignes mirador
if [ "$MIRADOR" = oui ]; then
  echo
  echo "================================================================"
  echo "$(m " mirador-agent $VERSION installé sur $NOM (mode mirador-server)" " mirador-agent $VERSION installed on $NOM (mirador-server mode)")"
  echo "================================================================"
  echo
  if [ -n "$(secret_agent "$VARLIB/jeton")" ]; then
    echo "$(m " L'agent attend son approbation : dans l'interface de Mirador, page Machines," " The agent is waiting for approval: in the Mirador web interface, Machines page,")"
    echo "$(m " approuver « $NOM »." " approve '$NOM'.")"
  fi
  echo "$(m " Mises à jour automatiques : $MAJ_AUTO" " Automatic updates: $([ "$MAJ_AUTO" = oui ] && echo yes || echo no)")"
  echo "$(m " Suivi : journalctl -u mirador-agent -f" " Follow the logs: journalctl -u mirador-agent -f")"
  echo
  exit 0
fi

# ---------------------------------------------------------------- consignes (mode direct)
echo
echo "================================================================"
echo "$(m " mirador-agent $VERSION installé sur $NOM (mode direct)" " mirador-agent $VERSION installed on $NOM (direct mode)")"
echo "================================================================"
echo
echo "$(m " Autoriser ce token dans le proxy devant VictoriaMetrics / VictoriaLogs." " Allow this token in the proxy in front of VictoriaMetrics / VictoriaLogs.")"
echo "$(m " Exemple pour une « map » nginx (token -> nom de la machine) :" " Example for an nginx 'map' (token -> machine name):")"
echo
printf '    "Bearer %s"    "%s";\n' "$TOKEN" "$NOM"
echo
echo "$(m " Tant que le token n'est pas autorisé, l'agent reçoit des 403 : il garde les" " Until the token is allowed, the agent gets 403 errors: it keeps the")"
echo "$(m " métriques en mémoire (8 Mio, environ 19 h) et réessaie, rien n'est perdu." " metrics in memory (8 MiB, about 19 h) and retries, nothing is lost.")"
echo
echo "$(m " Vérification, deux minutes après :" " Check, two minutes later:")"
echo "    journalctl -u mirador-agent --since '3 min ago' --no-pager"
echo
