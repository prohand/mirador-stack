#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Essai de l'agent FreeBSD dans une VM de la CI (SPEC § 175), lancé en root
# par nuageinit (runcmd du cloud-config) au premier démarrage de l'image
# officielle.
# Entrée : disque vtbd1 (archive tar : binaire, script d'installation, ce
# script).
# Sortie : disque vtbd2 (archive tar du dossier « resultat ») ; la VM
# s'éteint ensuite. Fichier resultat/statut : « OK » ou la liste des échecs.

R=/root/resultat
# Durée de la mesure RAM / CPU, en secondes : 20 sur une branche (la CI
# remplace cette ligne, SPEC § 180).
DUREE_MESURE=150
mkdir -p "$R" /root/entree
exec > "$R/journal.txt" 2>&1
set -u
echec() { echo "ÉCHEC : $*"; echo "$*" >> "$R/echecs"; }
fin() {
  if [ -s "$R/echecs" ]; then cp "$R/echecs" "$R/statut"; else echo OK > "$R/statut"; fi
  tar -cf /dev/vtbd2 -C /root resultat
  sync
  shutdown -p now
  exit 0
}

uname -a
tar -xf /dev/vtbd1 -C /root/entree || { echec "disque d'entrée illisible"; fin; }
ls -l /root/entree
BIN=/root/entree/mirador-agent
SCRIPT=/root/entree/mirador-agent-install-freebsd.sh
chmod 0755 "$BIN"

# ---------------------------------------------------------------- installation
# Serveur injoignable (port fermé de l'hôte) : l'agent attend son
# enrôlement ; le service doit quand même tourner, relancé par daemon(8).
echo "== installation"
env MIRADOR_JETON=mirador_enrol_essai sh "$SCRIPT" --serveur https://10.0.2.2:9 --binaire "$BIN" \
  --nom ci-freebsd --site ci --proxy http://10.0.2.2:3128 --langue fr || echec "installation (code $?)"
[ "$(stat -f '%Su:%Sg %Lp' /usr/local/etc/mirador-agent/agent.conf)" = "root:mirador-agent 640" ] || echec "droits de agent.conf"
[ "$(stat -f '%Su %Lp' /var/db/mirador-agent/jeton)" = "mirador-agent 600" ] || echec "droits du jeton"
[ "$(stat -f '%Su %Lp' /usr/local/sbin/mirador-agent)" = "root 755" ] || echec "droits du binaire"
grep -q '^MIRADOR_PROXY=http://10.0.2.2:3128$' /usr/local/etc/mirador-agent/agent.conf || echec "proxy absent de agent.conf"
sleep 15
ps -axo user,pid,rss,command | grep '[m]irador-agent' | tee "$R/processus.txt"
grep -q '^mirador-agent .*/usr/local/sbin/mirador-agent -config' "$R/processus.txt" || echec "agent absent ou pas sous le compte mirador-agent"
service mirador_agent status || echec "service arrêté"
grep 'mirador-agent' /var/log/messages | tail -20

# Second passage (rejouable) : site et proxy repris.
echo "== second passage"
sh "$SCRIPT" --binaire "$BIN" --langue en || echec "second passage (code $?)"
grep -q '^MIRADOR_SITE=ci$' /usr/local/etc/mirador-agent/agent.conf || echec "site perdu au second passage"
grep -q '^MIRADOR_PROXY=' /usr/local/etc/mirador-agent/agent.conf || echec "proxy perdu au second passage"

# ---------------------------------------------------------------- collecte
# Une collecte sous le compte de l'agent, comparée aux outils du système.
# 100 Mo écrits d'abord : la place libre doit être celle de maintenant, pas
# celle du montage (revue du 25/12).
echo "== collecte"
dd if=/dev/random of=/root/remplissage bs=1m count=100 2>/dev/null || echec "écriture de 100 Mo"
sync
sleep 2
chroot -u mirador-agent -g mirador-agent / /usr/local/sbin/mirador-agent -une-fois \
  -config /usr/local/etc/mirador-agent/agent.conf > "$R/collecte.txt" 2> "$R/collecte.err" || echec "collecte (-une-fois)"
wc -l "$R/collecte.txt"
# valeur NOM_ET_ETIQUETTES : valeur de la première série qui commence ainsi.
# (Valeurs écrites par l'agent en notation exponentielle : relues par awk.)
valeur() { grep -F "$1" "$R/collecte.txt" | head -1 | awk '{printf "%.0f", $NF}'; }
egal() { # NOM ATTENDU OBTENU
  if [ "$2" = "$3" ]; then echo "ok $1 = $2"; else echec "$1 : attendu $2, obtenu ${3:-absent}"; fi
}
egal "mémoire totale" "$(sysctl -n hw.physmem)" "$(valeur 'node_memory_MemTotal_bytes')"
n=$(grep -c '^node_cpu_seconds_total{' "$R/collecte.txt")
egal "séries CPU (5 par cœur)" "$(( $(sysctl -n hw.ncpu) * 5 ))" "$n"
egal "démarrage" "$(sysctl -n kern.boottime | sed -E 's/^[{] sec = ([0-9]+),.*/\1/')" "$(grep '^node_boot_time_seconds' "$R/collecte.txt" | awk '{printf "%d", $NF}')"
grep -q '^node_uname_info{.*sysname="FreeBSD"' "$R/collecte.txt" || echec "node_uname_info sans sysname=FreeBSD"
grep -q '^node_load1' "$R/collecte.txt" || echec "node_load1 absent"
# Système de fichiers racine : taille exacte (df -k : blocs de 1 Kio).
taille=$(df -k / | awk 'NR==2{print $2*1024}')
obtenu=$(grep '^node_filesystem_size_bytes{' "$R/collecte.txt" | grep 'mountpoint="/"' | awk '{printf "%.0f", $NF}')
egal "taille de / (mountpoint)" "$taille" "$obtenu"
# Place libre : à 20 Mo près (le système écrit pendant l'essai).
libre=$(df -k / | awk 'NR==2{print $4*1024}')
obtenu=$(grep '^node_filesystem_avail_bytes{' "$R/collecte.txt" | grep 'mountpoint="/"' | awk '{printf "%.0f", $NF}')
ecart=$(( ${obtenu:-0} - libre ))
if [ "${ecart#-}" -lt 20000000 ]; then echo "ok place libre de / (écart $ecart)"; else echec "place libre de / : attendu $libre, obtenu ${obtenu:-absent}"; fi
rm -f /root/remplissage
# Swap : total identique à swapinfo (s'il y en a).
sw=$(swapinfo -k | awk 'NR>1{t+=$2} END{print t*1024+0}')
if [ "$sw" -gt 0 ]; then
  egal "swap total" "$sw" "$(valeur 'node_memory_SwapTotal_bytes')"
fi
# Réseau : compteur de l'agent entre deux relevés de netstat (il avance).
avant=$(netstat -ibn -I vtnet0 | awk '$3 ~ /Link/ {print $8; exit}')
chroot -u mirador-agent -g mirador-agent / /usr/local/sbin/mirador-agent -une-fois \
  -config /usr/local/etc/mirador-agent/agent.conf > "$R/collecte2.txt" 2>/dev/null
apres=$(netstat -ibn -I vtnet0 | awk '$3 ~ /Link/ {print $8; exit}')
agent=$(grep '^node_network_receive_bytes_total{' "$R/collecte2.txt" | grep 'device="vtnet0"' | awk '{printf "%.0f", $NF}')
echo "octets reçus vtnet0 : netstat $avant <= agent ${agent:-?} <= netstat $apres"
if [ -z "$agent" ] || [ "$agent" -lt "$avant" ] || [ "$agent" -gt "$apres" ]; then
  echec "octets reçus de vtnet0 incohérents (netstat $avant..$apres, agent ${agent:-absent})"
fi
netstat -ibn -I vtnet0
grep '^node_network_.*vtnet0' "$R/collecte2.txt"

# ---------------------------------------------------------------- mesure
# Agent en envoi direct vers une adresse fermée : collecte toutes les 15 s,
# lots gardés en mémoire. RAM et CPU relevés après DUREE_MESURE (2 min 30).
echo "== mesure"
cat > /root/direct.conf <<EOF
MIRADOR_NOM=ci-mesure
MIRADOR_SITE=ci
MIRADOR_ENV=vm
MIRADOR_URL_METRIQUES=https://127.0.0.1:9/api/v1/write
MIRADOR_URL_LOGS=https://127.0.0.1:9/insert/jsonline
MIRADOR_FICHIER_TOKEN=/root/token-mesure
EOF
printf 'jeton-de-mesure-sans-valeur\n' > /root/token-mesure
chmod 0600 /root/token-mesure /root/direct.conf
/usr/local/sbin/mirador-agent -config /root/direct.conf > "$R/mesure-agent.log" 2>&1 &
PID=$!
sleep "$DUREE_MESURE"
ps -o rss= -o time= -o %cpu= -p "$PID" | tee "$R/mesure.txt" || echec "agent de mesure arrêté"
kill "$PID" 2>/dev/null
# Arrêt propre : derniers lots tentés vers l'adresse fermée ; 30 s au plus.
n=0
while kill -0 "$PID" 2>/dev/null && [ $n -lt 30 ]; do sleep 1; n=$((n + 1)); done
if kill -0 "$PID" 2>/dev/null; then
  echec "agent de mesure non arrêté 30 s après SIGTERM"
  kill -9 "$PID" 2>/dev/null
fi
tail -5 "$R/mesure-agent.log"

# ---------------------------------------------------------------- désinstallation
echo "== désinstallation"
sh "$SCRIPT" --desinstaller --langue fr || echec "désinstallation (code $?)"
sleep 2
for f in /usr/local/etc/rc.d/mirador_agent /usr/local/sbin/mirador-agent /usr/local/etc/mirador-agent /var/db/mirador-agent; do
  [ ! -e "$f" ] || echec "$f encore présent"
done
pw usershow mirador-agent >/dev/null 2>&1 && echec "compte mirador-agent encore présent"
ps -axo command | grep -q '[/]usr/local/sbin/mirador-agent' && echec "agent encore en marche"
fin
