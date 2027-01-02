#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Installe mirador-maj-serveur sur le VPS (SPEC § 102) : mise à jour du
# serveur depuis l'interface. À lancer UNE fois, en root, dans le dossier du
# docker-compose.yml du serveur :
#
#   sudo ./installer-maj-serveur.sh --version 0.6.0 --cle-publique CLE [--dossier /opt/mirador]
#
#   --version         version du serveur EN SERVICE (celle de l'image actuelle)
#   --cle-publique    clé publique de signature (la même que pour les agents)
#   --dossier         dossier du compose (défaut : dossier courant) ; pas dans
#                     /home, /root ni /tmp, cachés au service (voir plus bas)
#   --depot           dépôt GitHub (défaut : prohand/mirador-stack)
#   --sans-signature  DÉCONSEILLÉ : installe même si le binaire n'est pas
#                     signé (versions publiées avant la signature de
#                     mirador-maj-serveur) ; seule l'empreinte SHA256SUMS,
#                     prise dans la même Release, est alors contrôlée
#
# Ce que fait le script (rien d'autre) :
#   1. télécharge mirador-maj-serveur de la Release GitHub de --version,
#      vérifie son empreinte (SHA256SUMS) puis la SIGNATURE de son manifeste
#      avec --cle-publique (OpenSSL 3 ou plus récent) : rien n'est installé
#      si la signature manque ou est fausse. Si la version est aussi signée
#      par la nouvelle clé (P-384 et ML-DSA, SPEC § 580), et si la clé
#      actuelle l'annonce, cette nouvelle clé est vérifiée puis exigée ;
#   2. l'installe dans /usr/local/sbin ;
#   3. crée les dossiers d'échange : DOSSIER/maj (propriétaire 65532, le
#      serveur y écrit) et DOSSIER/maj-etat (root, lu par le serveur) ;
#   4. écrit /etc/mirador-maj-serveur.conf s'il n'existe pas (sinon, y change
#      seulement le dossier du compose, s'il n'est plus le même, et y ajoute
#      la nouvelle clé) ;
#   5. ajoute MIRADOR_VERSION et MIRADOR_IMAGE au .env s'ils manquent ;
#   6. installe et active les unités systemd (.path et .service), écrites
#      par ce script lui-même (plus rien n'est téléchargé pour elles) ;
#   7. lance « mirador-maj-serveur verifier ».
# Le docker-compose.yml n'est pas modifié : le script dit quoi y changer.
set -eu

# --- début verifier_signature (aussi lancée par les tests Go : internal/release)
# verifier_signature BINAIRE MANIFESTE CLE_PUBLIQUE PRODUIT VERSION ARCH
# Vérifie la signature Ed25519 d'un manifeste produit par mirador-release.
# Seule la signature est lue dans le manifeste : le message signé est
# reconstruit ici à partir du binaire téléchargé et des valeurs attendues
# (même format que protocole.Manifeste.MessageSigne), rien d'autre du
# manifeste n'est donc cru. Renvoie 0 seulement si la signature est bonne.
verifier_signature() {
  v_bin=$1 v_man=$2 v_cle=$3 v_produit=$4 v_version=$5 v_arch=$6
  if ! openssl version 2>/dev/null | grep -Eq '^OpenSSL ([3-9]|[1-9][0-9])\.'; then
    echo "OpenSSL 3 (ou plus récent) requis pour vérifier la signature" >&2
    return 1
  fi
  # Une seule ligne « signature », en base64 de 64 octets (88 caractères).
  [ "$(grep -c '"signature"' "$v_man")" = 1 ] || { echo "manifeste invalide" >&2; return 1; }
  v_sig=$(sed -n 's/^[[:space:]]*"signature":[[:space:]]*"\([A-Za-z0-9+/]\{86\}==\)",\{0,1\}[[:space:]]*$/\1/p' "$v_man")
  [ -n "$v_sig" ] || { echo "signature absente ou mal formée dans le manifeste" >&2; return 1; }
  v_dir=$(mktemp -d)
  # Message signé : produit, version, architecture, SHA-256 (hexadécimal),
  # taille (octets), « non » (pas de retour arrière) ; une ligne chacun.
  message_manifeste "$v_bin" "$v_produit" "$v_version" "$v_arch" > "$v_dir/message"
  # Clé publique Ed25519 brute (32 octets, base64) → format PEM d'OpenSSL :
  # « MCowBQYDK2VwAyEA » est l'en-tête DER fixe d'une clé publique Ed25519.
  printf '%s\n%s\n%s\n' '-----BEGIN PUBLIC KEY-----' "MCowBQYDK2VwAyEA$v_cle" '-----END PUBLIC KEY-----' > "$v_dir/cle.pem"
  printf '%s' "$v_sig" | openssl base64 -d -A > "$v_dir/signature"
  if openssl pkeyutl -verify -pubin -inkey "$v_dir/cle.pem" -rawin \
       -in "$v_dir/message" -sigfile "$v_dir/signature" >/dev/null 2>&1; then
    rm -rf -- "$v_dir"
    return 0
  fi
  rm -rf -- "$v_dir"
  echo "SIGNATURE INVALIDE : ce binaire n'a pas été signé par cette clé" >&2
  return 1
}

# message_manifeste BINAIRE PRODUIT VERSION ARCH : le message signé (voir
# verifier_signature), sur la sortie standard.
message_manifeste() {
  printf '%s\n%s\n%s\n%s\n%s\nnon\n' "$2" "$3" "$4" "$(sha256sum "$1" | cut -d ' ' -f 1)" "$(wc -c < "$1" | tr -d ' ')"
}

# champ FICHIER NOM : texte d'un champ JSON (vide s'il n'y est pas).
champ() { tr -d '\n' < "$1" | grep -oE "\"$2\":[[:space:]]*\"[^\"]*\"" | head -n 1 | sed 's/^[^:]*:[[:space:]]*"//; s/"$//'; }

cle_double_valide() { [ "${#1}" -eq 2741 ] && printf '%s' "$1" | grep -Eq '^mirador2:[A-Za-z0-9+/]+$'; }

# cle_annoncee DOCUMENT CLE_ED25519 : clé double du document « nouvelle clé »,
# s'il est signé par la clé actuelle (SPEC § 579). Vide sinon.
cle_annoncee() {
  a_cle=$(champ "$1" cle) a_sig=$(champ "$1" signature)
  cle_double_valide "$a_cle" || return 0
  a_dir=$(mktemp -d)
  printf 'mirador-nouvelle-cle-v1\n%s\n' "$a_cle" > "$a_dir/message"
  printf '%s\n%s\n%s\n' '-----BEGIN PUBLIC KEY-----' "MCowBQYDK2VwAyEA$2" '-----END PUBLIC KEY-----' > "$a_dir/cle.pem"
  printf '%s' "$a_sig" | openssl base64 -d -A > "$a_dir/signature"
  if openssl pkeyutl -verify -pubin -inkey "$a_dir/cle.pem" -rawin -in "$a_dir/message" -sigfile "$a_dir/signature" >/dev/null 2>&1; then
    printf '%s\n' "$a_cle"
  fi
  rm -rf -- "$a_dir"
}

# verifier_double BINAIRE SIGNATURES CLE_DOUBLE PRODUIT VERSION ARCH : les
# signatures P-384 et ML-DSA. OpenSSL ne connaît ML-DSA que depuis la 3.5 :
# avant, P-384 seule est vérifiée ici.
verifier_double() {
  cle_double_valide "$3" && [ -s "$2" ] || return 1
  d_dir=$(mktemp -d) d_ok=1
  message_manifeste "$1" "$4" "$5" "$6" > "$d_dir/message"
  printf '%s' "${3#mirador2:}" | openssl base64 -d -A > "$d_dir/cle"
  champ "$2" p384 | tr -d '\n' | openssl base64 -d -A > "$d_dir/p384"
  champ "$2" mldsa65 | tr -d '\n' | openssl base64 -d -A > "$d_dir/mldsa"
  # En-têtes DER fixes des clés publiques P-384 (97 octets) et ML-DSA-65.
  { printf '\060\166\060\020\006\007\052\206\110\316\075\002\001\006\005\053\201\004\000\042\003\142\000'; head -c 97 "$d_dir/cle"; } > "$d_dir/p384.der"
  { printf '\060\202\007\262\060\013\006\011\140\206\110\001\145\003\004\003\022\003\202\007\241\000'; tail -c +98 "$d_dir/cle"; } > "$d_dir/mldsa.der"
  if openssl dgst -sha384 -verify "$d_dir/p384.der" -keyform DER -signature "$d_dir/p384" "$d_dir/message" >/dev/null 2>&1; then
    if ! openssl list -public-key-algorithms 2>/dev/null | grep -i 'ML-DSA-65' >/dev/null; then
      echo "(OpenSSL 3.5 absent : signature P-384 vérifiée, ML-DSA non)" >&2
      d_ok=0
    elif openssl pkeyutl -verify -pubin -keyform DER -inkey "$d_dir/mldsa.der" -rawin -in "$d_dir/message" -sigfile "$d_dir/mldsa" >/dev/null 2>&1; then
      d_ok=0
    fi
  fi
  rm -rf -- "$d_dir"
  return "$d_ok"
}

# ajouter_cle CONFIGURATION CLE_DOUBLE : ajoutée à la ligne CLES_PUBLIQUES (le
# reste du fichier ne change pas).
ajouter_cle() {
  c_tmp=$(mktemp "$1.XXXXXX")
  CLE_AJOUTEE=$2 awk '/^CLES_PUBLIQUES=/{print $0 "," ENVIRON["CLE_AJOUTEE"]; next} {print}' "$1" > "$c_tmp"
  chmod 0644 "$c_tmp"
  mv -f "$c_tmp" "$1"
}
# --- fin verifier_signature

# --- début reglages (aussi lancées par les tests Go : internal/majserveur)
# dossier_simple DOSSIER : même chemin sans « / » à la fin (complétion du
# shell), sans « // », « . » ni « .. » : le service n'accepte que cette forme.
dossier_simple() { (CDPATH='' cd -- "$1" && pwd -L) | sed 's,^//*,/,'; }

# garder_dossier CONFIGURATION DOSSIER : DOSSIER_COMPOSE suit le dossier inscrit
# dans les unités systemd ; le reste du fichier ne change pas.
garder_dossier() {
  g_avant=$(sed -n 's/^[[:space:]]*DOSSIER_COMPOSE[[:space:]]*=[[:space:]]*//p' "$1" | tail -n 1 | sed "s/[[:space:]]*\$//; s/^[\"']*//; s/[\"']*\$//")
  [ "$g_avant" != "$2" ] || return 0
  g_tmp=$(mktemp "$1.XXXXXX")
  grep -v '^[[:space:]]*DOSSIER_COMPOSE[[:space:]]*=' "$1" > "$g_tmp" || true
  finir_ligne "$g_tmp"
  echo "DOSSIER_COMPOSE=$2" >> "$g_tmp"
  chmod 0644 "$g_tmp"
  mv -f "$g_tmp" "$1"
  echo "Dossier du compose changé dans $1 : $2 (avant : ${g_avant:-aucun})"
}

# finir_ligne FICHIER : ajoute le retour à la ligne final s'il manque ; sinon la
# ligne ajoutée ensuite se collerait à la dernière.
finir_ligne() { [ -z "$(tail -c 1 "$1")" ] || echo >> "$1"; }

# ajouter_env FICHIER NOM VALEUR : seulement si NOM n'y est pas.
ajouter_env() {
  grep -q "^$2=" "$1" && return 0
  finir_ligne "$1"
  echo "$2=$3" >> "$1"
}
# --- fin reglages

CONF=/etc/mirador-maj-serveur.conf
VERSION="" CLE="" CLE_DOUBLE="" DOSSIER="$(pwd)" DEPOT="prohand/mirador-stack" SANS_SIGNATURE=non
while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --cle-publique) CLE="${2:-}"; shift 2 ;;
    --dossier) DOSSIER="${2:-}"; shift 2 ;;
    --depot) DEPOT="${2:-}"; shift 2 ;;
    --sans-signature) SANS_SIGNATURE=oui; shift ;;
    *) echo "option inconnue : $1" >&2; exit 2 ;;
  esac
done
[ "$(id -u)" = 0 ] || { echo "à lancer en root (sudo)" >&2; exit 1; }
printf '%s' "$VERSION" | grep -Eq '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$' || { echo "--version X.Y.Z attendu (version du serveur en service)" >&2; exit 2; }
printf '%s' "$CLE" | grep -Eq '^[A-Za-z0-9+/]{43}=$' || { echo "--cle-publique : clé publique Ed25519 en base64 attendue (Mises à jour des agents › Clé publique)" >&2; exit 2; }
printf '%s' "$DEPOT" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$' || { echo "--depot invalide" >&2; exit 2; }
# Chemin absolu, caractères simples seulement : il est écrit dans les unités
# systemd (un espace ou un retour à la ligne y changerait le sens).
printf '%s' "$DOSSIER" | grep -Eq '^/[A-Za-z0-9/._-]*$' || { echo "--dossier : chemin absolu attendu (lettres, chiffres, / . _ - seulement)" >&2; exit 2; }
# --- début dossier_visible (aussi lancée par les tests Go : internal/majserveur)
# dossier_visible DOSSIER : refus d'un dossier caché au service (ProtectHome et
# PrivateTmp de son unité) : il ne lirait ni la demande ni le compose, et le
# bouton de l'interface resterait sans effet. Liens suivis.
dossier_visible() {
  d_reel=$(readlink -f -- "$1") || d_reel=$1
  case "$d_reel/" in
    /home/*|/root/*|/run/user/*|/tmp/*|/var/tmp/*)
      echo "$d_reel : dossier caché au service (/home, /root, /run/user, /tmp et /var/tmp le sont, par sécurité)." >&2
      echo "Déplacer d'abord le dossier du compose, par exemple dans /opt/mirador (docs/administration-serveur.md), puis relancer ce script. Rien n'est installé." >&2
      return 1 ;;
  esac
}
# --- fin dossier_visible
dossier_visible "$DOSSIER" || exit 1
[ -f "$DOSSIER/docker-compose.yml" ] || [ -f "$DOSSIER/compose.yml" ] || { echo "pas de docker-compose.yml dans $DOSSIER" >&2; exit 1; }
DOSSIER=$(dossier_simple "$DOSSIER")

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "architecture non prise en charge : $(uname -m)" >&2; exit 1 ;;
esac

# 1-2. Binaire : empreinte (SHA256SUMS) puis signature (manifeste).
TMP=$(mktemp -d)
trap 'rm -rf -- "$TMP"' EXIT
BASE="https://github.com/$DEPOT/releases/download/v$VERSION"
NOM="mirador-maj-serveur-$VERSION-linux-$ARCH"
echo "Téléchargement de $NOM…"
curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/$NOM" "$BASE/$NOM"
curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/SHA256SUMS" "$BASE/SHA256SUMS"
( cd "$TMP" && grep " $NOM\$" SHA256SUMS | sha256sum -c - ) || { echo "empreinte incorrecte : rien n'est installé" >&2; exit 1; }
if [ "$SANS_SIGNATURE" = oui ]; then
  echo "ATTENTION : --sans-signature : signature NON vérifiée (déconseillé)." >&2
else
  if ! curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/$NOM.manifeste.json" "$BASE/$NOM.manifeste.json"; then
    echo "Pas de manifeste signé pour $NOM : rien n'est installé." >&2
    echo "(Version publiée avant la signature de mirador-maj-serveur : mettre d'abord le serveur à jour à la main, ou --sans-signature, déconseillé.)" >&2
    exit 1
  fi
  # Nouvelle clé (SPEC § 580) : celle des réglages déjà en place, sinon celle
  # que la clé actuelle annonce dans la Release. Connue, elle est exigée.
  curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/$NOM.signatures.json" "$BASE/$NOM.signatures.json" 2>/dev/null || true
  curl -fsSL --proto '=https' --tlsv1.2 -o "$TMP/nouvelle-cle.json" "$BASE/mirador-nouvelle-cle.json" 2>/dev/null || true
  CONNUE=""
  [ ! -f "$CONF" ] || CONNUE=$(sed -n 's/^CLES_PUBLIQUES=//p' "$CONF" | tr ', ' '\n\n' | grep '^mirador2:' | head -n 1 || true)
  if [ -n "$CONNUE" ]; then
    verifier_double "$TMP/$NOM" "$TMP/$NOM.signatures.json" "$CONNUE" mirador-maj-serveur "$VERSION" "$ARCH" \
      || { echo "SIGNATURE INVALIDE : $CONF contient la nouvelle clé, et cette version n'est pas signée avec elle : rien n'est installé" >&2; exit 1; }
  else
    verifier_signature "$TMP/$NOM" "$TMP/$NOM.manifeste.json" "$CLE" mirador-maj-serveur "$VERSION" "$ARCH" \
      || { echo "rien n'est installé" >&2; exit 1; }
    [ ! -s "$TMP/nouvelle-cle.json" ] || CLE_DOUBLE=$(cle_annoncee "$TMP/nouvelle-cle.json" "$CLE")
    if [ -n "$CLE_DOUBLE" ] && ! verifier_double "$TMP/$NOM" "$TMP/$NOM.signatures.json" "$CLE_DOUBLE" mirador-maj-serveur "$VERSION" "$ARCH"; then
      echo "Nouvelle clé annoncée, mais cette version n'est pas signée avec elle : clé pas ajoutée." >&2
      CLE_DOUBLE=""
    fi
  fi
  echo "Signature vérifiée."
fi
install -o root -g root -m 0755 "$TMP/$NOM" /usr/local/sbin/mirador-maj-serveur

# 3. Dossiers d'échange.
install -d -o 65532 -g 65532 -m 0755 "$DOSSIER/maj"
install -d -o root -g root -m 0755 "$DOSSIER/maj-etat"
install -d -o root -g root -m 0700 /var/lib/mirador-maj-serveur

# 4. Réglages (gardés s'ils existent).
if [ ! -f "$CONF" ]; then
  umask 022
  cat > "$CONF" <<CONF
# Mise à jour du serveur depuis l'interface (SPEC § 102).
DOSSIER_COMPOSE=$DOSSIER
CLES_PUBLIQUES=$CLE
DEPOT=$DEPOT
IMAGE=ghcr.io/${DEPOT%%/*}/mirador-server
CONF
  echo "Réglages écrits : /etc/mirador-maj-serveur.conf"
else
  echo "Réglages gardés : /etc/mirador-maj-serveur.conf"
  garder_dossier "$CONF" "$DOSSIER"
fi
if [ -n "$CLE_DOUBLE" ]; then
  ajouter_cle "$CONF" "$CLE_DOUBLE"
  echo "Nouvelle clé de signature ajoutée (P-384 et ML-DSA) : les prochaines versions du serveur devront être signées avec elle."
fi

# 5. .env du compose : version en service et image.
ENV="$DOSSIER/.env"
[ -f "$ENV" ] || install -o root -g root -m 0600 /dev/null "$ENV"
ajouter_env "$ENV" MIRADOR_VERSION "$VERSION"
ajouter_env "$ENV" MIRADOR_IMAGE "ghcr.io/${DEPOT%%/*}/mirador-server:$VERSION"
chmod 0600 "$ENV"

# 6. Unités systemd, écrites ici (revue du 28/11 : avant, téléchargées depuis
# le dépôt par tag, qui peut être déplacé). Dossier du compose inscrit dedans.
umask 022
cat > /etc/systemd/system/mirador-maj-serveur.path <<UNITE
# Mise à jour du serveur depuis l'interface (SPEC § 102) : quand le serveur
# dépose une demande, mirador-maj-serveur la traite (puis l'efface). De même
# si une mise à jour a été coupée en route (VPS redémarré) : elle est reprise,
# sinon le serveur resterait arrêté.
# Écrit par installer-maj-serveur.sh.
[Unit]
Description=mirador : demande de mise à jour du serveur

[Path]
PathExists=$DOSSIER/maj/demande.json
PathExists=/var/lib/mirador-maj-serveur/en-cours.json
Unit=mirador-maj-serveur.service

[Install]
WantedBy=multi-user.target
UNITE
cat > /etc/systemd/system/mirador-maj-serveur.service <<UNITE
# Mise à jour du serveur depuis l'interface (SPEC § 102). Lancé par
# mirador-maj-serveur.path ; root car il pilote Docker (docker pull, compose,
# cp), mais le reste du système est en lecture seule pour lui.
# Écrit par installer-maj-serveur.sh.
[Unit]
Description=mirador : mise à jour du serveur (demandée dans l'interface)
After=docker.service
Requires=docker.service

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/mirador-maj-serveur appliquer -config /etc/mirador-maj-serveur.conf
# Large (SPEC § 274) : téléchargement, sauvegarde, attente du serveur (30 min
# au plus) puis retour arrière (45 min au plus). Coupée avant la fin, la mise
# à jour pouvait laisser le serveur arrêté.
TimeoutStartSec=3h
# Pas de configuration Docker dans /root (caché ci-dessous).
Environment=DOCKER_CONFIG=/var/lib/mirador-maj-serveur/docker
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=strict
ReadWritePaths=$DOSSIER /var/lib/mirador-maj-serveur
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
UNITE
chmod 0644 /etc/systemd/system/mirador-maj-serveur.path /etc/systemd/system/mirador-maj-serveur.service
systemctl daemon-reload
systemctl enable mirador-maj-serveur.path
systemctl restart mirador-maj-serveur.path # script relancé : unité relue

# 7. Contrôle.
echo
/usr/local/sbin/mirador-maj-serveur verifier -config /etc/mirador-maj-serveur.conf || {
  echo
  echo "À faire dans $DOSSIER/docker-compose.yml (service mirador-server), puis « docker compose up -d » :"
  echo "  image: \${MIRADOR_IMAGE}"
  echo "  volumes:"
  echo "    - ./maj:/var/lib/mirador-maj"
  echo "    - ./maj-etat:/var/lib/mirador-maj-etat:ro"
  echo "Puis relancer : sudo mirador-maj-serveur verifier -config /etc/mirador-maj-serveur.conf"
}
