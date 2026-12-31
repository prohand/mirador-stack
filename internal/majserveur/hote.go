// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/release"
	"mirador-stack/internal/signature"
)

// Côté VPS : mirador-maj-serveur (root, lancé par systemd quand une demande
// apparaît). Déroulé de Appliquer :
//
//  1. lire la demande puis l'effacer (une demande = un essai) ;
//  2. refuser : version mal formée, pas plus récente que celle installée ;
//  3. télécharger le manifeste de l'image sur GitHub et vérifier sa
//     signature (clé publique posée sur le VPS) ;
//  4. télécharger l'image PAR SON EMPREINTE signée (docker pull image@sha256:…) ;
//  5. arrêter le serveur, copier sa base (sauvegarde), écrire la nouvelle
//     image dans le .env du compose, relancer ;
//  6. attendre que le serveur dise « je tourne en version X » (3 min) ;
//  7. sinon : retour à l'ancienne image ET à la copie de la base (la nouvelle
//     version a pu la migrer), relance, état « échec ».
//
// Coupée en route (redémarrage du VPS, service tué), la mise à jour est
// reprise au passage suivant : voir reprise.go.
//
//  8. après un succès : étiquettes de version sur la nouvelle image et la
//     précédente, ménage des autres images du serveur (rangerImages).
//
// Seules commandes lancées : docker pull / compose stop / compose up -d /
// cp / image inspect / image ls / tag / image rm, avec des arguments fixés
// ici ; la demande ne fournit que la version.

// Reglages : /etc/mirador-maj-serveur.conf (CLE=valeur).
type Reglages struct {
	DossierCompose     string        // dossier du docker-compose.yml du serveur
	Service            string        // service du compose
	Conteneur          string        // nom du conteneur (docker cp)
	Image              string        // ghcr.io/prohand/mirador-server
	Depot              string        // dépôt GitHub des Releases
	ClesPubliques      []string      // clés publiques Ed25519 (base64), comme pour les agents
	DossierDemande     string        // demande.json et serveur.json (écrits par le serveur)
	DossierEtat        string        // etat.json (écrit ici, lecture seule pour le serveur)
	DossierSauvegardes string        // copies de la base, version installée, verrou
	FichierBase        string        // base du serveur, dans le conteneur
	Delai              time.Duration // attente du démarrage de la nouvelle version
}

// ReglagesDefaut : valeurs par défaut (compose de deploy/serveur).
func ReglagesDefaut() Reglages {
	return Reglages{
		DossierCompose:     "/opt/mirador",
		Service:            "mirador-server",
		Conteneur:          "mirador-server",
		Image:              "ghcr.io/prohand/mirador-server",
		Depot:              "prohand/mirador-stack",
		DossierSauvegardes: "/var/lib/mirador-maj-serveur",
		FichierBase:        "/var/lib/mirador/mirador.db",
		Delai:              3 * time.Minute,
	}
}

var (
	formatNom   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	formatImage = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+$`)
	formatDepot = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
)

// LireReglages : fichier CLE=valeur ; clé inconnue refusée.
func LireReglages(r io.Reader) (Reglages, error) {
	g := ReglagesDefaut()
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		cle, val, ok := strings.Cut(l, "=")
		if !ok {
			return g, fmt.Errorf("ligne %d : « CLE=valeur » attendu", n)
		}
		cle, val = strings.TrimSpace(cle), strings.Trim(strings.TrimSpace(val), `"'`)
		switch cle {
		case "DOSSIER_COMPOSE":
			g.DossierCompose = val
		case "SERVICE":
			g.Service = val
		case "CONTENEUR":
			g.Conteneur = val
		case "IMAGE":
			g.Image = val
		case "DEPOT":
			g.Depot = val
		case "CLES_PUBLIQUES":
			g.ClesPubliques = nil
			for _, k := range strings.Split(val, ",") {
				if k = strings.TrimSpace(k); k != "" {
					g.ClesPubliques = append(g.ClesPubliques, k)
				}
			}
		case "DOSSIER_DEMANDE":
			g.DossierDemande = val
		case "DOSSIER_ETAT":
			g.DossierEtat = val
		case "DOSSIER_SAUVEGARDES":
			g.DossierSauvegardes = val
		case "FICHIER_BASE":
			g.FichierBase = val
		case "DELAI":
			d, err := time.ParseDuration(val)
			if err != nil || d < 30*time.Second || d > 30*time.Minute {
				return g, fmt.Errorf("ligne %d : DELAI entre 30s et 30m", n)
			}
			g.Delai = d
		default:
			return g, fmt.Errorf("ligne %d : clé inconnue %q", n, cle)
		}
	}
	if err := sc.Err(); err != nil {
		return g, err
	}
	if g.DossierDemande == "" {
		g.DossierDemande = filepath.Join(g.DossierCompose, "maj")
	}
	if g.DossierEtat == "" {
		g.DossierEtat = filepath.Join(g.DossierCompose, "maj-etat")
	}
	return g, g.Valider()
}

// Valider : chemins absolus, noms et image bien formés, au moins une clé.
func (g Reglages) Valider() error {
	var errs []error
	for nom, ch := range map[string]string{"DOSSIER_COMPOSE": g.DossierCompose, "DOSSIER_DEMANDE": g.DossierDemande,
		"DOSSIER_ETAT": g.DossierEtat, "DOSSIER_SAUVEGARDES": g.DossierSauvegardes, "FICHIER_BASE": g.FichierBase} {
		if !filepath.IsAbs(ch) || filepath.Clean(ch) != ch {
			errs = append(errs, fmt.Errorf("%s : chemin absolu attendu (%q)", nom, ch))
		}
	}
	if !formatNom.MatchString(g.Service) || !formatNom.MatchString(g.Conteneur) {
		errs = append(errs, errors.New("SERVICE / CONTENEUR invalides"))
	}
	if !formatImage.MatchString(g.Image) {
		errs = append(errs, fmt.Errorf("IMAGE invalide (%q, sans étiquette ni empreinte)", g.Image))
	}
	if !formatDepot.MatchString(g.Depot) {
		errs = append(errs, fmt.Errorf("DEPOT invalide (%q)", g.Depot))
	}
	if len(g.ClesPubliques) == 0 {
		errs = append(errs, errors.New("CLES_PUBLIQUES : au moins une clé publique (la même que pour les agents)"))
	}
	return errors.Join(errs...)
}

// DossierCache : dossier que le service ne voit pas (ProtectHome=yes et
// PrivateTmp=yes de son unité systemd) ; liens suivis. Les mêmes dossiers que
// dossier_visible, dans installer-maj-serveur.sh.
func DossierCache(chemin string) bool {
	if reel, err := filepath.EvalSymlinks(chemin); err == nil {
		chemin = reel
	}
	for _, d := range []string{"/home", "/root", "/run/user", "/tmp", "/var/tmp"} {
		if chemin == d || strings.HasPrefix(chemin, d+"/") {
			return true
		}
	}
	return false
}

// Docker lance une commande docker (arguments fixés par l'appelant) dans le
// dossier du compose ; renvoie la sortie (pour le journal).
type Docker interface {
	Lancer(ctx context.Context, args ...string) (string, error)
}

// Hote : le service du VPS.
type Hote struct {
	R           Reglages
	Docker      Docker
	Telecharger func(ctx context.Context, adresse string, max int64) ([]byte, error) // défaut : HTTPS GitHub
	Maintenant  func() time.Time
	Dormir      func(time.Duration)
	Journal     io.Writer

	etat  Etat
	suivi *enCours // mise à jour en cours, notée sur le disque (reprise.go)
}

const (
	fichierVersion = "version-installee" // dans DossierSauvegardes
	fichierEnv     = ".env"              // dans DossierCompose
	gardeCopies    = 3                   // copies de la base gardées
)

func (h *Hote) maintenant() time.Time {
	if h.Maintenant != nil {
		return h.Maintenant()
	}
	return time.Now()
}

func (h *Hote) noter(format string, a ...any) {
	t := fmt.Sprintf(format, a...)
	if h.Journal != nil {
		fmt.Fprintln(h.Journal, t)
	}
	h.etat.Etapes = append(h.etat.Etapes, Etape{Le: h.maintenant().Unix(), Texte: t})
	h.ecrireEtat()
}

func (h *Hote) ecrireEtat() {
	h.etat.Le = h.maintenant().Unix()
	if err := EcrireJSON(h.R.DossierEtat, NomEtat, h.etat, 0o644); err != nil && h.Journal != nil { // #nosec G306 -- lu par le serveur (autre utilisateur)
		fmt.Fprintln(h.Journal, "état non écrit :", err)
	}
}

func (h *Hote) finir(etat, message string) error {
	h.etat.Etat, h.etat.Message = etat, message
	h.noter("%s", message)
	h.oublierSuivi() // terminée : plus rien à reprendre
	if etat == EtatOK {
		return nil
	}
	return errors.New(message)
}

// VersionInstallee : version notée par ce service après la dernière mise à
// jour réussie, ou MIRADOR_VERSION du .env (posé à l'installation et à
// chaque mise à jour) si elle est plus récente. Jamais celle que dit le
// serveur : un serveur piraté ne doit pas pouvoir faire croire à une
// version plus récente pour obtenir un retour arrière.
// La plus récente des deux : si le fichier n'a pas pu être écrit après une
// mise à jour (disque plein), il gardait l'ancienne version et un retour
// arrière vers une version intermédiaire était accepté (revue du 17/12,
// SPEC § 232).
func (h *Hote) VersionInstallee() (string, error) {
	notee := ""
	if b, err := os.ReadFile(filepath.Join(h.R.DossierSauvegardes, fichierVersion)); err == nil { // #nosec G304 -- dossier du service (root)
		notee = strings.TrimSpace(string(b))
		if err := ValiderVersion(notee); err != nil {
			return notee, err
		}
	}
	env, err := lireEnv(filepath.Join(h.R.DossierCompose, fichierEnv))
	if err != nil {
		if notee != "" {
			return notee, nil
		}
		return "", err
	}
	v := valeurEnv(env, "MIRADOR_VERSION")
	if v == "" || ValiderVersion(v) != nil {
		if notee != "" {
			return notee, nil
		}
		if v == "" {
			return "", errors.New("version installée inconnue : MIRADOR_VERSION absent du .env du compose")
		}
		return v, ValiderVersion(v)
	}
	if notee != "" && Comparer(notee, v) >= 0 {
		return notee, nil
	}
	return v, nil
}

// EcrireInfo écrit les réglages du service et les problèmes trouvés dans
// le dossier de l'état (affichés par l'interface).
func (h *Hote) EcrireInfo(versionService string, problemes []string) error {
	i := InfoService{Version: versionService, DossierCompose: h.R.DossierCompose, Service: h.R.Service, Image: h.R.Image,
		Depot: h.R.Depot, Delai: h.R.Delai.String(), Problemes: problemes, Le: h.maintenant().Unix()}
	if h.R.Delai%time.Minute == 0 {
		i.Delai = fmt.Sprintf("%d min", h.R.Delai/time.Minute)
	}
	for _, k := range h.R.ClesPubliques {
		i.Cles = append(i.Cles, release.EmpreintePublique(k))
	}
	i.Installee, _ = h.VersionInstallee()
	if i.Problemes == nil {
		i.Problemes = []string{}
	}
	return EcrireJSON(h.R.DossierEtat, NomService, i, 0o644) // #nosec G306 -- lu par le serveur (autre utilisateur)
}

// Appliquer termine d'abord une mise à jour coupée en route (reprise.go),
// puis traite la demande en attente (aucune : rien à faire).
func (h *Hote) Appliquer(ctx context.Context) error {
	errReprise := h.reprendre(ctx)
	var d Demande
	chemin := filepath.Join(h.R.DossierDemande, NomDemande)
	err := LireJSON(chemin, &d)
	if errors.Is(err, ErrAbsent) {
		return errReprise
	}
	_ = os.Remove(chemin) // une demande = un essai (même illisible)
	debut := h.maintenant()
	h.etat = Etat{Etat: EtatEnCours, Version: d.Version, Debut: debut.Unix()}
	if err != nil {
		return h.finir(EtatRefuse, "demande refusée : "+err.Error())
	}
	h.noter("demande de la version %s par %s", d.Version, nettoyer(d.Par))
	if err := ValiderVersion(d.Version); err != nil {
		return h.finir(EtatRefuse, "demande refusée : "+err.Error())
	}
	avant, err := h.VersionInstallee()
	if err != nil {
		return h.finir(EtatRefuse, "demande refusée : "+err.Error())
	}
	h.etat.Avant = avant
	if Comparer(d.Version, avant) <= 0 {
		return h.finir(EtatRefuse, fmt.Sprintf("demande refusée : %s n'est pas plus récente que %s (installée)", d.Version, avant))
	}
	cheminEnv := filepath.Join(h.R.DossierCompose, fichierEnv)
	envAvant, err := lireEnv(cheminEnv)
	if err != nil {
		return h.finir(EtatRefuse, "lecture du .env impossible : "+err.Error())
	}
	// Notée sur le disque : reprise au passage suivant si elle est coupée.
	if err := h.suivre(enCours{Phase: phaseArret, Version: d.Version, Avant: avant, Debut: debut.Unix(),
		ImageAvant: valeurEnv(envAvant, "MIRADOR_IMAGE"), VersionAvant: valeurEnv(envAvant, "MIRADOR_VERSION")}); err != nil {
		return h.finir(EtatRefuse, "demande refusée : suivi de la mise à jour impossible à écrire : "+err.Error())
	}
	// 3. Manifeste signé de l'image.
	empreinte, err := h.empreinteSignee(ctx, d.Version)
	if err != nil {
		return h.finir(EtatRefuse, "image refusée : "+err.Error())
	}
	ref := h.R.Image + "@" + empreinte
	h.noter("signature vérifiée : %s", ref)
	// 4. Téléchargement par l'empreinte.
	if _, err := h.Docker.Lancer(ctx, "pull", ref); err != nil {
		return h.finir(EtatRefuse, "téléchargement de l'image impossible : "+err.Error())
	}
	h.noter("image téléchargée")
	// 5. Arrêt, copie de la base, nouvelle image, relance.
	if _, err := h.Docker.Lancer(ctx, "compose", "stop", h.R.Service); err != nil {
		return h.rendre(ctx, "arrêt du serveur impossible", err) // peut-être arrêté quand même
	}
	h.noter("serveur arrêté")
	// Présence effacée une fois le serveur arrêté (revue du 28/11) : un
	// serveur piraté pouvait l'écrire d'avance (« version X, démarré dans
	// le futur ») et faire passer pour réussie une version qui ne démarre
	// pas, sans retour arrière.
	if err := h.effacerPresence(); err != nil {
		return h.rendre(ctx, "présence du serveur non supprimée", err)
	}
	copie, err := h.copierBase(ctx, avant, debut)
	if err != nil {
		return h.rendre(ctx, "copie de la base impossible", err)
	}
	h.noter("base copiée : %s", copie)
	// Notée AVANT le .env : coupée entre les deux, le .env dit encore
	// l'ancienne version et rien n'est défait.
	h.suivi.Phase, h.suivi.Ref, h.suivi.Copie = phaseNouvelle, ref, filepath.Base(copie)
	if err := h.suivre(*h.suivi); err != nil {
		return h.rendre(ctx, "suivi de la mise à jour non écrit", err)
	}
	envApres := avecValeur(avecValeur(envAvant, "MIRADOR_IMAGE", ref), "MIRADOR_VERSION", d.Version)
	if err := ecrireEnv(cheminEnv, envApres); err != nil {
		return h.rendre(ctx, "écriture du .env impossible", err)
	}
	return h.demarrerNouvelle(ctx)
}

// rendre : rien n'a changé, le serveur est relancé tel quel. Avec son propre
// délai : le délai global a pu expirer pendant l'arrêt ou la copie. Avant, le
// serveur restait alors éteint, et l'état disait « relancé » (SPEC § 468).
func (h *Hote) rendre(ctx context.Context, message string, cause error) error {
	ctx, fin := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer fin()
	if _, err := h.Docker.Lancer(ctx, "compose", "up", "-d", h.R.Service); err != nil {
		h.noter("%s : %v", message, cause)
		return h.finir(EtatEchec, message+", et le serveur n'a PAS pu être relancé, intervention à la main nécessaire : "+err.Error())
	}
	return h.finir(EtatEchec, message+", serveur relancé sans changement : "+cause.Error())
}

// demarrerNouvelle : étapes 6 à 8, le .env désignant déjà la nouvelle image :
// lancer, attendre, puis ménage ou retour arrière.
func (h *Hote) demarrerNouvelle(ctx context.Context) error {
	version, avant, debut := h.suivi.Version, h.suivi.Avant, time.Unix(h.suivi.Debut, 0)
	if _, err := h.Docker.Lancer(ctx, "compose", "up", "-d", h.R.Service); err == nil && h.attendre(ctx, version, debut) {
		return h.reussir(ctx)
	}
	h.noter("la version %s n'a pas démarré en %s : retour à %s", version, h.R.Delai, avant)
	return h.revenir(ctx)
}

// reussir : la nouvelle version est en service.
func (h *Hote) reussir(ctx context.Context) error {
	version, avant := h.suivi.Version, h.suivi.Avant
	if err := EcrireFichier(h.R.DossierSauvegardes, fichierVersion, []byte(version+"\n"), 0o600); err != nil {
		// Le .env porte déjà la nouvelle version : VersionInstallee la
		// lit aussi, aucun retour arrière n'est possible ; on le dit.
		h.noter("version installée non notée (%v) : le .env sert de référence", err)
	}
	h.ranger()
	h.rangerImages(ctx, h.suivi.Ref, version, h.suivi.ImageAvant, avant)
	return h.finir(EtatOK, fmt.Sprintf("version %s en service (avant : %s)", version, avant))
}

// revenir : retour arrière (base, puis .env, puis ancienne version).
func (h *Hote) revenir(ctx context.Context) error {
	// 7. Retour arrière, avec son propre délai : le délai global a pu
	// expirer pendant l'attente de la nouvelle version, et toutes les
	// commandes du retour échouaient alors aussitôt (revue du 27/11).
	ctx, finRetour := context.WithTimeout(context.WithoutCancel(ctx), h.R.Delai+15*time.Minute)
	defer finRetour()
	h.suivi.Phase = phaseRetour
	if err := h.suivre(*h.suivi); err != nil {
		h.noter("suivi de la mise à jour non écrit : %v", err)
	}
	copie := filepath.Join(h.R.DossierSauvegardes, h.suivi.Copie)
	_, _ = h.Docker.Lancer(ctx, "compose", "stop", h.R.Service)
	if err := h.effacerPresence(); err != nil {
		h.noter("présence du serveur non supprimée : %v", err)
	}
	err := h.remettreBase(ctx, copie)
	h.suivi.SansBase = err != nil
	if err != nil {
		h.noter("base NON remise (%v) : la remettre à la main depuis %s", err, copie)
		_ = h.suivre(*h.suivi) // dit aussi après une reprise
	} else {
		h.noter("base d'avant remise")
	}
	cheminEnv := filepath.Join(h.R.DossierCompose, fichierEnv)
	env, err := lireEnv(cheminEnv)
	if err == nil {
		env = remettreValeur(remettreValeur(env, "MIRADOR_IMAGE", h.suivi.ImageAvant), "MIRADOR_VERSION", h.suivi.VersionAvant)
		err = ecrireEnv(cheminEnv, env)
	}
	if err != nil {
		return h.finir(EtatEchec, "ÉCHEC et .env d'avant non remis ("+err.Error()+") : intervention à la main nécessaire")
	}
	return h.relancerAncienne(ctx)
}

// relancerAncienne : fin du retour arrière (base et .env d'avant remis).
func (h *Hote) relancerAncienne(ctx context.Context) error {
	version, avant := h.suivi.Version, h.suivi.Avant
	if _, err := h.Docker.Lancer(ctx, "compose", "up", "-d", h.R.Service); err != nil || !h.attendre(ctx, avant, time.Unix(h.suivi.Debut, 0)) {
		return h.finir(EtatEchec, fmt.Sprintf("la version %s n'a pas démarré ; l'ancienne (%s) non plus : intervention à la main nécessaire", version, avant))
	}
	if h.suivi.SansBase {
		return h.finir(EtatEchec, fmt.Sprintf("la version %s n'a pas démarré : retour à %s fait, mais base d'avant NON remise : la remettre à la main depuis %s",
			version, avant, filepath.Join(h.R.DossierSauvegardes, h.suivi.Copie)))
	}
	h.ranger() // l'ancienne tourne : seules les trois dernières copies de la base restent
	return h.finir(EtatEchec, fmt.Sprintf("la version %s n'a pas démarré : retour à %s fait (base remise)", version, avant))
}

// nettoyer : nom affiché (vient du serveur) : une ligne, 64 caractères.
func nettoyer(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 64 {
		s = string(r[:64])
	}
	if s == "" {
		return "?"
	}
	return s
}

func (h *Hote) empreinteSignee(ctx context.Context, version string) (string, error) {
	tel := h.Telecharger
	if tel == nil {
		tel = TelechargerGitHub
	}
	adresse := "https://github.com/" + h.R.Depot + "/releases/download/v" + version + "/mirador-server-image-" + version + ".manifeste.json"
	brut, err := tel(ctx, adresse, 8<<10)
	if err != nil {
		return "", fmt.Errorf("manifeste introuvable (%v)", err)
	}
	var m protocole.Manifeste
	dec := json.NewDecoder(strings.NewReader(string(brut)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return "", errors.New("manifeste illisible")
	}
	// Nouvelles signatures (SPEC § 578) : lues seulement si la nouvelle clé est réglée.
	if slices.ContainsFunc(h.R.ClesPubliques, signature.EstDouble) {
		adresse = strings.TrimSuffix(adresse, ".manifeste.json") + signature.Suffixe
		if brut, err = tel(ctx, adresse, signature.TailleMaxFichier); err != nil {
			return "", fmt.Errorf("signatures introuvables (%v)", err)
		}
		if m.Signatures, err = signature.Lire(brut); err != nil {
			return "", err
		}
	}
	return release.VerifierImage(&m, version, h.R.ClesPubliques)
}

// copierBase : copie la base du conteneur arrêté (fichier principal exigé,
// -wal et -shm s'ils existent) dans DossierSauvegardes/avant-VERSION-DATE.
func (h *Hote) copierBase(ctx context.Context, avant string, t time.Time) (string, error) {
	dest := filepath.Join(h.R.DossierSauvegardes, "avant-"+avant+"-"+t.UTC().Format("20060102-150405"))
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return "", err
	}
	nom := filepath.Base(h.R.FichierBase)
	// -a : la copie garde le propriétaire du conteneur (utilisateur du
	// serveur), pour le lui rendre tel quel (revue du 16/12, SPEC § 230).
	if _, err := h.Docker.Lancer(ctx, "cp", "-a", h.R.Conteneur+":"+h.R.FichierBase, filepath.Join(dest, nom)); err != nil {
		// Copie partielle (disque plein) : effacée, sinon le serveur relancé
		// n'a plus de place (revue du 22/12, SPEC § 285).
		_ = os.RemoveAll(dest)
		return "", err
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if _, err := h.Docker.Lancer(ctx, "cp", "-a", h.R.Conteneur+":"+h.R.FichierBase+suf, filepath.Join(dest, nom+suf)); err != nil && !fichierAbsent(err) {
			// -wal présent mais pas copié : il manquerait les dernières écritures.
			_ = os.RemoveAll(dest)
			return "", err
		}
	}
	// docker cp recopie un lien symbolique tel quel (revue du 28/11) : un
	// conteneur piraté pourrait remplacer sa base par un lien vers un
	// fichier du VPS, que remettreBase (root) aurait suivi. Seuls des
	// fichiers ordinaires sont gardés ; sinon, copie refusée et effacée.
	for i, suf := range []string{"", "-wal", "-shm"} {
		err := fichierOrdinaire(filepath.Join(dest, nom+suf))
		if err == nil || (i > 0 && errors.Is(err, os.ErrNotExist)) {
			continue // -wal et -shm sont facultatifs
		}
		_ = os.RemoveAll(dest) // RemoveAll ne suit pas les liens
		return "", err
	}
	return dest, nil
}

// fichierAbsent : « docker cp » dit que le fichier n'existe pas dans le
// conteneur (« Could not find the file … », ou « no such file » avec podman).
func fichierAbsent(err error) bool {
	t := strings.ToLower(err.Error())
	return strings.Contains(t, "could not find the file") || strings.Contains(t, "no such file") || strings.Contains(t, "no such container:path")
}

// fichierOrdinaire : erreur si chemin n'est pas un fichier ordinaire (lien
// symbolique, dossier, tube…). Lstat : un lien n'est jamais suivi.
func fichierOrdinaire(chemin string) error {
	info, err := os.Lstat(chemin)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s : pas un fichier ordinaire (%s), refusé", filepath.Base(chemin), info.Mode().Type())
	}
	return nil
}

// effacerPresence : efface serveur.json (absent : rien à faire). Un lien
// symbolique est effacé lui-même, sa cible n'est pas touchée.
func (h *Hote) effacerPresence() error {
	err := os.Remove(filepath.Join(h.R.DossierDemande, NomPresence))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// remettreBase : remet la copie dans le conteneur arrêté. Le journal WAL est
// remis tel qu'il était (vide s'il n'existait pas) : celui de la nouvelle
// version ne doit pas s'appliquer à l'ancienne base.
func (h *Hote) remettreBase(ctx context.Context, copie string) error {
	nom := filepath.Base(h.R.FichierBase)
	for _, suf := range []string{"-wal", "-shm"} {
		f := filepath.Join(copie, nom+suf)
		if _, err := os.Lstat(f); errors.Is(err, os.ErrNotExist) {
			// O_EXCL + O_NOFOLLOW : jamais un fichier existant ni un lien.
			g, err := os.OpenFile(f, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) // #nosec G304 -- dossier de copie du service (root)
			if err != nil {
				return err
			}
			if err := g.Close(); err != nil {
				return err
			}
		}
	}
	// Contrôle avant de rendre la copie au conteneur : fichiers ordinaires.
	for _, suf := range []string{"", "-wal", "-shm"} {
		if err := fichierOrdinaire(filepath.Join(copie, nom+suf)); err != nil {
			return err
		}
	}
	// Sans -a, docker cp crée les fichiers en root dans le conteneur : le
	// serveur (non root) ne pourrait plus écrire sa base (revue du 16/12).
	// -a garde le propriétaire de la copie ; les -wal/-shm créés vides
	// ci-dessus prennent celui du fichier principal.
	if err := memeProprietaire(filepath.Join(copie, nom), filepath.Join(copie, nom+"-wal"), filepath.Join(copie, nom+"-shm")); err != nil {
		return err
	}
	for _, suf := range []string{"", "-wal", "-shm"} {
		if _, err := h.Docker.Lancer(ctx, "cp", "-a", filepath.Join(copie, nom+suf), h.R.Conteneur+":"+h.R.FichierBase+suf); err != nil {
			return err
		}
	}
	return nil
}

// memeProprietaire : donne aux fichiers le propriétaire de ref (sans suivre
// de lien : fichiers ordinaires déjà vérifiés par fichierOrdinaire).
func memeProprietaire(ref string, fichiers ...string) error {
	fi, err := os.Lstat(ref)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	for _, f := range fichiers {
		fj, err := os.Lstat(f)
		if err != nil {
			return err
		}
		if sj, ok := fj.Sys().(*syscall.Stat_t); ok && sj.Uid == st.Uid && sj.Gid == st.Gid {
			continue
		}
		if err := os.Lchown(f, int(st.Uid), int(st.Gid)); err != nil {
			return err
		}
	}
	return nil
}

// attendre : le serveur a-t-il écrit « version X, démarré après debut » ?
func (h *Hote) attendre(ctx context.Context, version string, debut time.Time) bool {
	dormir := h.Dormir
	if dormir == nil {
		dormir = time.Sleep
	}
	fin := h.maintenant().Add(h.R.Delai)
	for {
		var p Presence
		// Date de démarrage entre le début de la mise à jour et maintenant
		// (+ 1 min de décalage d'horloge) : une date future est refusée.
		if LireJSON(filepath.Join(h.R.DossierDemande, NomPresence), &p) == nil && p.Version == version &&
			p.DemarreLe >= debut.Unix() && p.DemarreLe <= h.maintenant().Add(time.Minute).Unix() {
			return true
		}
		if ctx.Err() != nil || !h.maintenant().Before(fin) {
			return false
		}
		dormir(3 * time.Second)
	}
}

// ranger : garde les gardeCopies copies de la base les plus récentes.
func (h *Hote) ranger() {
	es, err := os.ReadDir(h.R.DossierSauvegardes)
	if err != nil {
		return
	}
	var copies []string
	for _, e := range es {
		// Nom écrit par mirador (« avant-…-AAAAMMJJ-HHMMSS ») : un dossier
		// plus court, créé à la main, faisait paniquer le tri.
		if e.IsDir() && strings.HasPrefix(e.Name(), "avant-") && len(e.Name()) >= len("avant-")+15 {
			copies = append(copies, e.Name())
		}
	}
	sort.Slice(copies, func(i, j int) bool { return copies[i][len(copies[i])-15:] < copies[j][len(copies[j])-15:] })
	for len(copies) > gardeCopies {
		_ = os.RemoveAll(filepath.Join(h.R.DossierSauvegardes, copies[0]))
		copies = copies[1:]
	}
}

// --- .env du compose ---------------------------------------------------------------

// lireEnv : lignes du .env (gardées telles quelles, commentaires compris).
func lireEnv(chemin string) ([]string, error) {
	b, err := os.ReadFile(chemin) // #nosec G304 -- dossier du compose (configuration root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n"), nil
}

func valeurEnv(lignes []string, cle string) string {
	for _, l := range lignes {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == cle {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// avecValeur : remplace (ou ajoute) CLE=valeur, sans toucher au reste.
func avecValeur(lignes []string, cle, val string) []string {
	out := make([]string, 0, len(lignes)+1)
	vu := false
	for _, l := range lignes {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == cle {
			if !vu {
				out = append(out, cle+"="+val)
				vu = true
			}
			continue
		}
		out = append(out, l)
	}
	if !vu {
		out = append(out, cle+"="+val)
	}
	return out
}

// ecrireEnv : écrit le .env d'un coup (droits 0600 : il peut contenir la clé
// d'Olvid).
func ecrireEnv(chemin string, lignes []string) error {
	return EcrireFichier(filepath.Dir(chemin), filepath.Base(chemin), []byte(strings.Join(lignes, "\n")+"\n"), 0o600)
}

// --- GitHub ------------------------------------------------------------------------

// TelechargerGitHub : HTTPS, redirections vers GitHub seulement, taille bornée.
func TelechargerGitHub(ctx context.Context, adresse string, max int64) ([]byte, error) {
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		hote := r.URL.Hostname()
		if len(via) > 3 || r.URL.Scheme != "https" || (hote != "github.com" && !strings.HasSuffix(hote, ".githubusercontent.com")) {
			return errors.New("redirection refusée : " + r.URL.Redacted())
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adresse, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mirador-maj-serveur")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("réponse %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("fichier trop gros")
	}
	return b, nil
}

// --- Images ---------------------------------------------------------------------

var (
	formatIDImage = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	formatTag     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// rangerImages : après une mise à jour réussie (21/11, retour d'Arcane).
// L'image est téléchargée par son empreinte : sans étiquette, un outil qui
// surveille les images (Arcane, Watchtower…) ne voit que l'ancienne
// étiquette « latest » restée sur la première image installée et annonce
// une mise à jour déjà faite. Et chaque version laissait son image sur le
// disque.
//  1. étiquettes « IMAGE:VERSION » sur la nouvelle image et la précédente
//     (le retour arrière à la main reste possible) ;
//  2. étiquette « latest » retirée (elle ne disait pas la vérité) ;
//  3. les autres images du serveur supprimées (Docker refuse celles qu'un
//     conteneur utilise encore : rien de forcé).
//
// Rien ici ne fait échouer la mise à jour : chaque souci est noté.
func (h *Hote) rangerImages(ctx context.Context, ref, version, refAvant, avant string) {
	// garder : images à conserver ; vrai si elle porte son étiquette de
	// version (on peut alors lui retirer « latest » sans la supprimer).
	garder := map[string]bool{}
	for _, x := range [][2]string{{ref, version}, {refAvant, avant}} {
		r, v := x[0], x[1]
		if !strings.HasPrefix(r, h.R.Image+"@") && !strings.HasPrefix(r, h.R.Image+":") {
			continue
		}
		id, err := h.Docker.Lancer(ctx, "image", "inspect", "--format", "{{.Id}}", r)
		if id = strings.TrimSpace(id); err != nil || !formatIDImage.MatchString(id) {
			continue
		}
		garder[id] = garder[id] || h.etiqueter(ctx, r, v)
	}
	// Sans l'identifiant de l'image en service, on ne supprime rien à
	// l'aveugle.
	if len(garder) == 0 {
		h.noter("images non rangées : image en service introuvable")
		return
	}
	liste, err := h.Docker.Lancer(ctx, "image", "ls", "--digests", "--no-trunc", "--format", "{{.ID}}|{{.Tag}}|{{.Digest}}", h.R.Image)
	if err != nil {
		h.noter("images non rangées : %v", err)
		return
	}
	retirees := 0
	for _, l := range strings.Split(liste, "\n") {
		p := strings.Split(strings.TrimSpace(l), "|")
		if len(p) != 3 || !formatIDImage.MatchString(p[0]) {
			continue // ligne inattendue (avertissement de Docker…) : ignorée
		}
		id, tag, emp := p[0], p[1], p[2]
		var cible string
		switch {
		case garder[id] && tag == "latest":
			cible = h.R.Image + ":latest" // l'étiquette seule (l'image a sa version)
		case hasCle(garder, id):
			continue
		case tag != "<none>" && formatTag.MatchString(tag):
			cible = h.R.Image + ":" + tag
		case formatIDImage.MatchString(emp):
			cible = h.R.Image + "@" + emp
		default:
			continue
		}
		if _, err := h.Docker.Lancer(ctx, "image", "rm", cible); err != nil {
			h.noter("image %s gardée : %v", cible, err)
			continue
		}
		retirees++
	}
	if retirees > 0 {
		h.noter("images rangées : %d étiquette(s) ou image(s) ancienne(s) retirée(s)", retirees)
	}
}

// etiqueter : « docker tag REF IMAGE:VERSION » (version vérifiée) ; vrai
// si l'étiquette est posée.
func (h *Hote) etiqueter(ctx context.Context, ref, version string) bool {
	if !formatVersion.MatchString(version) {
		return false
	}
	if _, err := h.Docker.Lancer(ctx, "tag", ref, h.R.Image+":"+version); err != nil {
		h.noter("étiquette %s non posée : %v", version, err)
		return false
	}
	return true
}

func hasCle(m map[string]bool, k string) bool {
	_, ok := m[k]
	return ok
}
