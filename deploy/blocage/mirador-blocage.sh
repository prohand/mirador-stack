#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# mirador-blocage : liste de blocage de mirador appliquée sur ce serveur
# (nftables). À installer soi-même, une fois par serveur ; mirador ne
# touche à rien : c'est ce serveur qui vient lire la liste.
#
#   Installer :    sudo sh mirador-blocage.sh   (l'adresse de lecture est demandée)
#   Relire :       sudo systemctl start mirador-blocage.service
#   Voir :         sudo nft list set inet mirador_blocage v4
#   Désinstaller : sudo sh mirador-blocage.sh --retirer
#
# Ce que fait le script :
#   - installe une copie de lui-même dans /usr/local/sbin/mirador-blocage,
#     l'adresse de la liste dans /etc/mirador-blocage.url (lisible par root) ;
#   - une minuterie systemd relit la liste toutes les 15 min ;
#   - chaque lecture remplace la table nftables « inet mirador_blocage » et
#     elle seule : vos propres règles ne sont jamais modifiées ;
#   - les services du serveur et les ports publiés par Docker sont protégés ;
#   - une adresse bloquée ne peut plus ouvrir de connexion vers ce serveur, et
#     celles qu'elle avait ouvertes sont coupées. Les réponses à ce que ce
#     serveur demande lui-même passent (mirador, mises à jour…) ;
#   - la liste ne contient que des adresses et des petits réseaux : toute autre ligne est refusée
#     et l'ancienne liste reste en place ; liste illisible ou injoignable :
#     rien ne change ;
#   - une liste vide n'est crue que si mirador la confirme (en-tête
#     X-Mirador-Blocage: 0) : un proxy peut rendre une réponse vide à sa place ;
#   - mirador ne répond pas, ou une page du proxy arrive à la place de la liste
#     (mise à jour, petite coupure) : cinq essais avant de se dire en échec ;
#   - il se met à jour seul si mirador-agent est installé ici (SPEC § 616) : il
#     prend la version plus récente posée par l'assistant root de l'agent, dont
#     la signature a été vérifiée. Rien ne vient du serveur. Pour l'interdire :
#     MIRADOR_MAJ_RACINE=non dans /etc/mirador-agent/agent.conf ;
#   - à chaque lecture, il envoie à mirador le nom de ce serveur, la version du
#     script et le nombre de paquets bloqués depuis la lecture précédente,
#     rien d'autre.
set -eu

TABLE=mirador_blocage
FICHIER_URL=/etc/mirador-blocage.url
BINAIRE=/usr/local/sbin/mirador-blocage
UNITE=/etc/systemd/system/mirador-blocage
# Nouvelle version, posée par l'assistant root de mirador-agent.
NOUVEAU=/usr/local/lib/mirador-agent/mirador-blocage.sh
MAX=5000
ATTENTES="10 20 40 60" # secondes entre deux essais de lecture
VERSION=7 # dite à mirador, qui signale les scripts trop vieux

erreur() { echo "mirador-blocage : $*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || erreur "à lancer en root (sudo)"
command -v nft >/dev/null 2>&1 || erreur "nft absent (paquet nftables)"
command -v curl >/dev/null 2>&1 || erreur "curl absent"

retirer() {
	systemctl disable --now mirador-blocage.timer 2>/dev/null || true
	rm -f "$UNITE.timer" "$UNITE.service" "$BINAIRE" "$BINAIRE.nouveau" "$FICHIER_URL"
	systemctl daemon-reload 2>/dev/null || true
	nft delete table inet "$TABLE" 2>/dev/null || true
	echo "mirador-blocage retiré (table $TABLE supprimée)"
}

# compter : paquets bloqués par la table en place (remise à zéro à chaque
# lecture, puisque la table est remplacée).
compter() {
	total=0
	for n in $(nft list table inet "$TABLE" 2>/dev/null | sed -n 's/.*counter packets \([0-9][0-9]*\) .* drop.*/\1/p'); do
		total=$((total + n))
	done
	echo "$total"
}

# lire_liste ADRESSE FICHIER : plusieurs essais (SPEC § 538). Toutes les erreurs
# sont réessayées : pendant une mise à jour de mirador, le proxy devant lui
# peut répondre 404 ou 502, ne pas répondre, ou rendre une page web (le
# 29/12, sans doute) : la page est refusée comme une liste abîmée, puis on redemande.
lire_liste() {
	for attente in $ATTENTES fin; do
		: >"$2" # rien de l'essai d'avant, même si curl n'écrit rien
		if ! code=$(printf 'url = "%s"\n' "$1" | curl -fsS --proto =https --max-time 30 --max-filesize 1000000 -D "$2.entetes" -w '%{http_code}' -o "$2" --config -); then
			raison="liste injoignable"
		elif [ "$code" != 200 ]; then
			raison="réponse HTTP $code au lieu de la liste (redirection d'un proxy ?)"
		elif [ ! -s "$2" ] && ! vide_confirmee "$2.entetes"; then
			raison="réponse vide, sans confirmation de mirador (proxy devant lui, ou mirador trop ancien)"
		elif ! liste_bonne "$2"; then
			raison="ligne inattendue dans la liste"
		else
			return 0
		fi
		[ "$attente" = fin ] && erreur "$raison : rien ne change"
		echo "mirador-blocage : $raison, nouvel essai dans $attente s" >&2
		sleep "$attente"
	done
}

# vide_confirmee ENTETES : mirador dit lui-même que la liste est vide (nom de
# l'en-tête en minuscules en HTTP/2).
vide_confirmee() {
	tr -d '\r' <"$1" | grep -qi '^x-mirador-blocage: *0$'
}

# liste_bonne FICHIER : que des adresses ou des réseaux, un par ligne : IPv4
# (/24 au plus large) et IPv6 (/64 au plus large).
liste_bonne() {
	! grep -Evq '^([0-9]{1,3}(\.[0-9]{1,3}){3}(/(2[4-9]|3[0-2]))?|[0-9A-Fa-f]{0,4}(:[0-9A-Fa-f]{0,4}){2,7}(/(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-8]))?)$' "$1"
}

# appliquer : lit la liste et remplace la table (une seule opération nft).
appliquer() {
	[ -r "$FICHIER_URL" ] || erreur "$FICHIER_URL absent : installer d'abord"
	url=$(head -n 1 "$FICHIER_URL")
	verifier_url "$url"
	# Dossier à root seul : personne d'autre ne peut y préparer un fichier.
	dossier=$(mktemp -d)
	trap 'rm -rf "$dossier"' EXIT
	tmp="$dossier/liste"
	# L'adresse est un secret : donnée à curl par l'entrée standard, elle ne
	# se voit pas dans la liste des programmes (ps).
	# « plages=1 » : cette version lit aussi les réseaux (SPEC § 325). Le nom
	# de ce serveur et le nombre de paquets bloqués depuis la dernière lecture
	# sont montrés dans mirador (SPEC § 326).
	nom=$(uname -n | tr -cd 'A-Za-z0-9._-' | cut -c1-63)
	lire_liste "$url?plages=1&v=$VERSION&nom=$nom&bloques=$(compter)" "$tmp"
	n=$(wc -l <"$tmp")
	[ "$n" -le "$MAX" ] || erreur "liste trop longue ($n) : rien ne change"
	v4=$(grep -E '^[0-9./]+$' "$tmp" | paste -sd, - || true)
	v6=$(grep -E ':' "$tmp" | paste -sd, - || true)
	e4="" e6=""
	[ -n "$v4" ] && e4=" elements = { $v4 };"
	[ -n "$v6" ] && e6=" elements = { $v6 };"
	# Réponses (SPEC § 625) : ce que ce serveur, ou un de ses conteneurs, est allé
	# chercher à une adresse bloquée peut revenir. Avant, une adresse de mirador
	# dans la liste empêchait même de lire la suivante.
	# « reprise » : le noyau ne suit les connexions que depuis la première règle
	# qui le demande (celles-ci, parfois). Une connexion plus vieille, ouverte par
	# une adresse bloquée, lui semblerait ouverte par ce serveur dès qu'il y envoie
	# quelque chose : elle est coupée au lieu d'être suivie.
	reprise='tcp flags & (fin | syn | rst | ack) != syn ct state new drop'
	{
		echo "table inet $TABLE"
		echo "delete table inet $TABLE"
		echo "table inet $TABLE {"
		echo "  set v4 { type ipv4_addr; flags interval; auto-merge;$e4 }"
		echo "  set v6 { type ipv6_addr; flags interval; auto-merge;$e6 }"
		echo "  chain entree {"
		echo "    type filter hook input priority -10; policy accept;"
		echo "    ct direction reply accept"
		echo "    ip saddr @v4 counter drop"
		echo "    ip6 saddr @v6 counter drop"
		echo "  }"
		# Ports publiés par Docker : ce trafic traverse le serveur (forward),
		# il ne passe pas par « input ».
		echo "  chain transit {"
		echo "    type filter hook forward priority -10; policy accept;"
		echo "    ip daddr @v4 $reprise"
		echo "    ip6 daddr @v6 $reprise"
		echo "    ct direction reply accept"
		echo "    ip saddr @v4 counter drop"
		echo "    ip6 saddr @v6 counter drop"
		echo "  }"
		echo "  chain sortie {"
		echo "    type filter hook output priority -10; policy accept;"
		echo "    ip daddr @v4 $reprise"
		echo "    ip6 daddr @v6 $reprise"
		echo "  }"
		echo "}"
	} >"$tmp.nft"
	nft -f "$tmp.nft" || erreur "nft a refusé la liste : rien ne change"
	echo "mirador-blocage : $n adresse(s) ou plage(s) bloquée(s)"
}

# se_mettre_a_jour : prend la version posée par l'assistant root de
# mirador-agent, si elle est plus récente. Elle est d'abord essayée : c'est elle
# qui lit la liste cette fois. Si elle échoue, rien n'est remplacé, et la
# version en place fait le travail comme d'habitude.
se_mettre_a_jour() {
	# Le dossier et le fichier : à root, et personne d'autre ne peut y écrire.
	for f in "$(dirname "$NOUVEAU")" "$NOUVEAU"; do
		[ -e "$f" ] || return 0
		if [ "$(find "$f" -prune ! -type l -user 0 ! -perm -020 ! -perm -002)" != "$f" ]; then
			echo "mirador-blocage : $f modifiable par un autre que root, nouvelle version ignorée" >&2
			return 0
		fi
	done
	[ -f "$NOUVEAU" ] || return 0
	v=$(sed -n 's/^VERSION=\([1-9][0-9]\{0,2\}\) .*/\1/p' "$NOUVEAU" | head -n 1)
	[ -n "$v" ] && [ "$v" -gt "$VERSION" ] || return 0
	# Copie à part : ce qui est essayé est exactement ce qui est installé.
	copie=$(mktemp) || return 0
	if ! cp "$NOUVEAU" "$copie"; then
		rm -f "$copie"
		return 0 # dit par cp ; la version en place continue
	fi
	if ! sh "$copie" --appliquer; then
		rm -f "$copie"
		echo "mirador-blocage : version $v essayée sans succès, la version $VERSION reste" >&2
		return 0
	fi
	if install -m 0755 "$copie" "$BINAIRE.nouveau" && mv -f "$BINAIRE.nouveau" "$BINAIRE"; then
		echo "mirador-blocage : script mis à jour, version $VERSION → $v"
	else
		rm -f "$BINAIRE.nouveau"
		echo "mirador-blocage : version $v pas installée (disque plein ?), nouvel essai à la prochaine lecture" >&2
	fi
	rm -f "$copie"
	exit 0 # la liste vient d'être appliquée par la nouvelle version
}

# verifier_url : adresse de lecture, sans caractère qui changerait la
# configuration donnée à curl.
verifier_url() {
	case "$1" in
	*[!A-Za-z0-9._~:/-]*) erreur "adresse : caractère inattendu" ;;
	https://*/blocklist/*.txt) ;;
	*) erreur "adresse attendue : https://…/blocklist/JETON.txt" ;;
	esac
}

# demander_url : adresse collée au clavier (pas sur la ligne de commande :
# elle resterait dans l'historique et dans le journal de sudo).
demander_url() {
	printf 'Adresse de lecture (https://…/blocklist/JETON.txt) : ' >&2
	IFS= read -r url || erreur "adresse attendue"
	installer "$url"
}

installer() {
	verifier_url "$1"
	umask 077
	# Relancé depuis la copie installée : elle est déjà à sa place (« install »
	# refuse de copier un fichier sur lui-même).
	[ "$0" -ef "$BINAIRE" ] || install -m 0755 "$0" "$BINAIRE"
	printf '%s\n' "$1" >"$FICHIER_URL"
	cat >"$UNITE.service" <<EOF
[Unit]
Description=mirador : liste de blocage (nftables)
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=$BINAIRE --appliquer
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=yes
EOF
	cat >"$UNITE.timer" <<EOF
[Unit]
Description=mirador : relire la liste de blocage toutes les 15 min

[Timer]
OnBootSec=2min
OnUnitActiveSec=15min
RandomizedDelaySec=60

[Install]
WantedBy=timers.target
EOF
	chmod 0644 "$UNITE.service" "$UNITE.timer" # sans secret ; systemd se plaint sinon
	systemctl daemon-reload
	systemctl enable --now mirador-blocage.timer
	ATTENTES="" # quelqu'un attend devant l'écran : une erreur se voit tout de suite
	appliquer
	echo "installé : relu toutes les 15 min (systemctl list-timers mirador-blocage.timer)"
}

case "${1:-}" in
--retirer) retirer ;;
--appliquer)
	se_mettre_a_jour
	appliquer
	;;
"") demander_url ;;
https://*) installer "$1" ;;
*) erreur "usage : $0 (l'adresse est demandée) | --appliquer | --retirer" ;;
esac
