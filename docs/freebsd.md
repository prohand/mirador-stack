# Agent FreeBSD

`mirador-agent` tourne aussi sous FreeBSD, comme service rc.d. Mêmes règles
que sous Linux : il **n'ouvre aucun port**, **n'exécute aucun ordre** reçu
du serveur, tourne sous un compte sans droits et envoie seulement en HTTPS.

## Systèmes pris en charge

- FreeBSD 14 et 15 (essayés à chaque changement de l'agent : 14.5 et 15.1,
  dans une vraie VM de la CI) ; 13 devrait marcher, sans essai.
- amd64 et arm64. Pas d'ARMv7 32 bits.
- Machine physique, VM ou jail avec son propre réseau (VNET).

## Installation (une commande)

Dans mirador : *Machines › Ajouter › Machine Linux, Windows ou FreeBSD*,
créer la commande d'installation, puis sur la machine FreeBSD, **en root**
(sh ou csh), coller la commande FreeBSD affichée. Elle ressemble à :

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install/freebsd -o mirador-agent-install-freebsd.sh
env MIRADOR_JETON=mirador_enrol_… sh mirador-agent-install-freebsd.sh --serveur https://mirador.example.org:9440
```

Puis approuver la machine dans *Machines › À approuver*.

`curl` est nécessaire (`pkg install curl`) : `fetch`, l'outil du système de
base, ne sait pas envoyer le jeton dans un en-tête (le mettre dans l'adresse
le ferait apparaître dans les journaux du serveur).

Le script :

1. télécharge `mirador-agent` (FreeBSD, amd64 ou arm64) depuis votre
   serveur, le jeton dans un en-tête, et vérifie son empreinte SHA-256 ;
2. crée le compte système `mirador-agent` (sans mot de passe ni shell) ;
3. copie le binaire dans `/usr/local/sbin/mirador-agent` (root : l'agent ne
   peut pas le modifier) ;
4. écrit `/usr/local/etc/mirador-agent/agent.conf` (root, lisible par
   l'agent) et le jeton dans `/var/db/mirador-agent/` (agent seulement) ;
5. vérifie la configuration sous le compte de l'agent ;
6. écrit le service `/usr/local/etc/rc.d/mirador_agent`, l'active
   (`sysrc mirador_agent_enable=YES`) et le démarre.

Options : `--nom`, `--site`, `--env`, `--sans-logs`, `--sans-metriques`,
`--ca FICHIER` (autorité interne), `--proxy URL` (proxy sortant, voir
[agents.md](agents.md#proxy)), `--binaire FICHIER` (installer un fichier
déjà téléchargé), `--sha256 EMPREINTE` (refuser un binaire d'une autre
empreinte), `--afficher-config`, `--desinstaller`, `--langue fr|en`.
Relancer le script garde les choix en place (`--avec-logs`,
`--avec-metriques` pour revenir en arrière) et les réglages ajoutés à la main
dans `agent.conf`.

## Service

Le service lance l'agent par `daemon(8)` : relancé 10 s après un arrêt,
sous le compte `mirador-agent`, ses messages dans syslog (étiquette
`mirador-agent`, donc dans `/var/log/messages`).

```sh
service mirador_agent status
service mirador_agent restart
grep mirador-agent /var/log/messages | tail -30
/usr/local/sbin/mirador-agent -une-fois -config /usr/local/etc/mirador-agent/agent.conf   # ce qui serait envoyé
/usr/local/sbin/mirador-agent -diagnostic -config /usr/local/etc/mirador-agent/agent.conf   # liaison avec le serveur
```

## Ce qui est relevé

Mêmes noms de métriques que sous Linux : tableaux de bord et règles servent
aux deux. Tout est lu par `sysctl`, `getfsstat` et `statfs`, sans programme externe
ni droit root.

| Métrique | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (user, nice, system, irq, idle) | `kern.cp_times` |
| `node_load1/5/15` | `vm.loadavg` |
| `node_boot_time_seconds`, `node_time_seconds` | `kern.boottime`, horloge |
| `node_memory_MemTotal/MemFree/MemAvailable_bytes` | `hw.physmem`, pages libres ; disponible = libres + inactives + à nettoyer (*laundry*) |
| `node_memory_SwapTotal/SwapFree_bytes` | `vm.swap_info` |
| `node_filesystem_size/free/avail_bytes`, `files`, `files_free`, `readonly` | `getfsstat` (liste) et `statfs` (chiffres du moment) ; devfs, tmpfs, nullfs, procfs… ignorés |
| `node_network_*` (octets, paquets, erreurs, pertes, état, vitesse) | `net.link.generic.ifdata` (boucle, pflog, pfsync, enc, epair, bridge, tap, tun ignorés) |
| `node_uname_info{sysname="FreeBSD", release, version}` | `uname` |

Seuils de bruit et exclusions : réglables dans *Réglages › Configuration
des agents*, comme sous Linux.

Pas (encore) sous FreeBSD : activité des disques, températures, SMART,
ZFS (état des pools), pare-feu pf, services rc.d, paquets à mettre à jour,
certificats, Docker, processus, ports ouverts, IPAM, relevé en direct,
mises à jour automatiques, checks « processus » et « ping ».

**Logs** : `/var/log/messages` (lisible par tous avec les réglages par
défaut de FreeBSD), lu toutes les 2 s ; la rotation par `newsyslog` est
suivie. Format syslog BSD : `ident` = programme (ex. `sshd`), niveau
deviné depuis le texte (*error*, *warning*…) puisque le fichier ne le note
pas. Mêmes filtres de bruit et de masquage que sous Linux.

## Modèle de surveillance

Le modèle **FreeBSD** s'applique aux machines qui envoient
`node_uname_info{sysname="FreeBSD"}`. Règles (seuils réglables par machine
ou par groupe) : CPU, charge par cœur, mémoire disponible, espace disque,
inodes (UFS seulement : ZFS n'a pas de limite fixe), disque plein sous
4 jours, erreurs réseau, redémarrage, trafic entrant.

## Fichiers

| Chemin | Contenu | Droits |
|---|---|---|
| `/usr/local/sbin/mirador-agent` | agent | root, 0755 |
| `/usr/local/etc/mirador-agent/agent.conf` | configuration | root:mirador-agent, 0640 |
| `/usr/local/etc/rc.d/mirador_agent` | service | root, 0555 |
| `/var/db/mirador-agent/` | token, jeton, état, tampon, position dans le syslog | mirador-agent, 0700 |

## Mise à jour, désinstallation

- **Mise à jour** : relancer la commande d'installation (plus besoin de
  jeton une fois la machine enrôlée : le script utilise le token de la
  machine). Pas de mise à jour automatique sous FreeBSD pour l'instant :
  seules les versions Linux sont signées et publiées comme mises à jour.
- **Désinstallation** : `sh mirador-agent-install-freebsd.sh --desinstaller`,
  puis retirer la machine dans l'interface.

## Sécurité

- Le binaire FreeBSD **n'est pas signé** (comme sous Windows). Le script le
  compare à l'empreinte envoyée par votre serveur dans la même connexion
  HTTPS, et à `--sha256` s'il est donné. Contrôle le plus sûr : télécharger
  `mirador-agent-X.Y.Z-freebsd-amd64` et `SHA256SUMS` depuis la page des
  versions du projet, puis `--binaire` + `--sha256`.
- Le jeton et le proxy passent par un fichier de configuration de curl
  (dossier temporaire root 0700) : jamais sur une ligne de commande visible
  par `ps`.
- Les fichiers de l'agent sont posés par `install -S` (fichier temporaire
  puis renommage) : un lien symbolique posé dans `/var/db/mirador-agent`
  n'est jamais suivi par root.
