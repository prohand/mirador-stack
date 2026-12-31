# Sauvegarde et restauration de mirador-server

Mirador se sauvegarde tout seul chaque nuit. Cette page explique ce que contient une archive, comment l'envoyer sur
une autre machine, et comment repartir de zéro avec elle. Presque tout se règle dans « Réglages › Sauvegarde de
mirador » ; les commandes servent surtout le jour où l'interface n'est plus là.

Dans les exemples, `MS` remplace `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`. Les
autres commandes du serveur sont dans [administration-serveur.md](administration-serveur.md).

## Ce qui est sauvegardé

| Contenu | Quand | Taille |
|---|---|---|
| La configuration : base SQLite (machines, jetons hachés, réglages, audit…), programmes de l'agent publiés à la main, et fichier de démarrage pour mémoire | Toujours | Quelques Mo |
| Les métriques, dans un instantané cohérent | Avec l'option `metriques` | Environ 1 à 1,5 Go pour 7 jours |
| Les logs | Avec l'option `logs` | Environ 1 Go pour 30 jours |

Certaines données ne sont **pas dans l'archive**, parce qu'elles prennent de la place et ne servent qu'un temps. Leurs
réglages (listes, clés, serveurs) sont dans la base, et donc bien sauvegardés.

| Contenu | Fichier | Après une restauration |
|---|---|---|
| Flux bloqués par les pare-feu, connexions SSH ratées | `flux.db`, `flux-sortants.db` | L'historique repart de zéro |
| Alertes et bannissements CrowdSec | `crowdsec.db` | Mirador relit ce que CrowdSec a encore |
| Trace des mails, rapports DMARC | `mail-*.db` | L'historique repart de zéro |
| Programmes de l'agent venus de GitHub | `versions/` | Un clic sur « Reprendre sur GitHub » les remet, voir [Restaurer](#restaurer) |

L'archive est **chiffrée** avec la clé des secrets du serveur (`/run/secrets/mirador_cle`). Cette clé n'est jamais
dans l'archive.

> **Gardez une copie de la clé des secrets hors du VPS**, dans un gestionnaire de mots de passe ou sur une clé USB. Sans
> elle, aucune archive ne peut être restaurée, et les secrets de la base (SFTP, S3, canaux de notification) sont
> illisibles.

<a id="relecture-chaque-semaine"></a>
## Relecture de l'archive locale

Une fois par semaine, juste après une sauvegarde, Mirador relit en entier la dernière archive **locale** pour
s'assurer qu'elle est utilisable. Il la déchiffre, vérifie l'empreinte de chaque fichier et contrôle la base.

Le résultat s'affiche dans « Réglages › Sauvegarde de mirador », bloc « État ». Si l'archive est abîmée, vous recevez
l'alerte critique « Sauvegarde de mirador illisible ». L'archive suivante est alors relue dès qu'elle est faite, et
l'alerte se ferme si elle est bonne.

<a id="relecture-des-copies-distantes"></a>
## Relecture des copies distantes

Une fois par mois et pour chaque destination (SFTP, S3), Mirador télécharge la dernière copie juste après une
sauvegarde et la contrôle comme l'archive locale. Rien ne reste sur le serveur, sauf la base pendant le contrôle. Une
relecture dure au plus une heure par destination. Comptez donc un téléchargement complet de l'archive par mois et par
destination : certains hébergeurs S3 le facturent.

Si la copie est abîmée, absente ou d'une autre taille, vous recevez l'alerte critique « Copie distante de mirador
illisible ». La copie suivante est relue aussitôt, et l'alerte se ferme si elle est bonne.

Deux cas empêchent la relecture sans déclencher d'alerte :

- **La clé S3 ne peut qu'écrire.** C'est le réglage le plus sûr, et la page signale que la copie n'est pas relue. Pour
  en contrôler une de temps en temps, téléchargez-la avec une autre clé, puis lancez `verifier-sauvegarde`.
- **Le réseau est coupé.** Mirador réessaie le lendemain, trois fois de suite, puis attend le mois suivant.

## Réglages

Sans rien changer, vous avez une sauvegarde de la configuration chaque nuit à 02:43 (UTC), et les 14 dernières
archives restent dans le volume, dans `/var/lib/mirador/archives`. Une heure choisie dans l'interface suit le fuseau
de l'interface : la sauvegarde part à la même heure été comme hiver. Ce fuseau est noté dans le champ `fuseau`.

Vous pouvez tout régler en ligne de commande. Donnez les secrets en clair, ils sont chiffrés à l'enregistrement.
Écrivez `"***"` pour garder un secret déjà enregistré.

```bash
docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf sauvegarde-reglages - <<'EOF'
{
  "actif": true,
  "heure": "02:43",
  "conserver": 14,
  "metriques": false,
  "logs": false,
  "sftp": {
    "hote": "sauvegardes.example.org:22",
    "utilisateur": "mirador",
    "dossier": "/srv/sauvegardes/mirador",
    "empreinte_hote": "SHA256:…",
    "cle_ssh": "-----BEGIN OPENSSH PRIVATE KEY-----\n…\n-----END OPENSSH PRIVATE KEY-----\n"
  }
}
EOF
```

### Copie par SFTP

- `empreinte_hote` est **obligatoire**. Pour l'obtenir, lancez sur le serveur SFTP
  `ssh-keygen -lf /etc/ssh/ssh_host_ecdsa_key.pub`. Si l'empreinte ne correspond pas, Mirador refuse la connexion :
  c'est ce qui le protège d'un faux serveur.
- Pour `cle_ssh`, créez une clé réservée à cet usage, sans phrase de passe
  (`ssh-keygen -t ecdsa -b 384 -N "" -f mirador-sauvegarde`), et ne l'autorisez que sur le compte de sauvegarde.
- Le nombre d'archives gardées (`conserver`) vaut aussi pour le serveur SFTP.

Après l'envoi, Mirador compare la taille du fichier avec celle de l'archive locale avant de lui donner son nom
définitif. Si elles diffèrent, l'envoi est compté en échec et le fichier provisoire est supprimé.

### Copie sur S3

Scaleway, OVH, AWS et les autres se règlent de la même façon, à la place de `sftp` ou en plus :

```json
"s3": {
  "adresse": "https://s3.fr-par.scw.cloud",
  "region": "fr-par",
  "seau": "mes-sauvegardes",
  "prefixe": "mirador/",
  "cle_acces": "SCW…",
  "secret": "…",
  "style_hote": false
}
```

Mirador **ne supprime rien** sur S3. Donnez-lui une clé qui peut seulement **écrire** : même si le serveur est
compromis, vos sauvegardes ne pourront pas être détruites. Pour limiter leur nombre, réglez une **règle de cycle de
vie** sur le compartiment, par exemple une expiration après 30 jours.

Un envoi S3 est limité à 5 Gio. Si votre archive dépasse cette taille, avec les métriques et les logs sur une longue
période, utilisez SFTP.

### Suivre les sauvegardes

Cette commande montre les réglages (secrets masqués), l'historique et les archives :

```bash
MS sauvegardes
```

Si une copie distante échoue, toute la sauvegarde est notée en échec, mais l'archive locale est gardée. L'historique
donne l'erreur, et une alerte vous prévient. Une autre alerte part quand la dernière sauvegarde réussie est trop
ancienne.

### Place sur le disque

Avant de commencer, Mirador vérifie la place libre. Il faut au moins 1,2 fois la taille de la dernière archive, plus
10 % du disque. Sinon la sauvegarde est refusée avec le message « place insuffisante… », et l'alerte de sauvegarde en
échec vous prévient.

Les plus vieilles archives sont supprimées avant l'écriture de la nouvelle, sans jamais toucher à la dernière. Le
disque ne contient donc jamais plus de `conserver` archives, même pendant une sauvegarde.

Avant de faire évoluer sa base lors d'une mise à jour, le serveur en garde aussi une copie dans
`/var/lib/mirador/sauvegardes`. Seules les 3 copies les plus récentes restent.

## Sauvegarder maintenant

Lancez une sauvegarde à la main avant une intervention, par exemple. La seconde commande ajoute les métriques et les
logs.

```bash
MS sauvegarder
MS sauvegarder -metriques -logs
```

C'est le serveur en marche qui fait la copie, sans s'arrêter. Même avec les métriques et les logs, cela prend quelques
secondes.

Pour sortir une archive du volume, copiez-la sur le VPS. Elle reste chiffrée.

```bash
docker cp mirador-server:/var/lib/mirador/archives/mirador-20261110-024300.sauvegarde .
```

<a id="vérifier-une-archive-sans-rien-restaurer"></a>
## Vérifier une archive

Cette commande déchiffre toute l'archive et contrôle chaque empreinte, puis supprime sa copie de travail. Elle ne
restaure rien.

```bash
docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf verifier-sauvegarde - < mirador-20261110-024300.sauvegarde
```

## Restaurer

Une restauration se fait **toujours dans un volume vide**. Elle ne peut donc jamais remplacer des données existantes.

Sur une machine neuve, ou après la perte du VPS :

1. Remettez `docker-compose.yml`, `config/server.conf` et **la même clé des secrets**, c'est-à-dire le fichier du
   secret `mirador_cle`.
2. Copiez l'archive sur la machine.
3. Restaurez **avant** le premier démarrage, tant que le volume est vide. Avec `-T`, l'archive passe par l'entrée
   standard : vous n'avez ni dossier à monter, ni droits à régler.

   ```bash
   docker compose run --rm -T mirador-server restaurer - < mirador-20261110-024300.sauvegarde
   ```

4. Démarrez :

   ```bash
   docker compose up -d
   ```

Si vous restez sur la même machine parce que ses données sont abîmées, arrêtez le serveur avec `docker compose down`.
Changez ensuite le nom du volume dans `docker-compose.yml`, par exemple `mirador-donnees-2`, puis reprenez aux étapes
3 et 4. L'ancien volume reste là tant que vous ne le supprimez pas.

Une archive faite par une version plus récente du serveur est refusée : mettez d'abord le serveur à jour.

Une fois le serveur reparti :

- Les agents continuent avec leur jeton, vous n'avez rien à refaire sur les machines.
- Dans « Mises à jour des agents », une version marquée « programme absent » venait de GitHub et n'était pas dans
  l'archive. Cliquez sur « Reprendre sur GitHub » : Mirador la télécharge de nouveau et vérifie sa signature. Les
  agents déjà installés n'en ont pas besoin pour fonctionner.
- Le fichier de démarrage d'origine est dans `/var/lib/mirador/restauration/server.conf`, si vous voulez comparer.

<a id="ce-que-la-ci-vérifie-à-chaque-envoi"></a>
## Le test automatique

À chaque modification du code de Mirador, le test `TestSauvegardeRestauration` rejoue une restauration complète. Il
sauvegarde un serveur en marche avec la commande, l'arrête, vérifie l'archive, la restaure dans une instance vide et
redémarre. Le jeton d'une machine doit encore marcher, et la configuration, les métriques et les logs doivent être là.
Il vérifie aussi qu'une autre clé ou un dossier non vide sont refusés.
