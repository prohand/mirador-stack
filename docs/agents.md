# Installer les agents

`mirador-agent` envoie les mesures et les journaux d'une machine à
mirador-server, en HTTPS. Il **n'ouvre aucun port** et **n'exécute aucun
ordre** reçu du serveur. English: [en/agents.md](en/agents.md).

## Le principe

1. Dans mirador : *Machines › Ajouter › Machine Linux, Windows ou FreeBSD*. On choisit
   (facultatif) le nom, le site, le type et le groupe, puis **Créer la
   commande d'installation** : un **jeton d'enrôlement** est créé.
2. On colle la commande affichée sur la machine (root sous Linux,
   administrateur sous Windows).
3. La machine apparaît dans *Machines › À approuver* : on l'approuve. Elle
   reçoit alors son token et commence à envoyer.

Le jeton est à usage unique et expire (1 h, 24 h ou 7 jours). Il n'est
affiché qu'une fois. Pour beaucoup de machines, voir
[Installation en masse](#installation-en-masse).

Adresse à donner aux agents (la commande affichée par mirador contient déjà la
bonne) :

- installation du [démarrage rapide](demarrage-rapide.md) : votre nom, **avec le port 9440**,
  ex. `https://mirador.example.org:9440` ;
- derrière un [proxy inverse](proxy-inverse.md) : le nom réservé aux agents, sans port,
  ex. `https://agents.mirador.example.org`.

Le token de la machine est **changé tout seul tous les 90 jours** : l'agent
reçoit le nouveau, l'enregistre et redémarre ; l'ancien reste valable 24 h
après le premier envoi avec le nouveau. Rien à faire (ligne « Token de …
renouvelé automatiquement » dans le journal d'audit). Un token donné à la
main (Telegraf, script) n'est jamais changé.

## Linux

Toute distribution **avec systemd** : Debian, Ubuntu, RHEL, Rocky, Alma,
Fedora, openSUSE, Arch… Processeurs : amd64, arm64 et **armv7** (Raspberry
Pi en système 32 bits).

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install -o mirador-agent-install.sh
MIRADOR_JETON=mirador_enrol_… bash mirador-agent-install.sh --serveur https://mirador.example.org:9440
```

Options utiles (liste complète : en-tête du script) :

| Option | Effet |
|---|---|
| `--nom NOM` | nom de la machine (défaut : nom d'hôte court ; un nom trop banal comme `localhost` est refusé) |
| `--site S`, `--env T` | site et type proposés (l'interface décide à l'approbation) |
| `--sans-logs`, `--sans-metriques` | n'envoyer que les métriques, ou que les journaux |
| `--auto-update` | mises à jour signées installées seules |
| `--avec-logs`, `--avec-metriques`, `--sans-auto-update` | l'inverse ; sans ces options, relancer le script garde les choix déjà en place |
| `--docker`, `--pare-feu`, `--smart` `oui\|non\|auto` | imposer ou refuser une collecte (défaut : détection) ; le choix est gardé quand le script est relancé, `auto` pour revenir à la détection |
| `--ca FICHIER` | autorité de certification interne (PEM), si le certificat du serveur vient d'une PKI d'entreprise ; copiée dans `/etc/mirador-agent/ca.pem` |
| `--proxy URL` | proxy HTTP(S) sortant (`http://hôte:port`, `https://`, `socks5://`, ou `direct`) : voir [Proxy sortant](#proxy) |
| `--langue fr\|en` | langue des messages (défaut : celle du système) |
| `--direct` | ancien mode sans mirador-server (VictoriaMetrics / VictoriaLogs derrière un proxy) |
| `--desinstaller` | retirer l'agent (la machine reste à supprimer dans l'interface) |

Ce que fait le script : utilisateur système `mirador-agent` sans droits root,
binaire dans `/var/lib/mirador-agent/bin`, configuration dans
`/etc/mirador-agent`, service systemd durci, petit assistant root (toutes
les 15 min) pour les mesures réservées à root.

Relancer le script (ou celui de Windows, de FreeBSD, du collecteur) garde les
réglages ajoutés à la main dans `agent.conf` (`MIRADOR_CHECKS=non`,
`MIRADOR_MASQUAGE_PLANCHER`…) et les cite à l'écran. Un réglage inconnu de la
version installée est retiré, avec un message : il empêcherait le démarrage.

### Mises à jour en attente

L'agent compte les paquets à mettre à jour avec l'outil de la machine :
`apt` (Debian, Ubuntu), `dnf` (RHEL, Rocky, Alma, Fedora) ou `zypper`
(openSUSE). Il les lance **sans root**, sur le cache local, toutes les 6 h.
Le cache est tenu à jour par le système (tâches `apt`, `dnf-makecache`,
`zypper`) : rien à faire.

Avec `dnf` 5 ou `zypper`, la limite mémoire du service passe de 150 à
300 Mo (ces outils prennent ~150 Mo quelques secondes).

### Charge (load) dans un LXC ou un conteneur

Un conteneur voit en général la charge de **son hôte**, pas la sienne. L'agent
le reconnaît et ne l'envoie pas : pas de courbe de charge, et pas de fausse
alerte. L'hôte, lui, envoie la sienne. CPU et mémoire ne changent pas.

Pour avoir la charge propre à chaque LXC, `lxcfs` doit tourner avec l'option
`-l` sur le Proxmox ; l'agent l'envoie alors tout seul.

### SELinux

Sous SELinux « enforcing » (RHEL, Rocky, Alma, Fedora), le script étiquette
les dossiers des binaires (`bin_t`), sinon systemd refuse de lancer l'agent.
L'étiquette est retirée à la désinstallation.

## FreeBSD

FreeBSD 14 et 15, amd64 et arm64 : copier la commande FreeBSD affichée par
l'interface dans un shell root (sh ou csh). Service rc.d, compte sans
droits, pas de mise à jour automatique. Détails : [freebsd.md](freebsd.md).

## Windows

Windows Server 2016 à 2025, Windows 10 et 11, 64 bits. Détails :
[windows.md](windows.md).

**Une machine** : copier la commande Windows affichée par l'interface dans
PowerShell en administrateur.

**Beaucoup de machines** : paquet MSI (GPO, Intune, `msiexec`), voir
ci-dessous.

## Installation en masse

### Jeton de déploiement

Dans *Machines › Ajouter*, ouvrir **Options** et mettre **Machines** à plus
de 1 (jusqu'à 10 000) ; durée jusqu'à **30 jours**. Le même jeton sert alors
à ce nombre de machines. Sans nom imposé : chaque machine garde son nom
d'hôte. Chaque machine reste **à approuver** (bouton « Approuver les N » dans
*Machines*, au-dessus des machines en attente).

En ligne de commande sur le serveur :

```sh
mirador-server jeton -machines 200 -duree 720h -site siege -groupe postes
```

### Windows : paquet MSI

Télécharger le MSI depuis *Machines › Ajouter* (bouton **Télécharger le
MSI**) ou depuis la page des versions (`mirador-agent-VERSION-windows-amd64.msi`).

**Intune ou msiexec** (silencieux) :

```bat
msiexec /i mirador-agent-windows-amd64.msi /qn SERVEUR=https://mirador.example.org:9440 JETON=mirador_enrol_…
```

Propriétés : `SERVEUR`, `JETON`, `NOM`, `SITE`, `ENV`, `CA` (fichier PEM),
`PROXY` (proxy sortant), `SANSLOGS=1`, `SANSMETRIQUES=1` (`0` : l'inverse ; sans
elles, une réinstallation garde le choix en place). Ni le jeton ni le
proxy ne sont écrits dans le journal de msiexec.

**GPO** (installation de logiciel, qui ne passe pas de propriétés) : poser à
côté du MSI, sur le même partage, un fichier `mirador-deploiement.conf`
(l'interface affiche son contenu) :

```ini
MIRADOR_SERVEUR=https://mirador.example.org:9440
MIRADOR_JETON=mirador_enrol_…
```

Clés possibles : `MIRADOR_SERVEUR`, `MIRADOR_JETON`, `MIRADOR_NOM`,
`MIRADOR_SITE`, `MIRADOR_ENV`, `MIRADOR_CA` (nom d'un fichier PEM posé à
côté), `MIRADOR_PROXY`, `MIRADOR_JOURNAL=non`, `MIRADOR_METRIQUES=non`.
Enlever une ligne `=non` garde le choix en place : écrire `=oui` pour revenir
en arrière.

**Mise à jour** : déployer le MSI de la nouvelle version, sans propriété :
la configuration est gardée. **Retrait** : désinstaller le produit
« mirador-agent » (la configuration reste dans `C:\ProgramData\mirador-agent`).

Le MSI n'est pas signé (Authenticode) : comparer son empreinte avec
`SHA256SUMS` de la version.

Une **réparation** du MSI ne change jamais la configuration (même avec
`SERVEUR=…`) : pour changer d'adresse, voir
[Changer l'adresse du serveur](#changer-adresse). Un dossier
`C:\ProgramData\mirador-agent` créé d'avance par un utilisateur (pas par un
administrateur) est mis de côté (`mirador-agent.suspect-…`) et l'agent part
d'un dossier neuf.

**Jeton fuité** (partage GPO lisible par tous les ordinateurs du domaine,
ligne de commande `msiexec` gardée par l'audit Windows ou l'EDR…) :
*Machines › Ajouter une machine › Jetons en cours › Révoquer* (ou
`mirador-server jetons` puis `revoquer-jeton NUMÉRO`). Les machines déjà en
attente restent à approuver ou refuser.

### Linux : Ansible, Salt, scripts

Le même jeton de déploiement sert pour toutes les machines :

```yaml
- name: Installer mirador-agent
  ansible.builtin.shell: |
    curl -fsSL https://mirador.example.org:9440/api/agent/v1/install -o /tmp/mirador-agent-install.sh
    bash /tmp/mirador-agent-install.sh --serveur https://mirador.example.org:9440
  environment:
    MIRADOR_JETON: "{{ mirador_jeton }}"
  args:
    creates: /etc/mirador-agent/agent.conf
  no_log: true
```

### Beaucoup de machines derrière une même adresse (NAT)

Le serveur limite les demandes par adresse : 20 d'affilée, puis une par
seconde. Une machine refusée réessaie seule (de 30 s à 5 min) : rien n'est
perdu, l'arrivée est seulement étalée.

## Autorité de certification interne

Si le certificat du serveur est signé par une autorité de l'entreprise
(et non par une autorité publique comme Let's Encrypt), donner son
certificat (PEM) à l'agent : `--ca` (Linux), `-Ca` (PowerShell), `CA=`
(MSI). Elle **s'ajoute** aux autorités du système ; seuls des certificats
d'autorité sont acceptés.

<a id="proxy"></a>
## Proxy sortant

Pour une machine qui ne sort vers Internet que par un proxy d'entreprise.

**À l'installation** : *Machines › Ajouter › Options › Proxy HTTP(S)*. Le
proxy est ajouté aux commandes affichées (téléchargement compris) : `--proxy`
(Linux, collecteur), `-Proxy` (PowerShell), `PROXY=` (MSI), `MIRADOR_PROXY=`
(fichier de la GPO). Il est gardé dans `agent.conf` (`MIRADOR_PROXY`).

**Ensuite, dans l'interface** : *Réglages › Configuration des agents › Proxy
HTTP(S) vers ce serveur*, pour toutes les machines, un groupe ou une
machine. Si le serveur reste injoignable par ce proxy pendant 5 minutes,
l'agent revient seul à son réglage local (une faute de frappe ne coupe
jamais une machine) et l'écrit dans son journal.

Valeurs :

| Valeur | Effet |
|---|---|
| `http://hôte:port` | proxy HTTP (tunnel `CONNECT` : le HTTPS reste de bout en bout) |
| `https://hôte:port`, `socks5://hôte:port` | proxy en HTTPS, ou SOCKS5 |
| `direct` | jamais de proxy, même si `HTTPS_PROXY` est défini |
| vide | variables `HTTPS_PROXY` / `NO_PROXY` du service (défaut) |

Un proxy **avec mot de passe** (`http://compte:mot-de-passe@hôte:port`) se
règle seulement dans `agent.conf` (Linux : `--proxy`, droits 0640 ;
Windows : `-Proxy` ou `PROXY=`) : jamais dans l'interface (il serait gardé
en clair en base et envoyé à chaque machine). Les proxys NTLM / Kerberos ne
sont pas pris en charge : demander une exception sans authentification pour
l'adresse du serveur.

Sous Windows, le service ne voit ni le proxy de l'utilisateur ni celui de
WinHTTP (`netsh winhttp`) : c'est ce réglage qui compte.

<a id="changer-adresse"></a>
## Changer l'adresse du serveur

L'adresse du serveur est dans le fichier local de chaque machine
(`MIRADOR_SERVEUR`) : le serveur ne peut pas la changer à distance (voulu).
Le token reste en place : aucun réenrôlement.

1. Rendre la nouvelle adresse joignable **en plus** de l'ancienne (DNS,
   proxy) ; dans mirador, Réglages › Interface : adresse de l'interface et
   adresse d'ingestion.
2. Basculer les machines :
   - Linux : `sed -i 's|^MIRADOR_SERVEUR=.*|MIRADOR_SERVEUR=https://nouvelle.adresse|' /etc/mirador-agent/agent.conf`
     puis `systemctl restart mirador-agent` (collecteur :
     `/etc/mirador-collector/collector.conf`, `mirador-collector`) ;
   - Windows : ligne `MIRADOR_SERVEUR=` de
     `C:\ProgramData\mirador-agent\agent.conf` (UTF-8 sans BOM), puis
     `Restart-Service mirador-agent` ;
   - en masse : playbook
     [`mirador-changer-serveur.yml`](../deploy/ansible/mirador-changer-serveur.yml)
     (Linux et Windows, agents et collecteurs ; Ansible ou Semaphore). Il
     vérifie depuis chaque machine que la nouvelle adresse répond avant d'y
     toucher, ne change que la ligne `MIRADOR_SERVEUR`, garde une copie
     sous Linux et redémarre le service. Variables : `mirador_serveur`
     (obligatoire), `mirador_ancien_serveur` (conseillé), `mirador_hotes`,
     `mirador_lot`. Essayer d'abord en mode vérification (`--check`).
3. Vérifier dans Machines que toutes sont vues depuis moins d'une minute
   et que la colonne **Adresse utilisée** montre la nouvelle adresse, puis
   retirer l'ancienne. Une machine qui appelle encore une autre adresse que
   l'adresse d'ingestion réglée porte la pastille « autre adresse » et est
   listée dans un bandeau en haut de la page (à ignorer si ce nom est voulu,
   par exemple une adresse interne au réseau local).

Interface sous un autre nom : les passkeys (liées au nom), les appareils de
confiance et les notifications Web Push sont à refaire.

<a id="problemes-courants"></a>
## Problèmes courants

**Une machine n'envoie plus ?** Lancer le diagnostic sur la machine :

```sh
sudo /var/lib/mirador-agent/bin/current -diagnostic     # Linux
sudo /usr/local/sbin/mirador-agent -diagnostic          # FreeBSD
sudo /var/lib/mirador-collector/bin/current -diagnostic # collecteur
```

```powershell
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf
```

Il teste, dans l'ordre, l'adresse, le proxy, le DNS, le port, le
certificat, la réponse du serveur au token, l'heure de la machine et les
lots en attente sur le disque, puis dit où ça bloque et quoi faire. Une
seule requête au serveur, qui ne change rien ; le token n'est pas affiché.

| Symptôme | Cause probable |
|---|---|
| « jeton d'enrôlement invalide, déjà utilisé ou expiré » | jeton consommé ou expiré : en créer un autre |
| « nom déjà utilisé par une autre machine » | choisir un autre nom (`--nom`, `NOM=`) |
| La machine n'apparaît pas dans *À approuver* | le serveur est-il joignable en HTTPS depuis la machine ? `journalctl -u mirador-agent` (Linux), `C:\ProgramData\mirador-agent\donnees\agent.log` (Windows) |
| `x509: certificate signed by unknown authority` | autorité interne : option `--ca` |
| PowerShell : téléchargement impossible (Windows Server 2016/2019, Windows 10) | serveur en TLS 1.3 seul : cocher Sécurité › Accès › Accepter TLS 1.2 (ou `MIRADOR_TLS_12=oui` dans `server.conf`), ou le MSI |
