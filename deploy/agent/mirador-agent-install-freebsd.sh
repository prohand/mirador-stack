#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# mirador-agent-install-freebsd.sh — installation de mirador-agent sous FreeBSD
#
# FreeBSD 14 et 15 (amd64, arm64), en sh POSIX (pas de bash) :
#   - utilisateur système « mirador-agent » (sans droits root) ;
#   - binaire dans /usr/local/sbin/mirador-agent (root, non modifiable par l'agent) ;
#   - configuration dans /usr/local/etc/mirador-agent ;
#   - état (token, tampon, position du syslog) dans /var/db/mirador-agent ;
#   - service rc.d « mirador_agent » lancé par daemon(8) (relance s'il s'arrête,
#     messages dans syslog).
# Mode mirador-server seulement (enrôlement par jeton, configuration dans
# l'interface). Pas de mise à jour automatique (SPEC § 175) : relancer ce
# script avec le token de la machine pour mettre l'agent à jour.
#
# Usage :
#   fetch -o mirador-agent-install-freebsd.sh https://mirador.example.org/api/agent/v1/install/freebsd
#   MIRADOR_JETON=mirador_enrol_… sh mirador-agent-install-freebsd.sh --serveur https://mirador.example.org
#       (jeton par variable : invisible dans « ps » ; --jeton reste accepté)
#
# Options :
#   --serveur URL      adresse de mirador-server OBLIGATOIRE (https://)
#   --jeton VALEUR     jeton d'enrôlement (*Machines › Ajouter*)
#   --token VALEUR     token imposé (« mirador-server token NOM »)
#   --nom NOM          nom de la machine (défaut : nom mémorisé, sinon hostname court)
#   --site NOM         site proposé (sinon choisi dans l'interface)
#   --env NOM          type proposé (sinon choisi dans l'interface)
#   --binaire FICHIER  binaire mirador-agent-freebsd-ARCH à installer (sinon
#                      téléchargé depuis mirador-server, empreinte vérifiée)
#   --sha256 EMPREINTE empreinte attendue du binaire (fichier SHA256SUMS d'une
#                      version publiée) : refus si elle diffère
#   --ca FICHIER       autorité de certification interne (PEM) du serveur, copiée
#                      dans /usr/local/etc/mirador-agent/ca.pem (MIRADOR_CA)
#   --proxy URL        proxy HTTP(S) sortant (http://hôte:port, https://, socks5://,
#                      identifiant facultatif), ou « direct » ; gardé d'un passage
#                      à l'autre (MIRADOR_PROXY). Modifiable ensuite dans l'interface
#   --sans-logs        ne pas envoyer les logs (/var/log/messages)
#   --sans-metriques   ne pas envoyer les métriques de la machine
#   --avec-logs, --avec-metriques
#                      l'inverse : sans aucune de ces options, le choix fait à
#                      l'installation est gardé quand le script est relancé
#   --afficher-config  affiche la configuration et s'arrête
#   --desinstaller     arrête et supprime mirador-agent
#   --langue fr|en     langue des messages (défaut : selon LANG)
#
# Outils : ceux du système de base, plus curl (pkg install curl) pour
# télécharger le binaire (fetch ne sait pas envoyer le jeton dans un en-tête).
# Rejouable : un second passage reprend le token et les réglages en place, y
# compris ceux ajoutés à la main dans agent.conf (ils sont cités).

set -eu
umask 022

# ---------------------------------------------------------------- constantes
UTILISATEUR=mirador-agent
ETC=/usr/local/etc/mirador-agent
VARDB=/var/db/mirador-agent
BINAIRE_CIBLE=/usr/local/sbin/mirador-agent
RCD=/usr/local/etc/rc.d/mirador_agent

SERVEUR=""; JETON=""; TOKEN=""; NOM=""; SITE=""; ENV_=""; BINAIRE=""; SHA256=""
CA=""; PROXY_SORTANT=""; LOGS=""; METRIQUES=""; MODE=installer; TELE=""

# Langue : français si LC_ALL, LC_MESSAGES ou LANG commence par « fr ».
LANGUE=en
case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in fr*) LANGUE=fr ;; esac
prec=""
for a in "$@"; do
  if [ "$prec" = --langue ]; then
    case "$a" in fr|en) LANGUE=$a ;; esac
  fi
  prec=$a
done

# m FR EN : le texte dans la langue choisie.
m() { if [ "$LANGUE" = fr ]; then printf '%s' "$1"; else printf '%s' "$2"; fi; }
die() { echo "$(m "ERREUR :" "ERROR:") $(m "$1" "$2")" >&2; exit 1; }
info() { echo "==> $(m "$1" "$2")"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --serveur)         SERVEUR="${2:-}"; shift 2 ;;
    --jeton)           JETON="${2:-}"; shift 2 ;;
    --token)           TOKEN="${2:-}"; shift 2 ;;
    --nom)             NOM="${2:-}"; shift 2 ;;
    --site)            SITE="${2:-}"; shift 2 ;;
    --env)             ENV_="${2:-}"; shift 2 ;;
    --binaire)         BINAIRE="${2:-}"; shift 2 ;;
    --sha256)          SHA256="${2:-}"; shift 2 ;;
    --ca)              CA="${2:-}"; shift 2 ;;
    --proxy)           PROXY_SORTANT="${2:-}"; shift 2 ;;
    --sans-logs)       LOGS=non; shift ;;
    --sans-metriques)  METRIQUES=non; shift ;;
    --avec-logs)       LOGS=oui; shift ;;
    --avec-metriques)  METRIQUES=oui; shift ;;
    --afficher-config) MODE=afficher; shift ;;
    --desinstaller)    MODE=desinstaller; shift ;;
    --langue)          shift 2 ;;
    -h|--help)         sed -n '2,/^$/p' "$0"; exit 0 ;;
    *)                 die "option inconnue : $1 (voir --help)" "unknown option: $1 (see --help)" ;;
  esac
done
# Jeton par variable d'environnement : absent de « ps ».
if [ -z "$JETON" ] && [ -n "${MIRADOR_JETON:-}" ]; then
  JETON=$MIRADOR_JETON
fi
unset MIRADOR_JETON 2>/dev/null || true

[ "$(uname -s)" = FreeBSD ] || die "FreeBSD uniquement (Linux : mirador-agent-install.sh)" "FreeBSD only (Linux: mirador-agent-install.sh)"
[ "$(id -u)" -eq 0 ] || die "à lancer en root" "must be run as root"

# ---------------------------------------------------------------- désinstallation
if [ "$MODE" = desinstaller ]; then
  info "Arrêt et suppression de mirador-agent" "Stopping and removing mirador-agent"
  if [ -x "$RCD" ] && service mirador_agent onestatus >/dev/null 2>&1; then RELANCER=oui; fi
if [ -x "$RCD" ]; then service mirador_agent onestop >/dev/null 2>&1 || true; fi
  sysrc -x mirador_agent_enable >/dev/null 2>&1 || true
  rm -f "$RCD" "$BINAIRE_CIBLE"
  rm -f "$ETC/agent.conf" "$ETC/ca.pem"
  rmdir "$ETC" 2>/dev/null || true
  rm -rf -- "$VARDB" /var/run/mirador-agent
  pw userdel "$UTILISATEUR" 2>/dev/null || true
  echo "$(m "mirador-agent supprimé. Pensez à supprimer la machine dans l'interface de Mirador." "mirador-agent removed. Remember to delete the machine in the Mirador web interface.")"
  exit 0
fi

if [ "$MODE" = afficher ]; then
  # Mot de passe éventuel du proxy masqué.
  sed -E 's#^(MIRADOR_PROXY=[a-z0-9]+://[^:@/]*:)[^@]*@#\1***@#' "$ETC/agent.conf" 2>/dev/null \
    || die "aucune configuration ($ETC/agent.conf)" "no configuration ($ETC/agent.conf)"
  echo
  cat "$RCD" 2>/dev/null || true
  exit 0
fi

# ---------------------------------------------------------------- vérifications
# Reprise de l'installation précédente : rien n'est perdu en relançant.
if [ -r "$ETC/agent.conf" ]; then
  lire() { sed -n "s/^$1=//p" "$ETC/agent.conf" | head -1; }
  [ -n "$SERVEUR" ] || SERVEUR=$(lire MIRADOR_SERVEUR)
  [ -n "$NOM" ] || NOM=$(lire MIRADOR_NOM)
  [ -n "$SITE" ] || SITE=$(lire MIRADOR_SITE)
  [ -n "$ENV_" ] || ENV_=$(lire MIRADOR_ENV)
  [ -n "$CA" ] || CA=$(lire MIRADOR_CA)
  [ -n "$PROXY_SORTANT" ] || PROXY_SORTANT=$(lire MIRADOR_PROXY)
  # Choix déjà en place (bug n° 24 du 25/12 : relancer le script renvoyait
  # les logs malgré --sans-logs).
  [ -n "$LOGS" ] || LOGS=$(lire MIRADOR_JOURNAL)
  [ -n "$METRIQUES" ] || METRIQUES=$(lire MIRADOR_METRIQUES)
fi
[ "$LOGS" = non ] || LOGS=oui
[ "$METRIQUES" = non ] || METRIQUES=oui
[ -n "$SERVEUR" ] || die "--serveur est obligatoire" "--serveur is required"
printf '%s' "$SERVEUR" | grep -Eq '^https://[][A-Za-z0-9.:-]+(/[A-Za-z0-9._/-]*)?$' \
  || die "--serveur : adresse https:// attendue" "--serveur: an https:// address is expected"
SERVEUR=${SERVEUR%/}
[ -z "$NOM" ] && NOM=$(hostname -s)
printf '%s' "$NOM" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$' || die "--nom invalide : $NOM" "invalid --nom: $NOM"
case "$NOM" in localhost|localhost.*) die "nom générique « $NOM » : donner --nom" "generic name '$NOM': use --nom" ;; esac
for v in "$SITE" "$ENV_"; do
  [ -z "$v" ] || printf '%s' "$v" | grep -Eq '^[a-z0-9][a-z0-9_-]{0,31}$' \
    || die "site ou env invalide : $v (minuscules, chiffres, - et _)" "invalid site or env: $v (lowercase, digits, - and _)"
done
[ -z "$SHA256" ] || printf '%s' "$SHA256" | grep -Eq '^[0-9a-f]{64}$' || die "--sha256 : 64 chiffres hexadécimaux" "--sha256: 64 hexadecimal digits"
if [ -n "$PROXY_SORTANT" ]; then
  case "$PROXY_SORTANT" in
    direct|aucun|none) ;;
    *) printf '%s' "$PROXY_SORTANT" | grep -Eq '^(https?|socks5)://([^/@[:space:]"]+@)?([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\]):[0-9]{1,5}/?$' \
         || die "--proxy : http://hôte:port (ou https://, socks5://), ou « direct »" "--proxy: http://host:port (or https://, socks5://), or 'direct'" ;;
  esac
fi
# Autorité interne : copiée dans la configuration (le chemin donné peut
# être celui de la copie déjà en place).
if [ -n "$CA" ]; then
  [ -r "$CA" ] && grep -q 'BEGIN CERTIFICATE' "$CA" || die "--ca : fichier PEM illisible : $CA" "--ca: unreadable PEM file: $CA"
fi
case "$(uname -m)" in
  amd64)         ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) die "architecture $(uname -m) non prise en charge (amd64 ou arm64)" "architecture $(uname -m) not supported (amd64 or arm64)" ;;
esac

# RELANCER : l'agent tournait et ce script l'a arrêté. En cas d'erreur avant
# la fin, il repart : la machine ne reste pas sans supervision (SPEC § 625).
RELANCER=non
nettoyer() {
  if [ -n "$TELE" ]; then rm -rf -- "$TELE"; fi
  if [ "$RELANCER" = oui ]; then
    info "L'agent repart avec sa configuration d'avant" "The agent starts again with its previous configuration"
    service mirador_agent onestart >/dev/null 2>&1 || true
  fi
}
trap nettoyer EXIT
umask 077
TELE=$(mktemp -d /tmp/mirador-install.XXXXXXXX)
umask 022

# ---------------------------------------------------------------- dossier de l'agent
# SPEC § 181 (revue du 10/12) : $VARDB et tout ce qu'il contient appartiennent
# à l'agent. Un agent compromis peut y remplacer un fichier par un lien
# symbolique (ex. token -> /etc/master.passwd). Root ne lit donc jamais ces
# fichiers lui-même : il les lit sous l'identité de l'agent (chroot -u -g /),
# qui n'a que ses droits.

# en_agent COMMANDE… : lance la commande sous le compte de l'agent (chroot
# -u -g / : sans dépendre du shell de root, csh avant FreeBSD 14).
en_agent() { chroot -u "$UTILISATEUR" -g "$UTILISATEUR" / "$@"; }

# secret_agent FICHIER : token ou jeton de l'agent (4 Kio au plus, lu sous
# son identité), vide s'il est absent ou mal formé (il part dans un en-tête
# HTTP).
secret_agent() {
  pw usershow "$UTILISATEUR" >/dev/null 2>&1 || return 0
  secret_lu=$(en_agent head -c 4096 "$1" 2>/dev/null | tr -d '[:space:]' || true)
  if printf '%s' "$secret_lu" | grep -Eq '^[A-Za-z0-9_-]{20,256}$'; then printf '%s' "$secret_lu"; fi
}

# ---------------------------------------------------------------- binaire
# Jeton d'enrôlement, sinon token donné, sinon celui de la machine (lu sous
# l'identité de l'agent : un lien token -> fichier de root ne donne rien).
AUTH="$JETON"
[ -n "$AUTH" ] || AUTH="$TOKEN"
if [ -z "$AUTH" ]; then
  AUTH=$(secret_agent "$VARDB/token")
fi
if [ -z "$BINAIRE" ]; then
  [ -n "$AUTH" ] || die "--jeton (ou MIRADOR_JETON) est nécessaire pour télécharger l'agent (ou --binaire)" "--jeton (or MIRADOR_JETON) is required to download the agent (or --binaire)"
  command -v curl >/dev/null 2>&1 || die "curl est nécessaire : pkg install curl (ou --binaire)" "curl is required: pkg install curl (or --binaire)"
  # Jeton et proxy dans des fichiers de configuration de curl : absents de « ps ».
  printf 'header = "Authorization: Bearer %s"\n' "$AUTH" > "$TELE/curl.conf"
  case "$PROXY_SORTANT" in
    "") : > "$TELE/proxy.curl" ;;
    direct|aucun|none) printf 'noproxy = "*"\n' > "$TELE/proxy.curl" ;;
    *) printf 'proxy = "%s"\n' "$PROXY_SORTANT" > "$TELE/proxy.curl" ;;
  esac
  info "Téléchargement de mirador-agent (FreeBSD $ARCH) depuis $SERVEUR" "Downloading mirador-agent (FreeBSD $ARCH) from $SERVEUR"
  curl -fsS --proto =https --tlsv1.2 --retry 3 ${CA:+--cacert "$CA"} -K "$TELE/proxy.curl" -K "$TELE/curl.conf" \
    -D "$TELE/entetes" -o "$TELE/mirador-agent" "$SERVEUR/api/agent/v1/install/binary?arch=$ARCH&systeme=freebsd" \
    || die "téléchargement impossible : jeton expiré ou déjà utilisé, serveur sans agent FreeBSD, ou adresse de cette machine pas autorisée" "download failed: enrolment token expired or already used, server without FreeBSD agent, or the address of this machine is not allowed"
  ATTENDU=$(tr -d '\r' < "$TELE/entetes" | awk -F': ' 'tolower($1)=="x-mirador-sha256"{print $2}' | tail -1)
  OBTENU=$(sha256 -q "$TELE/mirador-agent")
  [ -n "$ATTENDU" ] && [ "$ATTENDU" = "$OBTENU" ] || die "empreinte du binaire téléchargé fausse (attendu ${ATTENDU:-?}, obtenu $OBTENU)" "wrong fingerprint for the downloaded binary (expected ${ATTENDU:-?}, got $OBTENU)"
  BINAIRE="$TELE/mirador-agent"
fi
[ -f "$BINAIRE" ] || die "binaire introuvable : $BINAIRE" "binary not found: $BINAIRE"
if [ -n "$SHA256" ]; then
  [ "$(sha256 -q "$BINAIRE")" = "$SHA256" ] || die "le binaire ne correspond pas à --sha256" "the binary does not match --sha256"
  info "Empreinte du binaire conforme à --sha256" "Binary fingerprint matches --sha256"
fi

# ---------------------------------------------------------------- compte et dossiers
if ! pw usershow "$UTILISATEUR" >/dev/null 2>&1; then
  info "Utilisateur $UTILISATEUR" "User $UTILISATEUR"
  pw useradd "$UTILISATEUR" -d /nonexistent -s /usr/sbin/nologin -c "mirador-agent" -w no
fi
# /usr/local/sbin et /usr/local/etc/rc.d : absents d'un système sans paquet.
install -d -m 0755 /usr/local/sbin /usr/local/etc/rc.d
install -d -o root -g "$UTILISATEUR" -m 0750 "$ETC"
# $VARDB (dans /var/db, à root : l'agent ne peut pas le remplacer) : jamais un
# lien, que « install -d » suivrait (SPEC § 181 (revue du 10/12)).
if [ -L "$VARDB" ] || { [ -e "$VARDB" ] && [ ! -d "$VARDB" ]; }; then
  die "$VARDB : lien symbolique ou pas un dossier : refusé" "$VARDB: symbolic link or not a directory: refused"
fi
install -d -o "$UTILISATEUR" -g "$UTILISATEUR" -m 0700 "$VARDB"
if [ -n "$CA" ] && [ "$CA" != "$ETC/ca.pem" ]; then
  install -o root -g "$UTILISATEUR" -m 0644 "$CA" "$ETC/ca.pem"
fi
[ -z "$CA" ] || CA="$ETC/ca.pem"

# Binaire : appartient à root, l'agent ne peut pas le modifier.
if [ -x "$RCD" ]; then service mirador_agent onestop >/dev/null 2>&1 || true; fi
install -o root -g wheel -m 0755 "$BINAIRE" "$BINAIRE_CIBLE.nouveau"
mv -f "$BINAIRE_CIBLE.nouveau" "$BINAIRE_CIBLE"
# Version : binaire non signé reçu du serveur, lancé sous le compte de
# l'agent, jamais en root (SPEC § 181 (revue du 10/12)).
VERSION=$(en_agent timeout 30 "$BINAIRE_CIBLE" -version 2>/dev/null | awk '{print $2}') || VERSION="?"
printf '%s' "$VERSION" | grep -Eq '^[A-Za-z0-9._-]{1,40}$' || VERSION="?"
info "Binaire $VERSION" "Binary $VERSION"

# ---------------------------------------------------------------- token
# Fichiers de l'agent (dossier qui lui appartient) : écrits dans un fichier
# temporaire root puis posés par « install -S » (fichier temporaire créé sans
# suivre de lien, puis renommé) : un lien posé par l'agent n'est jamais suivi.
ecrire_agent() { # FICHIER < contenu
  cat > "$TELE/fichier" && install -S -o "$UTILISATEUR" -g "$UTILISATEUR" -m 0600 "$TELE/fichier" "$1"
  rm -f -- "$TELE/fichier"
}
if [ -n "$TOKEN" ]; then
  printf '%s\n' "$TOKEN" | ecrire_agent "$VARDB/token" || die "écriture du token impossible" "cannot write the token"
  rm -f -- "$VARDB/jeton"
elif [ -n "$JETON" ]; then
  if [ -n "$(secret_agent "$VARDB/token")" ]; then
    info "Token déjà présent : jeton ignoré (machine déjà enrôlée)" "Token already present: enrolment token ignored (machine already enrolled)"
  else
    printf '%s\n' "$JETON" | ecrire_agent "$VARDB/jeton" || die "écriture du jeton impossible" "cannot write the enrolment token"
  fi
fi

# ---------------------------------------------------------------- configuration
config_agent_script() {
  echo "# $ETC/agent.conf — généré par mirador-agent-install-freebsd.sh"
  echo "# Format CLE=valeur. Une clé inconnue empêche le démarrage (sécurité)."
  echo "# Le token est dans $VARDB/token, jamais ici. Les autres réglages viennent"
  echo "# de l'interface de Mirador (configuration distante)."
  echo
  echo "MIRADOR_NOM=$NOM"
  [ -z "$SITE" ] || echo "MIRADOR_SITE=$SITE"
  [ -z "$ENV_" ] || echo "MIRADOR_ENV=$ENV_"
  echo "MIRADOR_SERVEUR=$SERVEUR"
  [ -z "$CA" ] || echo "MIRADOR_CA=$CA"
  [ -z "$PROXY_SORTANT" ] || echo "MIRADOR_PROXY=$PROXY_SORTANT"
  echo "MIRADOR_FICHIER_TOKEN=$VARDB/token"
  echo "MIRADOR_FICHIER_JETON=$VARDB/jeton"
  echo "MIRADOR_METRIQUES=$METRIQUES"
  echo "MIRADOR_JOURNAL=$LOGS"
}
# config_agent : la configuration de ce script, puis les réglages posés à la
# main dans celle en place (REPRIS).
config_agent() {
  config_agent_script
  if [ -n "$REPRIS" ]; then
    printf '\n# Réglages posés à la main, repris de la configuration précédente.\n%s\n' "$REPRIS"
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

# Clés gérées ici autrement (options, ou adresses données par --serveur).
REPRIS=$(config_agent_script | reglages_repris "$ETC/agent.conf" "MIRADOR_URL_METRIQUES MIRADOR_URL_LOGS MIRADOR_SITE MIRADOR_ENV MIRADOR_CA MIRADOR_PROXY")

info "Vérification de la configuration (en tant que $UTILISATEUR)" "Checking the configuration (as $UTILISATEUR)"
# La nouvelle configuration ne remplace l'ancienne qu'une fois acceptée. Un
# réglage repris que cette version ne connaît pas est retiré (et cité) : une
# clé inconnue empêche le démarrage.
while :; do
  config_agent > "$ETC/agent.conf.tmp"
  chown root:"$UTILISATEUR" "$ETC/agent.conf.tmp"; chmod 0640 "$ETC/agent.conf.tmp"
  if sortie=$(en_agent "$BINAIRE_CIBLE" -verifier -config "$ETC/agent.conf.tmp" 2>&1); then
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
if [ -n "$REPRIS" ]; then
  info "Réglages posés à la main, repris : $(noms_reglages "$REPRIS")" "Settings made by hand, kept: $(noms_reglages "$REPRIS")"
fi

# ---------------------------------------------------------------- service rc.d
# daemon(8) : relance l'agent 10 s après un arrêt (-r -R 10), sous le compte
# mirador-agent (-u), messages dans syslog (-S, étiquette mirador-agent).
info "Service rc.d mirador_agent" "rc.d service mirador_agent"
cat > "$RCD.tmp" <<'EOF'
#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Service mirador-agent, écrit par mirador-agent-install-freebsd.sh.
#
# PROVIDE: mirador_agent
# REQUIRE: LOGIN NETWORKING syslogd
# KEYWORD: shutdown

. /etc/rc.subr

name=mirador_agent
rcvar=mirador_agent_enable
load_rc_config $name

: ${mirador_agent_enable:=NO}
: ${mirador_agent_config:=/usr/local/etc/mirador-agent/agent.conf}

pidfile=/var/run/mirador-agent/daemon.pid
procname=/usr/sbin/daemon
command=/usr/sbin/daemon
command_args="-r -R 10 -P ${pidfile} -u mirador-agent -S -T mirador-agent /usr/local/sbin/mirador-agent -config ${mirador_agent_config}"
start_precmd=mirador_agent_avant

mirador_agent_avant()
{
	install -d -o root -g wheel -m 0755 /var/run/mirador-agent
}

run_rc_command "$1"
EOF
chmod 0555 "$RCD.tmp"; chown root:wheel "$RCD.tmp"
mv -f "$RCD.tmp" "$RCD"
sysrc mirador_agent_enable=YES >/dev/null
RELANCER=non
service mirador_agent start

info "Attente du démarrage" "Waiting for startup"
sleep 5
service mirador_agent status >/dev/null 2>&1 \
  || die "mirador-agent ne tourne pas : grep mirador-agent /var/log/messages | tail -40" "mirador-agent is not running: grep mirador-agent /var/log/messages | tail -40"

echo
echo "================================================================"
echo "$(m " mirador-agent $VERSION installé sur $NOM (FreeBSD)" " mirador-agent $VERSION installed on $NOM (FreeBSD)")"
echo "================================================================"
echo
if [ -n "$(secret_agent "$VARDB/jeton")" ]; then
  echo "$(m " L'agent attend son approbation : dans l'interface de Mirador, page Machines," " The agent is waiting for approval: in the Mirador web interface, Machines page,")"
  echo "$(m " approuver « $NOM »." " approve '$NOM'.")"
fi
echo "$(m " Suivi : grep mirador-agent /var/log/messages | tail" " Follow the logs: grep mirador-agent /var/log/messages | tail")"
echo "$(m " Mise à jour : relancer ce script (le token de la machine sert à télécharger)." " Update: run this script again (the machine token is used to download).")"
echo
