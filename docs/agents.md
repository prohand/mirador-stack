# Installer les agents

`mirador-agent` est le petit programme qui envoie à Mirador les mesures et les journaux d'une machine, en HTTPS.
Il **n'ouvre aucun port** et **n'exécute aucun ordre** reçu du serveur. English: [en/agents.md](en/agents.md).

<a id="le-principe"></a>
## Ajouter une machine

Mirador prépare la commande d'installation, vous la collez sur la machine, puis vous donnez votre accord.

1. Dans Mirador, ouvrez *Machines › Ajouter une machine* et gardez « Machine Linux, Windows ou FreeBSD ». Le nom, le
   site, le type et le groupe sont facultatifs. Cliquez sur « Créer la commande d'installation » : la commande
   s'affiche avec un **jeton d'enrôlement**.
2. Collez cette commande sur la machine, en root sous Linux et FreeBSD, en administrateur sous Windows.
3. La machine apparaît dans *Machines › À approuver*. Approuvez-la : elle reçoit alors son propre jeton et commence à
   envoyer ses données.

Le jeton d'enrôlement ne sert qu'une fois et expire au bout d'une heure, de 24 heures ou de 7 jours, selon votre choix.
Il n'est affiché qu'une seule fois. Si vous avez beaucoup de machines, lisez plutôt
[Installation en masse](#installation-en-masse).

La commande contient déjà la bonne adresse du serveur. Si vous devez l'écrire vous-même :

- Après une installation par le [démarrage rapide](demarrage-rapide.md), c'est votre nom **avec le port 9440**, par
  exemple `https://mirador.example.org:9440`.
- Derrière un [proxy inverse](proxy-inverse.md), c'est le nom réservé aux agents, sans port, par exemple
  `https://agents.mirador.example.org`.

Le jeton de la machine est **renouvelé tout seul tous les 90 jours**. L'agent reçoit le nouveau, l'enregistre et
redémarre ; l'ancien reste valable 24 heures après le premier envoi avec le nouveau. Vous n'avez rien à faire, et le
journal d'audit en garde la trace (« Jeton de … renouvelé automatiquement »). Un jeton que vous avez donné vous-même à
Telegraf ou à un script n'est jamais changé.

## Linux

L'agent s'installe sur toute distribution **avec systemd** : Debian, Ubuntu, RHEL, Rocky, Alma, Fedora, openSUSE,
Arch… Il existe pour les processeurs amd64, arm64 et **armv7** (Raspberry Pi avec un système 32 bits).

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install -o mirador-agent-install.sh
MIRADOR_JETON=mirador_enrol_… bash mirador-agent-install.sh --serveur https://mirador.example.org:9440
```

Voici les options les plus utiles. La liste complète est au début du script.

| Option | Effet |
|---|---|
| `--nom NOM` | Donne un nom à la machine. Par défaut, c'est le nom d'hôte court ; un nom trop banal comme `localhost` est refusé. |
| `--site S`, `--env T` | Propose un site et un type. Le choix final se fait dans l'interface, à l'approbation. |
| `--sans-logs`, `--sans-metriques` | N'envoie que les métriques, ou que les journaux. |
| `--auto-update` | Installe toute seule les mises à jour signées. |
| `--avec-logs`, `--avec-metriques`, `--sans-auto-update` | Fait l'inverse des options ci-dessus. Sans elles, relancer le script garde les choix déjà en place. |
| `--docker`, `--pare-feu`, `--smart` `oui\|non\|auto` | Impose ou refuse une collecte. Par défaut, le script détecte ce qui est présent. Votre choix est gardé quand vous relancez le script ; `auto` revient à la détection. |
| `--ca FICHIER` | Accepte le certificat d'une autorité interne (PEM), si celui du serveur vient d'une PKI d'entreprise. Le fichier est copié dans `/etc/mirador-agent/ca.pem`. |
| `--proxy URL` | Passe par un proxy HTTP(S) pour sortir (`http://hôte:port`, `https://`, `socks5://`, ou `direct`). Voir [Proxy sortant](#proxy). |
| `--langue fr\|en` | Choisit la langue des messages. Par défaut, c'est celle du système. |
| `--direct` | Envoie directement à VictoriaMetrics et VictoriaLogs derrière un proxy, sans mirador-server. C'est un ancien mode. |
| `--desinstaller` | Désinstalle l'agent. Il reste ensuite à supprimer la machine dans l'interface. |

Le script crée un utilisateur système `mirador-agent` sans droits root, pose le binaire dans
`/var/lib/mirador-agent/bin` et la configuration dans `/etc/mirador-agent`, puis démarre un service systemd durci. Un
petit assistant root tourne à part toutes les 15 minutes, pour les mesures que seul root peut lire.

Vous pouvez relancer le script sans crainte, et c'est vrai aussi de ceux de Windows, de FreeBSD et du collecteur. Il
garde les réglages que vous avez ajoutés à la main dans `agent.conf` (`MIRADOR_CHECKS=non`,
`MIRADOR_MASQUAGE_PLANCHER`…) et les cite à l'écran. Si la version installée ne connaît pas un réglage, le script le
retire et vous le dit, car l'agent refuserait de démarrer.

### Mises à jour en attente

L'agent compte les paquets à mettre à jour avec l'outil de la machine : `apt` (Debian, Ubuntu), `dnf` (RHEL, Rocky,
Alma, Fedora) ou `zypper` (openSUSE). Il le lance toutes les 6 heures, **sans être root**, sur le cache local. Le
système tient ce cache à jour lui-même avec ses tâches `apt`, `dnf-makecache` ou `zypper` : vous n'avez rien à régler.

`dnf` 5 et `zypper` prennent environ 150 Mo pendant quelques secondes. Sur ces machines, la limite de mémoire du
service passe donc de 150 à 300 Mo.

### Charge (load) dans un LXC ou un conteneur

Un conteneur voit en général la charge de **son hôte**, pas la sienne. L'agent le reconnaît et ne l'envoie pas, ce qui
évite de fausses alertes ; la machine n'a alors pas de courbe de charge. L'hôte continue d'envoyer la sienne, et les
mesures de CPU et de mémoire du conteneur ne changent pas.

Pour avoir la charge propre à chaque LXC, lancez `lxcfs` avec l'option `-l` sur le Proxmox. L'agent l'envoie alors sans
autre réglage.

### SELinux

Quand SELinux est en mode « enforcing » (RHEL, Rocky, Alma, Fedora), systemd refuse de lancer un programme rangé dans un
dossier sans la bonne étiquette. Le script pose donc l'étiquette `bin_t` sur les dossiers des binaires. Elle est retirée
à la désinstallation.

## FreeBSD

L'agent tourne sous FreeBSD 14 et 15, en amd64 et arm64. Copiez la commande FreeBSD affichée par l'interface dans un
shell root (sh ou csh). L'agent devient un service rc.d, sous un compte sans droits. Il ne se met pas à jour tout seul.
Tout est expliqué dans [freebsd.md](freebsd.md).

## Windows

L'agent tourne sous Windows Server 2016 à 2025, Windows 10 et 11, en 64 bits. Tout est expliqué dans
[windows.md](windows.md).

Pour **une seule machine**, copiez la commande Windows affichée par l'interface dans PowerShell, ouvert en
administrateur. Pour **beaucoup de machines**, utilisez le paquet MSI avec une GPO, Intune ou `msiexec`, comme décrit
ci-dessous.

## Installation en masse

### Jeton de déploiement

Un jeton de déploiement sert à plusieurs machines : vous n'avez qu'une commande à diffuser.

Dans *Machines › Ajouter une machine*, dépliez les options et mettez « Machines » à plus de 1 (10 000 au maximum). Le
jeton peut durer jusqu'à **30 jours**. Laissez le nom vide : chaque machine garde son nom d'hôte. Chacune reste **à
approuver**, et un bouton « Approuver les N », au-dessus des machines en attente, les accepte toutes d'un coup.

Vous pouvez aussi créer le jeton en ligne de commande, sur le serveur :

```sh
mirador-server jeton -machines 200 -duree 720h -site siege -groupe postes
```

### Windows : paquet MSI

Téléchargez le MSI depuis *Machines › Ajouter une machine* (bouton « Télécharger le MSI (amd64) », affiché avec la
commande) ou depuis la page des versions (`mirador-agent-VERSION-windows-amd64.msi`).

**Avec Intune ou msiexec**, l'installation est silencieuse :

```bat
msiexec /i mirador-agent-windows-amd64.msi /qn SERVEUR=https://mirador.example.org:9440 JETON=mirador_enrol_…
```

Les propriétés possibles sont `SERVEUR`, `JETON`, `NOM`, `SITE`, `ENV`, `CA` (un fichier PEM), `PROXY` (le proxy
sortant), `SANSLOGS=1` et `SANSMETRIQUES=1`. Pour ces deux dernières, la valeur `0` fait l'inverse ; si vous ne les
donnez pas, une réinstallation garde le choix en place. Ni le jeton ni le proxy ne sont écrits dans le journal de
msiexec.

**Avec une GPO** (installation de logiciel), on ne peut pas passer de propriétés. Posez à côté du MSI, sur le même
partage, un fichier `mirador-deploiement.conf`. L'interface vous donne son contenu :

```ini
MIRADOR_SERVEUR=https://mirador.example.org:9440
MIRADOR_JETON=mirador_enrol_…
```

Ce fichier accepte les clés `MIRADOR_SERVEUR`, `MIRADOR_JETON`, `MIRADOR_NOM`, `MIRADOR_SITE`, `MIRADOR_ENV`,
`MIRADOR_CA` (le nom d'un fichier PEM posé à côté), `MIRADOR_PROXY`, `MIRADOR_JOURNAL=non` et
`MIRADOR_METRIQUES=non`. Enlever une ligne `=non` ne change rien au choix en place : écrivez `=oui` pour revenir en
arrière.

**Pour mettre à jour**, déployez le MSI de la nouvelle version, sans propriété. La configuration est gardée.

**Pour désinstaller**, passez par Windows (produit « mirador-agent »). La configuration reste dans
`C:\ProgramData\mirador-agent`.

Quelques points à connaître :

- Le MSI n'est pas signé (Authenticode). Comparez son empreinte avec le fichier `SHA256SUMS` de la version.
- Une **réparation** du MSI ne change jamais la configuration, même avec `SERVEUR=…`. Pour changer d'adresse, voir
  [Changer l'adresse du serveur](#changer-adresse).
- Si un simple utilisateur (et non un administrateur) a créé d'avance le dossier `C:\ProgramData\mirador-agent`, ce
  dossier est mis de côté sous le nom `mirador-agent.suspect-…` et l'agent part d'un dossier neuf.

**Si le jeton a fuité**, révoquez-le. Cela arrive facilement : tous les ordinateurs du domaine peuvent lire le partage de
la GPO, et l'audit Windows ou l'EDR garde parfois la ligne de commande de `msiexec`. Allez dans
*Machines › Ajouter une machine › Jetons en cours* et cliquez sur « Révoquer ». Sur le serveur, `mirador-server jetons`
affiche les numéros, puis `revoquer-jeton NUMÉRO` révoque le bon. Les machines déjà en attente restent à approuver ou à
refuser.

### Linux : Ansible, Salt, scripts

Le même jeton de déploiement sert pour toutes les machines. Avec Ansible, une seule tâche suffit :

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

Le serveur limite les demandes d'enrôlement par adresse : 20 d'affilée, puis une par seconde. Une machine refusée réessaie
toute seule, au bout de 30 secondes à 5 minutes. Aucune n'est perdue, elles arrivent seulement plus étalées.

## Autorité de certification interne

Si le certificat du serveur est signé par une autorité de votre entreprise, et non par une autorité publique comme Let's
Encrypt, l'agent ne le reconnaît pas. Donnez-lui le certificat de cette autorité (PEM) : `--ca` sous Linux, `-Ca` avec
PowerShell, `CA=` avec le MSI. Elle **s'ajoute** à celles que le système connaît déjà. Seul un certificat d'autorité est
accepté.

<a id="proxy"></a>
## Proxy sortant

Ce réglage concerne les machines qui ne sortent vers Internet qu'à travers un proxy d'entreprise.

**À l'installation**, remplissez « Proxy HTTP(S) » dans les options de *Machines › Ajouter une machine*. Le proxy est
ajouté aux commandes affichées, téléchargement compris : `--proxy` sous Linux et pour le collecteur, `-Proxy` avec
PowerShell, `PROXY=` avec le MSI, `MIRADOR_PROXY=` dans le fichier de la GPO. Il est ensuite gardé dans `agent.conf`
(`MIRADOR_PROXY`).

**Plus tard**, changez-le dans *Machines › Configuration des agents*, « Envoi au serveur », champ « Proxy HTTP(S) vers ce
serveur », pour toutes les machines, un groupe ou une seule machine. Une faute de frappe ne coupe jamais une machine : si le serveur reste
injoignable par ce proxy pendant 5 minutes, l'agent revient à son réglage local et l'écrit dans son journal.

| Valeur | Effet |
|---|---|
| `http://hôte:port` | Passe par un proxy HTTP, dans un tunnel `CONNECT` : le HTTPS reste chiffré de bout en bout. |
| `https://hôte:port`, `socks5://hôte:port` | Passe par un proxy en HTTPS, ou par un proxy SOCKS5. |
| `direct` | N'utilise jamais de proxy, même si `HTTPS_PROXY` est défini. |
| Vide | Suit les variables `HTTPS_PROXY` et `NO_PROXY` du service. C'est le choix par défaut. |

Un proxy **avec mot de passe** (`http://compte:mot-de-passe@hôte:port`) se règle seulement dans `agent.conf` : avec
`--proxy` sous Linux (le fichier a les droits 0640), avec `-Proxy` ou `PROXY=` sous Windows. Ne le mettez pas dans
l'interface : il serait gardé en clair dans la base et envoyé à chaque machine.

Les proxys NTLM et Kerberos ne sont pas pris en charge. Demandez pour l'adresse du serveur une exception sans
authentification.

Sous Windows, le service ne voit ni le proxy de l'utilisateur ni celui de WinHTTP (`netsh winhttp`). Il ne tient compte
que de ce réglage.

<a id="changer-adresse"></a>
## Changer l'adresse du serveur

Chaque machine garde l'adresse du serveur dans un fichier local (`MIRADOR_SERVEUR`). Le serveur ne peut pas la changer à
distance, et c'est voulu : il faut passer sur les machines. Leur jeton reste en place, vous n'avez donc pas à les enrôler de
nouveau.

1. Rendez la nouvelle adresse joignable **en plus** de l'ancienne (DNS, proxy). Dans Mirador, ouvrez
   *Réglages › Interface* et changez l'adresse de l'interface et l'adresse d'ingestion.
2. Basculez les machines :
   - Sous Linux, lancez
     `sed -i 's|^MIRADOR_SERVEUR=.*|MIRADOR_SERVEUR=https://nouvelle.adresse|' /etc/mirador-agent/agent.conf`,
     puis `systemctl restart mirador-agent`. Pour un collecteur, le fichier est
     `/etc/mirador-collector/collector.conf` et le service `mirador-collector`.
   - Sous Windows, changez la ligne `MIRADOR_SERVEUR=` de `C:\ProgramData\mirador-agent\agent.conf` (en UTF-8 sans
     BOM), puis lancez `Restart-Service mirador-agent`.
   - Pour tout un parc, utilisez le playbook
     [`mirador-changer-serveur.yml`](../deploy/ansible/mirador-changer-serveur.yml), décrit ci-dessous.
3. Dans la page Machines, vérifiez que toutes ont été vues depuis moins d'une minute et que la colonne « Adresse
   utilisée » montre la nouvelle adresse. Retirez alors l'ancienne.

Le playbook marche avec Ansible ou Semaphore, sous Linux et Windows, pour les agents et les collecteurs. Il vérifie
d'abord, depuis chaque machine, que la nouvelle adresse répond. Il change ensuite la seule ligne `MIRADOR_SERVEUR`,
garde une copie du fichier sous Linux et redémarre le service. Il prend quatre variables : `mirador_serveur`
(obligatoire), `mirador_ancien_serveur` (conseillé), `mirador_hotes` et `mirador_lot`. Essayez-le d'abord en mode
vérification (`--check`).

Une machine qui appelle encore une autre adresse que l'adresse d'ingestion réglée porte la pastille « autre adresse ».
Un bandeau en haut de la page Machines en donne la liste. Ignorez-le si ce nom est voulu, par exemple une adresse interne
au réseau local.

Si l'interface change aussi de nom, il faut refaire les passkeys (elles sont liées au nom), les appareils de confiance et
les notifications Web Push.

<a id="problemes-courants"></a>
## Problèmes courants

Quand une machine n'envoie plus rien, lancez le diagnostic sur cette machine :

```sh
sudo /var/lib/mirador-agent/bin/current -diagnostic     # Linux
sudo /usr/local/sbin/mirador-agent -diagnostic          # FreeBSD
sudo /var/lib/mirador-collector/bin/current -diagnostic # collecteur
```

```powershell
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf
```

Il suit le chemin d'un envoi : l'adresse, le proxy, le DNS, le port, le certificat, la réponse du serveur au jeton,
l'heure de la machine et les lots en attente sur le disque. Il vous dit où ça bloque et quoi faire. Il n'envoie qu'une
seule requête au serveur, qui ne change rien, et n'affiche jamais le jeton.

| Symptôme | Cause probable |
|---|---|
| « jeton d'enrôlement invalide, déjà utilisé ou expiré » | Le jeton a déjà servi ou il est expiré. Créez-en un autre. |
| « nom déjà utilisé par une autre machine » | Choisissez un autre nom (`--nom`, `NOM=`). |
| La machine n'apparaît pas dans *À approuver* | La machine n'arrive sans doute pas à joindre le serveur en HTTPS. Regardez `journalctl -u mirador-agent` sous Linux, `C:\ProgramData\mirador-agent\donnees\agent.log` sous Windows. |
| `x509: certificate signed by unknown authority` | Le certificat vient d'une autorité interne. Ajoutez l'option `--ca`. |
| PowerShell n'arrive pas à télécharger (Windows Server 2016/2019, Windows 10) | Le serveur n'accepte que TLS 1.3. Cochez « Accepter TLS 1.2 (anciens Windows) » dans *Réglages › Sécurité*, bloc « Accès » (ou mettez `MIRADOR_TLS_12=oui` dans `server.conf`), ou passez par le MSI. |
