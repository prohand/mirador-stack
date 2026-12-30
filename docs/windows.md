# Agent Windows

Sous Windows, `mirador-agent` tourne comme un service. Il suit les mêmes règles que sous Linux : il **n'ouvre aucun
port**, **n'exécute aucun ordre** reçu du serveur et n'envoie ses données qu'en HTTPS.

## Systèmes pris en charge

- Windows Server 2016, 2019, 2022 et 2025, Windows 10 et 11.
- 64 bits seulement : amd64 (x64) ou arm64.
- Un seul groupe de processeurs, donc 64 processeurs logiques au plus.

<a id="installation-une-commande"></a>
## Installer l'agent

Mirador prépare une commande, que vous collez dans PowerShell.

1. Dans Mirador, ouvrez *Machines › Ajouter une machine*, gardez « Machine Linux, Windows ou FreeBSD » et créez la
   commande d'installation.
2. Sur la machine, ouvrez **PowerShell en administrateur** et collez la commande Windows affichée.
3. Approuvez la machine dans *Machines › À approuver*.

La commande ressemble à ceci :

```powershell
$ProgressPreference='SilentlyContinue'; Invoke-WebRequest -UseBasicParsing https://mirador.example.org:9440/api/agent/v1/install/windows -OutFile mirador-agent-install.ps1
$env:MIRADOR_JETON='mirador_enrol_…'; powershell -ExecutionPolicy Bypass -File .\mirador-agent-install.ps1 -Serveur https://mirador.example.org:9440
```

Voici ce que fait le script :

1. Il télécharge `mirador-agent.exe` depuis votre serveur et vérifie son empreinte SHA-256. Le jeton à usage unique part
   dans un en-tête, jamais dans l'adresse.
2. Il copie le programme dans `C:\Program Files\mirador-agent\`, que seuls les administrateurs peuvent modifier.
3. Il crée le service `mirador-agent`, avec un démarrage automatique différé et une relance après un échec. Le service
   tourne sous le **compte virtuel** `NT SERVICE\mirador-agent`, sans mot de passe ni droit d'administrateur.
4. Il écrit la configuration dans `C:\ProgramData\mirador-agent\agent.conf`, que le service peut seulement lire. Le jeton
   va dans `C:\ProgramData\mirador-agent\donnees\`, réservé au service et aux administrateurs.
5. Il vérifie la configuration et démarre le service.

Le script accepte ces options :

| Option | Effet |
|---|---|
| `-Nom` | Donne un nom à la machine. Par défaut, c'est le nom de l'ordinateur, en minuscules. |
| `-Site`, `-Environnement` | Propose un site et un type. |
| `-SansLogs`, `-SansMetriques` | N'envoie pas les journaux, ou pas les métriques. |
| `-AvecLogs`, `-AvecMetriques` | Revient sur l'un de ces deux choix. |
| `-Binaire FICHIER` | Installe un fichier que vous avez déjà téléchargé. |
| `-Sha256 EMPREINTE` | Refuse un binaire qui a une autre empreinte. |

Quand vous relancez le script, il garde les choix en place et les réglages ajoutés à la main dans `agent.conf`.

<a id="tls12"></a>
<a id="anciens-windows-et-tls-13"></a>
### Le téléchargement échoue sur un ancien Windows

Quand mirador-server gère lui-même le HTTPS, il n'accepte par défaut **que TLS 1.3**. Or PowerShell ne sait pas le
parler sous Windows Server 2016, Windows Server 2019 et Windows 10 : le téléchargement échoue. L'agent, lui, parle
toujours TLS 1.3 et n'est pas concerné.

Vous avez trois solutions :

- **Accepter TLS 1.2 sur le serveur**, c'est le plus simple. Dans *Réglages › Sécurité*, bloc « Accès », cochez
  « Accepter TLS 1.2 (anciens Windows) » : c'est appliqué tout de suite, sans redémarrage. Vous pouvez aussi ajouter
  `MIRADOR_TLS_12=oui` dans `server.conf` et redémarrer le serveur ; la case est alors cochée et grisée. Le réglage vaut
  pour les deux écoutes, agents et interface. Seules des suites sûres sont acceptées (échange de clé ECDHE, AES-GCM ou
  ChaCha20), et tout client qui connaît TLS 1.3 continue de l'utiliser.
- **Placer Mirador derrière un proxy inverse** qui accepte aussi TLS 1.2 (voir [proxy-inverse.md](proxy-inverse.md)).
- **Télécharger l'agent vous-même**. Prenez `mirador-agent-X.Y.Z-windows-amd64.exe` et `SHA256SUMS` sur la page des
  versions (Releases) du projet, puis lancez le script avec
  `-Binaire .\mirador-agent-X.Y.Z-windows-amd64.exe -Sha256 <empreinte de SHA256SUMS>`.

<a id="beaucoup-de-postes--paquet-msi"></a>
## Installer sur beaucoup de postes

Pour une GPO, Intune ou `msiexec /qn`, utilisez le paquet MSI avec un **jeton de déploiement**, qui sert à plusieurs
machines. La marche à suivre est dans [agents.md](agents.md#windows--paquet-msi). Le MSI fait le même travail que le
script (service, droits, configuration), en amd64 seulement.

## Ce qui est relevé

Les métriques portent les mêmes noms que sous Linux, pour que les tableaux de bord et les règles servent aux deux.

| Métrique | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (idle, user, system, irq, softirq = DPC) | Temps des processeurs |
| `node_boot_time_seconds`, `node_time_seconds` | Durée de marche et horloge |
| `node_memory_MemTotal_bytes`, `node_memory_MemAvailable_bytes` | État de la mémoire |
| `windows_memory_commit_bytes`, `windows_memory_commit_limit_bytes` | Mémoire engagée (RAM et fichier d'échange) |
| `node_filesystem_size/free/avail_bytes`, `node_filesystem_readonly` (`mountpoint="C:"`) | Volumes fixes |
| `node_disk_*` (lectures, écritures, octets, temps) | Compteurs des volumes |
| `node_network_*` (octets, paquets, erreurs, pertes, état, vitesse) | Cartes réseau, sans les filtres ni la boucle locale |
| `node_uname_info{sysname="Windows", release, version}` | Version, par exemple *Windows Server 2022 Standard 21H2 (20348.2849)* |
| `windows_service_running{name, start_mode}` | État de chaque service : 1 en marche, 0 arrêté |
| `mirador_windows_antivirus_ok`, `mirador_windows_antivirus_signatures_timestamp_seconds` | Centre de sécurité (service Defender sur un serveur) et date des signatures |
| `mirador_heure_synchronisee`, `mirador_heure_source_info{serveur, service}` | Mise à l'heure et serveur de temps, chaque heure |
| `node_dmi_info`, `node_cpu_info` | Fabricant, modèle, BIOS et processeur, lus dans le registre chaque heure |
| `mirador_windows_disque_chiffre` | BitLocker sur le disque du système |

L'agent suit aussi les sauvegardes de Windows Server Backup et de Veeam Agent, d'après leur journal d'événements. Sur un
hôte Hyper-V, il relève les VM si vous ajoutez son compte au groupe local « Administrateurs Hyper-V ».

Certaines mesures de l'agent Linux n'existent pas encore sous Windows : charge (load), swap, températures, SMART,
pare-feu, certificats, Docker, processus, ports ouverts, Proxmox, IPAM, relevé en direct et mises à jour automatiques.

**Pour les journaux**, l'agent lit les journaux d'événements *Système* et *Application*, aux niveaux critique, erreur,
avertissement et information. Il les envoie sous la même forme que les lignes de journald :

- `unit` est la source de l'événement.
- `ident` est le nom du journal.
- `level` vaut crit, err, warning ou info.
- Le message commence par le numéro de l'événement (`[7036] …`).

Le journal *Sécurité* n'est pas envoyé en entier. L'agent n'y prend que quelques événements utiles à la cybersécurité :
connexions ratées, connexions par le bureau à distance, comptes créés, supprimés ou verrouillés, mots de passe changés,
ajouts à un groupe et journal effacé.

## Modèle de surveillance

Le modèle **Windows** s'applique tout seul aux machines qui envoient `node_uname_info{sysname="Windows"}`. Il surveille le
CPU, la mémoire disponible, la mémoire engagée, l'espace disque, un disque plein sous 4 jours, les services automatiques
arrêtés, les erreurs réseau, les redémarrages et le trafic entrant. Les seuils se règlent par machine ou par groupe.

La règle des services automatiques ignore ceux qui s'arrêtent d'eux-mêmes (mises à jour, `sppsvc`, `RemoteRegistry`,
`BITS`…). Les services différés ou lancés par un déclencheur ne sont pas contrôlés.

Avec d'autres modèles, seuls les checks HTTP(S), port TCP et DNS marchent sous Windows. Les checks de processus, de ping,
de fichier et de dossier ne sont pas envoyés à l'agent, et la page des seuils de la machine le signale.

## Fichiers

| Chemin | Contenu | Droits |
|---|---|---|
| `C:\Program Files\mirador-agent\mirador-agent.exe` | L'agent | Écriture pour les administrateurs, lecture pour tous |
| `C:\ProgramData\mirador-agent\agent.conf` | La configuration | Tout pour SYSTEM et les administrateurs, lecture pour le service |
| `C:\ProgramData\mirador-agent\donnees\` | Le jeton, l'état, le tampon et `agent.log` | Tout pour SYSTEM et les administrateurs, modification pour le service |

`agent.log` contient les messages de l'agent. À 4 Mio, il devient `agent.log.1` et un nouveau fichier commence.

<a id="commandes-utiles-powershell-en-administrateur"></a>
## Commandes utiles

À lancer dans PowerShell, ouvert en administrateur :

```powershell
Get-Service mirador-agent                                   # état
Restart-Service mirador-agent
Get-Content C:\ProgramData\mirador-agent\donnees\agent.log -Tail 30
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -une-fois -config C:\ProgramData\mirador-agent\agent.conf   # ce qui serait envoyé
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf  # liaison avec le serveur
```

<a id="mise-à-jour-désinstallation"></a>
## Mettre à jour ou désinstaller

**Pour mettre à jour**, relancez la commande d'installation. Vous n'avez pas besoin d'un nouveau jeton d'enrôlement : le
script utilise celui de la machine. L'agent Windows ne se met pas encore à jour tout seul.

**Pour désinstaller**, lancez `.\mirador-agent-install.ps1 -Desinstaller`, puis supprimez la machine dans l'interface.
Ajoutez `-Purger` pour supprimer aussi la configuration, le jeton et l'état.

## Sécurité

Le binaire Windows **n'est pas signé** : il n'a pas de certificat Authenticode, et PowerShell 5.1 ne sait pas vérifier une
signature Ed25519. Le script compare le fichier à l'empreinte envoyée par votre serveur dans la même connexion HTTPS, et à
`-Sha256` si vous l'avez donné. Le contrôle le plus sûr consiste à utiliser `-Binaire` et `-Sha256` avec le `SHA256SUMS`
officiel.

Le compte du service n'a aucun droit d'administrateur. Il lit les journaux *Système* et *Application* grâce à leurs
droits par défaut. Pour le journal *Sécurité*, l'installation l'ajoute au groupe « Lecteurs des journaux d'événements ».
