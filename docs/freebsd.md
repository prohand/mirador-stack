# Agent FreeBSD

Sous FreeBSD, `mirador-agent` tourne comme un service rc.d, sous un compte sans droits. Il suit les mêmes règles que sous
Linux : il **n'ouvre aucun port**, **n'exécute aucun ordre** reçu du serveur et n'envoie ses données qu'en HTTPS.

## Systèmes pris en charge

- FreeBSD 14 et 15. Chaque changement de l'agent est essayé sur 14.5 et 15.1, dans de vraies VM. FreeBSD 13 devrait
  marcher, mais n'est pas essayé.
- Processeurs amd64 et arm64. L'ARMv7 32 bits n'est pas pris en charge.
- Machine physique, VM, ou jail avec son propre réseau (VNET).

<a id="installation-une-commande"></a>
## Installer l'agent

Mirador prépare une commande, que vous collez sur la machine. Il faut d'abord `curl` (`pkg install curl`) : `fetch`,
l'outil du système de base, ne sait pas envoyer le jeton dans un en-tête, et un jeton mis dans l'adresse finirait dans les
journaux du serveur.

1. Dans Mirador, ouvrez *Machines › Ajouter une machine*, gardez « Machine Linux, Windows ou FreeBSD » et créez la
   commande d'installation.
2. Sur la machine, **en root** (sh ou csh), collez la commande FreeBSD affichée.
3. Approuvez la machine dans *Machines › À approuver*.

La commande ressemble à ceci :

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install/freebsd -o mirador-agent-install-freebsd.sh
env MIRADOR_JETON=mirador_enrol_… sh mirador-agent-install-freebsd.sh --serveur https://mirador.example.org:9440
```

Voici ce que fait le script :

1. Il télécharge `mirador-agent` pour votre processeur depuis votre serveur, avec le jeton dans un en-tête, et vérifie son
   empreinte SHA-256.
2. Il crée le compte système `mirador-agent`, sans mot de passe ni shell.
3. Il copie le binaire dans `/usr/local/sbin/mirador-agent`. Le fichier appartient à root : l'agent ne peut pas le
   modifier.
4. Il écrit la configuration dans `/usr/local/etc/mirador-agent/agent.conf`, qui appartient à root et que l'agent peut
   lire. Le jeton va dans `/var/db/mirador-agent/`, réservé à l'agent.
5. Il vérifie la configuration sous le compte de l'agent.
6. Il écrit le service `/usr/local/etc/rc.d/mirador_agent`, l'active (`sysrc mirador_agent_enable=YES`) et le démarre.

Le script accepte ces options :

| Option | Effet |
|---|---|
| `--nom` | Donne un nom à la machine. |
| `--site`, `--env` | Propose un site et un type. |
| `--sans-logs`, `--sans-metriques` | N'envoie pas les journaux, ou pas les métriques. |
| `--avec-logs`, `--avec-metriques` | Revient sur l'un de ces deux choix. |
| `--ca FICHIER` | Accepte le certificat d'une autorité interne. |
| `--proxy URL` | Passe par un proxy pour sortir (voir [agents.md](agents.md#proxy)). |
| `--binaire FICHIER` | Installe un fichier que vous avez déjà téléchargé. |
| `--sha256 EMPREINTE` | Refuse un binaire qui a une autre empreinte. |
| `--afficher-config` | Affiche la configuration et s'arrête. |
| `--desinstaller` | Désinstalle l'agent. |
| `--langue fr\|en` | Choisit la langue des messages. |

Quand vous relancez le script, il garde les choix en place et les réglages ajoutés à la main dans `agent.conf`.

## Service

Le service lance l'agent par `daemon(8)`, sous le compte `mirador-agent`. Si l'agent s'arrête, il est relancé au bout de
10 secondes. Ses messages vont dans syslog avec l'étiquette `mirador-agent`, donc dans `/var/log/messages`.

```sh
service mirador_agent status
service mirador_agent restart
grep mirador-agent /var/log/messages | tail -30
/usr/local/sbin/mirador-agent -une-fois -config /usr/local/etc/mirador-agent/agent.conf   # ce qui serait envoyé
/usr/local/sbin/mirador-agent -diagnostic -config /usr/local/etc/mirador-agent/agent.conf   # liaison avec le serveur
```

## Ce qui est relevé

Les métriques portent les mêmes noms que sous Linux, pour que les tableaux de bord et les règles servent aux deux.
L'agent lit tout par `sysctl`, `getfsstat` et `statfs`, sans lancer de programme externe et sans droit root.

| Métrique | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (user, nice, system, irq, idle) | `kern.cp_times` |
| `node_load1/5/15` | `vm.loadavg` |
| `node_boot_time_seconds`, `node_time_seconds` | `kern.boottime` et l'horloge |
| `node_memory_MemTotal/MemFree/MemAvailable_bytes` | `hw.physmem` et les pages libres. La mémoire disponible compte les pages libres, inactives et à nettoyer (*laundry*). |
| `node_memory_SwapTotal/SwapFree_bytes` | `vm.swap_info` |
| `node_filesystem_size/free/avail_bytes`, `files`, `files_free`, `readonly` | `getfsstat` pour la liste, `statfs` pour les chiffres du moment. Les systèmes de fichiers devfs, tmpfs, nullfs, procfs… sont ignorés. |
| `node_network_*` (octets, paquets, erreurs, pertes, état, vitesse) | `net.link.generic.ifdata`. Les interfaces de boucle locale, pflog, pfsync, enc, epair, bridge, tap et tun sont ignorées. |
| `node_uname_info{sysname="FreeBSD", release, version}` | `uname` |

Les seuils de bruit et les exclusions se règlent dans *Machines › Configuration des agents*, comme sous Linux.

Certaines mesures de l'agent Linux n'existent pas encore sous FreeBSD : activité des disques, températures, SMART, état
des pools ZFS, pare-feu pf, services rc.d, paquets à mettre à jour, certificats, Docker, processus, ports ouverts, IPAM,
relevé en direct, mises à jour automatiques, checks « processus » et « ping ».

**Pour les journaux**, l'agent lit `/var/log/messages` toutes les 2 secondes et suit la rotation faite par `newsyslog`.
Avec les réglages par défaut de FreeBSD, tout le monde peut lire ce fichier. Dans chaque ligne, `ident` est le nom du
programme, par exemple `sshd`. Comme le fichier ne note pas le niveau, l'agent le devine d'après le texte (*error*,
*warning*…). Les filtres de bruit et de masquage sont les mêmes que sous Linux.

## Modèle de surveillance

Le modèle **FreeBSD** s'applique tout seul aux machines qui envoient `node_uname_info{sysname="FreeBSD"}`. Il surveille le
CPU, la charge par cœur, la mémoire disponible, l'espace disque, les inodes, un disque plein sous 4 jours, les erreurs
réseau, les redémarrages et le trafic entrant. Les inodes ne sont suivis que sur UFS, car ZFS n'a pas de limite fixe. Les
seuils se règlent par machine ou par groupe.

## Fichiers

| Chemin | Contenu | Droits |
|---|---|---|
| `/usr/local/sbin/mirador-agent` | L'agent | root, 0755 |
| `/usr/local/etc/mirador-agent/agent.conf` | La configuration | root:mirador-agent, 0640 |
| `/usr/local/etc/rc.d/mirador_agent` | Le service | root, 0555 |
| `/var/db/mirador-agent/` | Le jeton de la machine, le jeton d'enrôlement, l'état, le tampon et la position dans le syslog | mirador-agent, 0700 |

<a id="mise-à-jour-désinstallation"></a>
## Mettre à jour ou désinstaller

**Pour mettre à jour**, relancez la commande d'installation. Vous n'avez pas besoin d'un nouveau jeton d'enrôlement : le
script utilise celui de la machine. L'agent FreeBSD ne se met pas encore à jour tout seul, car seules les versions Linux
sont signées et publiées comme mises à jour.

**Pour désinstaller**, lancez `sh mirador-agent-install-freebsd.sh --desinstaller`, puis supprimez la machine dans
l'interface.

## Sécurité

- Le binaire FreeBSD **n'est pas signé**, comme celui de Windows. Le script le compare à l'empreinte envoyée par votre
  serveur dans la même connexion HTTPS, et à `--sha256` si vous l'avez donné. Pour le contrôle le plus sûr, téléchargez
  `mirador-agent-X.Y.Z-freebsd-amd64` et `SHA256SUMS` depuis la page des versions du projet, puis utilisez `--binaire` et
  `--sha256`.
- Le jeton et le proxy passent par un fichier de configuration de curl, dans un dossier temporaire réservé à root (0700).
  Ils n'apparaissent jamais sur une ligne de commande visible par `ps`.
- Les fichiers de l'agent sont posés par `install -S`, qui écrit un fichier temporaire puis le renomme. Root ne suit donc
  jamais un lien symbolique posé dans `/var/db/mirador-agent`.
