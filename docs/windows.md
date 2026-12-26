# Agent Windows

`mirador-agent` tourne aussi sous Windows, comme service. Mêmes règles que
sous Linux : il **n'ouvre aucun port**, **n'exécute aucun ordre** reçu du
serveur, et envoie seulement en HTTPS.

## Systèmes pris en charge

- Windows Server 2016, 2019, 2022, 2025 ; Windows 10 et 11.
- 64 bits seulement : amd64 (x64) ou arm64.
- Un seul groupe de processeurs (64 processeurs logiques au plus).

## Installation (une commande)

Dans mirador : *Machines › Ajouter › Machine Linux, Windows ou FreeBSD*, créer la
commande d'installation, puis sur la machine Windows, dans **PowerShell en
administrateur**, coller la commande Windows affichée. Elle ressemble à :

```powershell
$ProgressPreference='SilentlyContinue'; Invoke-WebRequest -UseBasicParsing https://mirador.example.org:9440/api/agent/v1/install/windows -OutFile mirador-agent-install.ps1
$env:MIRADOR_JETON='mirador_enrol_…'; powershell -ExecutionPolicy Bypass -File .\mirador-agent-install.ps1 -Serveur https://mirador.example.org:9440
```

Puis approuver la machine dans *Machines › À approuver*.

Le script :

1. télécharge `mirador-agent.exe` depuis votre serveur (le jeton à usage
   unique part dans un en-tête, jamais dans l'adresse) et vérifie son
   empreinte SHA-256 ;
2. le copie dans `C:\Program Files\mirador-agent\` (modifiable par les
   administrateurs seulement) ;
3. crée le service `mirador-agent` : démarrage automatique (différé),
   relancé après un échec, sous le **compte virtuel**
   `NT SERVICE\mirador-agent` (aucun mot de passe, aucun droit
   d'administrateur) ;
4. écrit `C:\ProgramData\mirador-agent\agent.conf` (lecture seule pour le
   service) et le jeton dans `C:\ProgramData\mirador-agent\donnees\`
   (service et administrateurs seulement) ;
5. vérifie la configuration et démarre le service.

Options : `-Nom` (nom de la machine, par défaut le nom de l'ordinateur en
minuscules), `-Site`, `-Environnement`, `-SansLogs`, `-SansMetriques`,
`-Binaire FICHIER` (installer un fichier déjà téléchargé), `-Sha256
EMPREINTE` (refuser un binaire d'une autre empreinte). Relancer le script
garde les choix en place (`-AvecLogs`, `-AvecMetriques` pour revenir en
arrière) et les réglages ajoutés à la main dans `agent.conf`.

<a id="tls12"></a>
### Anciens Windows et TLS 1.3

Quand mirador-server gère lui-même le HTTPS, il n'accepte **que TLS 1.3**
par défaut. PowerShell sous Windows Server 2016/2019 et Windows 10 ne sait
pas faire de TLS 1.3 : le téléchargement échoue. Solutions :

- **le plus simple** : cocher **Sécurité › Accès › Accepter TLS 1.2** dans
  l'interface (appliqué tout de suite, sans redémarrage), ou ajouter
  `MIRADOR_TLS_12=oui` dans `server.conf` et redémarrer le serveur (la case
  est alors cochée et grisée) : TLS 1.2 est alors accepté aussi, avec des suites
  sûres seulement (échange de clé ECDHE, AES-GCM ou ChaCha20) ; TLS 1.3
  reste préféré pour tout client qui le connaît. Vaut pour les deux écoutes
  (agents et interface) ;
- ou placer mirador derrière un proxy inverse qui accepte aussi TLS 1.2
  (voir [proxy-inverse.md](proxy-inverse.md)) ;
- ou télécharger `mirador-agent-X.Y.Z-windows-amd64.exe` et `SHA256SUMS`
  depuis la page des versions (Releases) du projet, et lancer le script
  avec `-Binaire .\mirador-agent-X.Y.Z-windows-amd64.exe -Sha256 <empreinte de SHA256SUMS>`.

L'agent lui-même (écrit en Go) parle toujours TLS 1.3 : seul le
téléchargement par PowerShell est concerné.

## Beaucoup de postes : paquet MSI

Pour une GPO, Intune ou `msiexec /qn` : paquet MSI et **jeton de
déploiement** (un jeton pour N machines), voir
[agents.md](agents.md#windows--paquet-msi). Le MSI fait le même travail
que le script (service, droits, configuration) ; amd64 seulement.

## Ce qui est relevé

Mêmes noms de métriques que sous Linux : tableaux de bord et règles servent
aux deux.

| Métrique | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (idle, user, system, irq, softirq = DPC) | temps des processeurs |
| `node_boot_time_seconds`, `node_time_seconds` | durée de marche, horloge |
| `node_memory_MemTotal_bytes`, `node_memory_MemAvailable_bytes` | état de la mémoire |
| `windows_memory_commit_bytes`, `windows_memory_commit_limit_bytes` | mémoire engagée (RAM + fichier d'échange) |
| `node_filesystem_size/free/avail_bytes`, `node_filesystem_readonly` (`mountpoint="C:"`) | volumes fixes |
| `node_disk_*` (lectures, écritures, octets, temps) | compteurs des volumes |
| `node_network_*` (octets, paquets, erreurs, pertes, état, vitesse) | cartes réseau (filtres et boucle locale ignorés) |
| `node_uname_info{sysname="Windows", release, version}` | version (ex. *Windows Server 2022 Standard 21H2 (20348.2849)*) |
| `windows_service_running{name, start_mode}` | 1 en marche, 0 arrêté, pour chaque service |
| `mirador_windows_antivirus_ok`, `mirador_windows_antivirus_signatures_timestamp_seconds` | centre de sécurité (service Defender sur un serveur), date des signatures |
| `mirador_heure_synchronisee`, `mirador_heure_source_info{serveur, service}` | mise à l'heure et serveur de temps, chaque heure |
| `node_dmi_info`, `node_cpu_info` | fabricant, modèle, BIOS, processeur : registre, chaque heure |
| `mirador_windows_disque_chiffre` | BitLocker sur le disque du système |

Pas (encore) sous Windows : charge (load), swap, températures, SMART,
pare-feu, certificats, Docker, processus, ports ouverts, Proxmox, IPAM,
relevé en direct, mises à jour automatiques.

**Logs** : journaux d'événements *Système* et *Application* (niveaux
critique, erreur, avertissement, information), envoyés comme les lignes de
journald : `unit` = source de l'événement, `ident` = nom du journal,
`level` = crit/err/warning/info, message précédé du numéro d'événement
(`[7036] …`). Le journal *Sécurité* n'est pas lu.

## Modèle de surveillance

Le modèle **Windows** s'applique aux machines qui envoient
`node_uname_info{sysname="Windows"}`. Règles (seuils réglables par machine
ou par groupe) : CPU, mémoire disponible, mémoire engagée, espace disque,
disque plein sous 4 jours, service automatique arrêté, erreurs réseau,
redémarrage, trafic entrant.

« Service automatique arrêté » ignore les services qui s'arrêtent d'eux-mêmes
(mises à jour, `sppsvc`, `RemoteRegistry`, `BITS`…) ; les services différés
ou à déclencheur ne sont pas contrôlés.

Checks des autres modèles possibles sous Windows : HTTP(S), port TCP et DNS.
Processus, ping, fichier et dossier ne sont pas envoyés à l'agent (la page
des seuils de la machine le dit).

## Fichiers

| Chemin | Contenu | Droits |
|---|---|---|
| `C:\Program Files\mirador-agent\mirador-agent.exe` | agent | administrateurs en écriture, tous en lecture |
| `C:\ProgramData\mirador-agent\agent.conf` | configuration | SYSTEM + administrateurs total, service lecture |
| `C:\ProgramData\mirador-agent\donnees\` | token, état, tampon, `agent.log` | SYSTEM + administrateurs total, service modification |

`agent.log` (4 Mio, puis `agent.log.1`) contient les messages de l'agent.

## Commandes utiles (PowerShell en administrateur)

```powershell
Get-Service mirador-agent                                   # état
Restart-Service mirador-agent
Get-Content C:\ProgramData\mirador-agent\donnees\agent.log -Tail 30
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -une-fois -config C:\ProgramData\mirador-agent\agent.conf   # ce qui serait envoyé
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf  # liaison avec le serveur
```

## Mise à jour, désinstallation

- **Mise à jour** : relancer la commande d'installation (plus besoin de
  jeton une fois la machine enrôlée : le script utilise le token de la
  machine). Pas de mise à jour automatique sous Windows pour l'instant.
- **Désinstallation** : `.\mirador-agent-install.ps1 -Desinstaller`
  (ajouter `-Purger` pour effacer aussi configuration, token et état), puis
  retirer la machine dans l'interface.

## Sécurité

- Le binaire Windows **n'est pas signé** (pas de vérification Ed25519 dans
  PowerShell 5.1, pas de certificat Authenticode). Le script le compare à
  l'empreinte envoyée par votre serveur dans la même connexion HTTPS, et à
  `-Sha256` s'il est donné. Contrôle le plus sûr : `-Binaire` + `-Sha256`
  avec le `SHA256SUMS` officiel.
- Le compte du service n'a aucun droit d'administrateur ; il lit les
  journaux d'événements grâce aux droits par défaut des journaux *Système*
  et *Application*.
