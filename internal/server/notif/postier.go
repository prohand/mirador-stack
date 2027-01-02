// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/secrets"
)

// Postier (SPEC.md § 17.7) : envoie les messages de l'aiguillage par le bon
// canal, surveille chaque canal, bascule sur le secours quand le principal
// tombe (avec anti-rebond), prévient de la panne et du retour, garde les
// messages en file d'attente sur disque si tout est en panne, et appelle le
// heartbeat externe tant que le serveur évalue ses règles.
//
// Contexte : un jour, les alertes Telegram ont été bloquées par le pare-feu
// sans que personne ne s'en rende compte (brief). D'où la vérification
// régulière de chaque canal, même quand il n'y a rien à envoyer.

// MaxFile : messages gardés au plus dans la file d'attente (les plus anciens
// partent en premier quand elle est pleine).
const MaxFile = 500

// OptionsPostier : dépendances du postier.
type OptionsPostier struct {
	DB                   *sql.DB
	Cle                  []byte
	Journal              *slog.Logger
	Maintenant           func() time.Time
	DerniereEvaluationOK func() time.Time // heartbeat : arrêté si trop ancienne
	// PanneStockage : raison si le serveur n'arrive plus à écrire ses
	// métriques ou ses logs depuis plus de 3 min ("" sinon) ; le heartbeat
	// est alors suspendu (revue du 29/11, S3). nil : pas de contrôle.
	PanneStockage func(time.Time) string
	// RaisonSourdine : pourquoi une alerte est en sourdine (Aiguilleur), pour
	// la pastille du téléphone. nil : toutes les alertes comptent.
	RaisonSourdine func(*alertes.Alerte) string
	// Fabrique remplace la fabrication des canaux (tests : canaux simulés).
	Fabrique func(c *Canaux, cle []byte) (map[string]Canal, error)
}

// tenu : un canal fabriqué et ses utilisations en cours (envoi,
// vérification). SPEC § 181 (revue du 10/12) : un canal remplacé (réglages
// rechargés) n'est fermé qu'après la fin de ses envois ; avant, la connexion
// Olvid pouvait être fermée en plein envoi (doublon possible).
type tenu struct {
	canal   Canal
	enCours int  // utilisations en cours (sous p.mu)
	retire  bool // remplacé : fermé quand enCours revient à 0
}

type etatCanal struct {
	t              *tenu // nil : canal écarté (réglage invalide)
	enPanne        bool
	echecs, succes int // consécutifs
	// refus : envois refusés de suite. Une vérification réussie ne les efface
	// pas : un bot exclu du groupe répond encore aux vérifications.
	refus     int
	essai     bool          // message de retour en cours d'envoi
	essaiLe   time.Time     // pas d'autre essai de retour avant
	attente   time.Duration // entre deux essais de retour
	verifieLe time.Time
	depuis    time.Time // dernier changement d'état
	erreur    string
}

// EtatCanal : état affiché (commande notif-etat, métriques internes).
type EtatCanal struct {
	Nom             string
	Role            string // principal, secours, autre
	EnPanne         bool
	Depuis, Verifie time.Time
	Erreur          string
}

// Postier : envois, surveillance, bascule.
type Postier struct {
	opt OptionsPostier
	vie context.Context // fini à l'arrêt du serveur : arrête les envois à part

	aPart   filesAPart    // envois qui ne doivent pas retarder les autres
	attente time.Duration // attenteAPart (les essais la raccourcissent)

	rech     sync.Mutex // un seul rechargement à la fois (pris avant mu)
	mu       sync.Mutex
	reglages Reglages
	gen      int64
	etats    map[string]*etatCanal
	hbLe     time.Time // dernier appel du heartbeat
	hbOK     time.Time // dernier appel réussi
	hbErreur string
	hbClient *http.Client
	echec    echecRecharge // dernier rechargement raté (journal une fois, essais espacés)

	// reussis (sous mu) : envois réussis par canal depuis le démarrage.
	reussis map[string]int64
	// File d'attente (voir file_attente.go) : lue par la boucle seule.
	essaisFile   map[int64]*essaiFile
	testsFaits   map[int64]resultatTest // tests envoyés dont le résultat n'a pas pu être écrit
	fileRates    int                    // tours de suite sans rien envoyer
	fileProchain time.Time              // pas d'essai avant

	// Accusés de réception depuis Telegram.
	offset      int64     // prochaine mise à jour à lire
	clicsLe     time.Time // dernière lecture
	minuteClics time.Time
	nbClics     int
}

// RythmeClics : lecture des appuis sur les boutons Telegram.
const RythmeClics = 15 * time.Second

// MaxClicsMinute : acquittements acceptés par minute depuis Telegram.
const MaxClicsMinute = 20

// NouveauPostier crée le postier et lit sa configuration.
func NouveauPostier(ctx context.Context, opt OptionsPostier) (*Postier, error) {
	if opt.Journal == nil {
		opt.Journal = slog.New(slog.DiscardHandler)
	}
	if opt.Maintenant == nil {
		opt.Maintenant = heuresure.Maintenant
	}
	if opt.Fabrique == nil {
		opt.Fabrique = fabriquer
	}
	// Réglages par défaut (mode ombre) tant que rien n'a pu être lu.
	p := &Postier{opt: opt, vie: ctx, attente: attenteAPart, etats: map[string]*etatCanal{}, gen: -1, reglages: ReglagesDefaut(),
		reussis: map[string]int64{}, essaisFile: map[int64]*essaiFile{}}
	// SPEC § 181 (revue du 10/12) : un réglage de canal invalide n'empêche
	// plus le serveur de démarrer. Le canal est écarté et signalé ; une
	// erreur de lecture est journalisée et réessayée plus tard.
	p.recharger(ctx)
	return p, nil
}

// Rechargement raté : nouvel essai après un délai croissant, de
// delaiRechargeMin à delaiRechargeMax (ou tout de suite si les réglages
// changent). SPEC § 181 (revue du 10/12) : avant, un échec refaisait tous
// les canaux toutes les 5 s et à chaque message (connexions Olvid jamais
// fermées : 3 000 goroutines pour 1 000 rechargements).
const (
	delaiRechargeMin = 5 * time.Second
	delaiRechargeMax = 5 * time.Minute
)

// echecRecharge : dernier rechargement raté.
type echecRecharge struct {
	gen      int64 // génération des réglages visée
	message  string
	delai    time.Duration
	prochain time.Time // pas de nouvel essai avant (même génération)
}

// genInconnue : la génération elle-même n'a pas pu être lue.
const genInconnue = -2

// fermerCanal : connexion libérée (Olvid) ; rien pour les autres canaux.
func fermerCanal(c Canal) {
	if f, ok := c.(interface{ Fermer() }); ok {
		f.Fermer()
	}
}

// prendre : canal à utiliser hors verrou (nil s'il est absent ou écarté).
// À rendre avec rendre une fois l'envoi ou la vérification fini.
func (p *Postier) prendre(nom string) *tenu {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.etats[nom]
	if e == nil || e.t == nil {
		return nil
	}
	e.t.enCours++
	return e.t
}

// rendre : fin d'une utilisation ; un canal remplacé entre-temps est fermé
// par sa dernière utilisation.
func (p *Postier) rendre(t *tenu) {
	p.mu.Lock()
	t.enCours--
	fermer := t.retire && t.enCours == 0
	p.mu.Unlock()
	if fermer {
		fermerCanal(t.canal)
	}
}

// recharger relit les réglages et refait les canaux s'ils ont changé ;
// l'état (panne ou non) d'un canal déjà connu est gardé. Ne rend pas
// d'erreur : un échec garde les canaux en place, est journalisé une fois et
// réessayé plus tard (voir echecRecharge).
func (p *Postier) recharger(ctx context.Context) {
	// Un seul rechargement à la fois : deux rechargements croisés pourraient
	// installer les anciens réglages après les nouveaux.
	p.rech.Lock()
	ecartes := p.rechargerVerrouille(ctx)
	p.rech.Unlock()
	// Canaux écartés : signalés hors verrou (l'envoi peut être long).
	for _, x := range ecartes {
		p.opt.Journal.Warn("canal de notification écarté : réglage invalide", "canal", x.nom, "role", x.role, "erreur", x.erreur)
		p.prevenirPanne(ctx, x.nom, x.role, x.erreur, x.le)
	}
}

// canalEcarte : canal non fabriqué, à signaler.
type canalEcarte struct {
	nom, role, erreur string
	le                time.Time
}

func (p *Postier) rechargerVerrouille(ctx context.Context) []canalEcarte {
	t := p.opt.Maintenant()
	gen, err := alertes.LireGeneration(ctx, p.opt.DB, "notif")
	if err != nil {
		p.noterEchecRecharge(genInconnue, err, t)
		return nil
	}
	p.mu.Lock()
	if p.echec.gen == genInconnue {
		p.echec = echecRecharge{} // la base répond de nouveau
	}
	attendre := gen == p.gen || (gen == p.echec.gen && t.Before(p.echec.prochain))
	p.mu.Unlock()
	if attendre {
		return nil
	}
	r, err := LireReglages(ctx, p.opt.DB)
	if err != nil {
		p.noterEchecRecharge(gen, err, t)
		return nil
	}
	canaux, err := p.opt.Fabrique(&r.Canaux, p.opt.Cle)
	var invalides erreursCanaux
	if err != nil && !errors.As(err, &invalides) {
		// Échec d'ensemble : les canaux déjà faits ne serviront pas, ils
		// sont fermés tout de suite (pas de connexion laissée ouverte).
		for _, c := range canaux {
			fermerCanal(c)
		}
		p.noterEchecRecharge(gen, err, t)
		return nil
	}
	if canaux == nil {
		canaux = map[string]Canal{}
	}
	// Canal « application » (push) : il lit les appareils abonnés en base,
	// il est donc fait ici et pas par la fabrique.
	if a := r.Canaux.Application; a != nil && a.Actif && canaux[NomApplication] == nil {
		canaux[NomApplication] = nouveauPush(p.opt.DB, p.opt.Cle, p.opt.Maintenant, p.opt.RaisonSourdine)
	}
	p.mu.Lock()
	// Anciens canaux remplacés : fermés tout de suite s'ils ne servent pas,
	// sinon par la fin de leur dernier envoi (rendre).
	var aFermer []Canal
	for _, e := range p.etats {
		if e.t != nil && !e.t.retire {
			e.t.retire = true
			if e.t.enCours == 0 {
				aFermer = append(aFermer, e.t.canal)
			}
		}
	}
	etats := map[string]*etatCanal{}
	for nom, c := range canaux {
		e := p.etats[nom]
		if e == nil {
			e = &etatCanal{depuis: t}
		}
		e.t = &tenu{canal: c}
		// Réglages changés : les refus d'avant ne disent plus rien.
		e.refus, e.attente, e.essaiLe = 0, 0, time.Time{}
		etats[nom] = e
	}
	// Canaux écartés (réglage invalide) : gardés dans l'état, en panne, avec
	// la raison (commande notif-etat, page Notifications) ; jamais utilisés.
	var ecartes []canalEcarte
	for nom, errC := range invalides {
		e := p.etats[nom]
		if e == nil {
			e = &etatCanal{depuis: t}
		}
		msg := "réglage invalide : " + errC.Error()
		nouveau := !e.enPanne || e.erreur != msg
		if !e.enPanne {
			e.depuis = t
		}
		e.t, e.enPanne, e.erreur, e.succes = nil, true, msg, 0
		etats[nom] = e
		if nouveau {
			ecartes = append(ecartes, canalEcarte{nom: nom, role: roleCanal(r.Canaux, nom), erreur: msg, le: t})
		}
	}
	sort.Slice(ecartes, func(i, j int) bool { return ecartes[i].nom < ecartes[j].nom })
	repris := p.echec.message != ""
	p.etats, p.reglages, p.gen, p.echec = etats, r, gen, echecRecharge{}
	p.hbClient = clientHTTP(r.Canaux.ReseauPrive)
	p.mu.Unlock()
	for _, c := range aFermer {
		fermerCanal(c)
	}
	if repris {
		p.opt.Journal.Info("notifications : réglages relus, canaux refaits")
	}
	return ecartes
}

// noterEchecRecharge : journal une seule fois par erreur (et par
// génération), puis essais espacés (5 s, 10 s, 20 s… 5 min au plus).
func (p *Postier) noterEchecRecharge(gen int64, err error, t time.Time) {
	p.mu.Lock()
	e := &p.echec
	nouveau := gen != e.gen || err.Error() != e.message
	if nouveau {
		e.gen, e.message, e.delai = gen, err.Error(), delaiRechargeMin
	} else {
		e.delai = min(2*e.delai, delaiRechargeMax)
	}
	e.prochain = t.Add(e.delai)
	p.mu.Unlock()
	if nouveau {
		p.opt.Journal.Error("notifications : réglages illisibles, canaux actuels gardés (nouvel essai plus tard)", "erreur", err)
	}
}

// roleCanal : principal, secours ou autre.
func roleCanal(c Canaux, nom string) string {
	switch nom {
	case c.Principal:
		return "principal"
	case c.Secours:
		return "secours"
	}
	return "autre"
}

// ordre : canaux à essayer pour une gravité, dans l'ordre ; tous = envoyer
// sur chacun (gravité de la liste « tous »).
func (p *Postier) ordre(gravite string) (noms []string, tous bool) {
	c := &p.reglages.Canaux
	if slices.Contains(c.Tous, gravite) {
		for nom := range p.etats {
			noms = append(noms, nom)
		}
		sort.Strings(noms)
		return noms, true
	}
	var ok, ko []string
	for _, nom := range []string{c.Principal, c.Secours} {
		e := p.etats[nom]
		switch {
		case nom == "" || e == nil:
		case e.enPanne:
			ko = append(ko, nom)
		default:
			ok = append(ok, nom)
		}
	}
	// Canaux en panne essayés en dernier recours (une panne peut être finie).
	return append(ok, ko...), false
}

// Envoyer : appelé par l'aiguillage (mode actif).
func (p *Postier) Envoyer(ctx context.Context, m *Message, _ *Reglages) {
	p.recharger(ctx)
	p.envoyer(ctx, m, true)
}

// envoyer : essaie les canaux dans l'ordre ; si tout échoue et enFile, le
// message est gardé dans la file d'attente. Renvoie true si au moins un
// canal l'a pris.
func (p *Postier) envoyer(ctx context.Context, m *Message, enFile bool) bool {
	envoye, _ := p.essayer(ctx, m, enFile, true)
	return envoye
}

// essayer : comme envoyer, avec les canaux essayés. compter : un échec compte
// pour l'état du canal (faux pour un message de la file déjà essayé : ses
// essais répétés ne sont pas une panne de plus).
func (p *Postier) essayer(ctx context.Context, m *Message, enFile, compter bool) (envoye bool, essayes []string) {
	p.mu.Lock()
	noms, tous := p.ordre(m.Gravite)
	principal, secours := p.reglages.Canaux.Principal, p.reglages.Canaux.Secours
	r := p.reglages
	p.mu.Unlock()
	if m.SecoursSeul { // escalade ratée : le principal l'a déjà reçue
		noms, tous = []string{secours}, false
	}
	loc, _ := time.LoadLocation(r.Fuseau)
	recus := map[string]bool{}
	var secoursEnCours *essaiAPart
	if tous && len(noms) > 1 {
		envoye, essayes, recus, secoursEnCours = p.essayerTous(ctx, m, r, loc, noms, secours, compter)
		noms = nil
	}
	for _, nom := range noms {
		present, err := p.essayerUn(ctx, nom, m, r, loc, !tous && nom != principal, principal, compter)
		if !present {
			continue // canal retiré (réglages rechargés) ou écarté (réglage invalide)
		}
		essayes = append(essayes, nom)
		if err == nil {
			envoye, recus[nom] = true, true
			if !tous {
				break
			}
		}
	}
	if !envoye && enFile {
		p.mettreEnFile(ctx, m)
	}
	// Copie aux téléphones et destinataires par site ou groupe (SPEC § 205) :
	// au premier envoi seulement (enFile), pas à chaque essai de vidage de la
	// file d'attente. Un canal en panne donnait une copie de plus toutes les
	// 5 s (revue du 22/12, SPEC § 285).
	if enFile {
		p.copierVersApplication(ctx, m, r, loc, recus[NomApplication])
		p.envoyerDestinataires(ctx, m, r, loc)
	}
	// Escalade (SPEC § 30) : aussi sur le canal de secours, s'il est réglé
	// et qu'il n'a pas déjà reçu ce message. Pas parti du tout : le message
	// entier est gardé en file, son escalade avec.
	if m.Escalade && !m.SecoursSeul && envoye && secoursEnCours != nil {
		p.suivreSecours(secoursEnCours, m)
	} else if m.Escalade && !m.SecoursSeul && envoye && secours != "" && secours != principal && !recus[secours] {
		present, err := false, error(nil)
		if !slices.Contains(essayes, secours) {
			present, err = p.envoyerPar(ctx, secours, m, r.mise(loc, secours))
		}
		if present {
			statut, msgErr, errS := issue(err)
			err = errS
			if errNote := NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: secours, Groupe: m.groupeMontre(), Gravite: m.Gravite,
				Type: m.Type, Nb: m.Nb(), Statut: statut, Secours: true, Erreur: msgErr, Texte: Texte(m, r.mise(loc, secours))}); errNote != nil {
				p.opt.Journal.Error("historique des envois", "erreur", errNote)
			}
			p.noter(ctx, secours, err, false)
		}
		if !present || err != nil {
			// Le secours seul la recevra à son retour : pas de second message
			// sur le principal (revue du 25/12 ; avant, l'escalade était perdue).
			copie := *m
			copie.SecoursSeul = true
			p.mettreEnFile(ctx, &copie)
		}
	}
	return envoye, essayes
}

// essayerUn : un message par le canal nom, noté dans l'historique des envois.
// bascule : le canal remplace le principal, le message le dit. present =
// false : canal absent ou écarté, rien envoyé.
func (p *Postier) essayerUn(ctx context.Context, nom string, m *Message, r Reglages, loc *time.Location, bascule bool, principal string, compter bool) (present bool, err error) {
	copie := *m
	if bascule && !m.SecoursSeul {
		// Le secours ne sert que si le principal est en panne ou vient
		// d'échouer : le message le dit.
		copie.Secours, copie.CanalEnPanne = nom, principal
	}
	t0 := time.Now()
	present, err = p.envoyerPar(ctx, nom, &copie, r.mise(loc, nom))
	if !present {
		return false, nil
	}
	statut, msgErr, err := issue(err)
	ctxE, finir := ctxEcriture(ctx)
	defer finir()
	if errNote := NoterEnvoi(ctxE, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: nom, Groupe: m.groupeMontre(), Gravite: m.Gravite,
		Type: m.Type, Nb: m.Nb(), Statut: statut, Duree: time.Since(t0), Secours: bascule,
		Erreur: msgErr, Texte: Texte(&copie, r.mise(loc, nom))}); errNote != nil {
		p.opt.Journal.Error("historique des envois", "erreur", errNote)
	}
	if err == nil || compter {
		p.noter(ctx, nom, err, false)
	}
	return true, err
}

// essaiAPart : envoi en cours par un canal du mode « tous ». present et err
// ne se lisent qu'une fois fini fermé.
type essaiAPart struct {
	nom     string
	lent    bool // un envoi d'avant était encore en cours sur ce canal
	fini    chan struct{}
	present bool
	err     error
}

// essayerTous : mode « tous les canaux », chacun de son côté. On attend que
// tous aient répondu, mais pas plus de attenteAPart une fois que l'un d'eux a
// pris le message : un canal muet ne retarde plus les alertes suivantes.
// enCours : le canal de secours, s'il n'a pas encore répondu (escalade).
func (p *Postier) essayerTous(ctx context.Context, m *Message, r Reglages, loc *time.Location, noms []string, secours string, compter bool) (
	envoye bool, essayes []string, recus map[string]bool, enCours *essaiAPart) {
	recus = map[string]bool{}
	reponses := make(chan *essaiAPart, len(noms))
	attendus := map[string]*essaiAPart{}
	rapides := 0 // canaux qui n'ont pas déjà un envoi en retard
	for _, nom := range noms {
		lent := p.aPart.occupee(nom)
		e := &essaiAPart{nom: nom, fini: make(chan struct{})}
		ok := p.aPart.ajouter(nom, func() {
			defer func() { close(e.fini); reponses <- e }()
			if p.vie.Err() != nil {
				return
			}
			e.present, e.err = p.essayerUn(p.vie, nom, m, r, loc, false, "", compter)
		})
		if !ok { // canal muet depuis longtemps : sa file est pleine
			p.noterRefusAPart(ctx, nom, nom, m)
			essayes = append(essayes, nom)
			continue
		}
		attendus[nom], e.lent = e, lent
		if !lent {
			rapides++
		}
	}
	limite := time.NewTimer(p.attente)
	defer limite.Stop()
	tard := false
	for len(attendus) > 0 && (!envoye || (!tard && rapides > 0)) {
		select {
		case e := <-reponses:
			delete(attendus, e.nom)
			if !e.lent {
				rapides--
			}
			if e.present {
				essayes = append(essayes, e.nom)
			}
			if e.present && e.err == nil {
				envoye, recus[e.nom] = true, true
			}
		case <-limite.C:
			tard = true
		case <-ctx.Done():
			sort.Strings(essayes)
			return envoye, essayes, recus, attendus[secours]
		}
	}
	for nom := range attendus { // pas encore répondu : l'envoi continue à part
		essayes = append(essayes, nom)
		recus[nom] = nom == NomApplication // pas de seconde copie aux téléphones
	}
	sort.Strings(essayes)
	return envoye, essayes, recus, attendus[secours]
}

// suivreSecours : escalade dont l'envoi par le secours n'a pas encore
// répondu ; s'il échoue, elle est gardée en file pour lui.
func (p *Postier) suivreSecours(e *essaiAPart, m *Message) {
	copie := *m
	copie.SecoursSeul = true
	go func() {
		defer gardien.Rattraper("suivi d'une escalade")
		<-e.fini
		if p.vie.Err() == nil && (!e.present || e.err != nil) {
			p.mettreEnFile(p.vie, &copie)
		}
	}()
}

// noterRefusAPart : file du canal pleine, l'envoi n'est pas tenté.
func (p *Postier) noterRefusAPart(ctx context.Context, canal, nom string, m *Message) {
	p.opt.Journal.Warn("envoi abandonné : trop de messages attendent ce canal", "canal", canal)
	if err := NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: nom, Groupe: m.groupeMontre(), Gravite: m.Gravite,
		Type: m.Type, Nb: m.Nb(), Statut: "echec", Erreur: "trop de messages attendent déjà ce canal"}); err != nil {
		p.opt.Journal.Error("historique des envois", "erreur", err)
	}
}

// envoiPartiel : message parti, mais pas pour tout le monde (e-mail : une
// adresse refusée). Ni panne ni nouvel essai ; la raison est notée.
type envoiPartiel struct{ raison string }

func (e *envoiPartiel) Error() string { return e.raison }

// issue : statut et raison à noter dans l'historique ; err reste seulement si
// le message n'est pas parti.
func issue(err error) (statut, raison string, echec error) {
	var partiel *envoiPartiel
	switch {
	case err == nil:
		return "ok", "", nil
	case errors.As(err, &partiel):
		return "ok", partiel.raison, nil
	}
	return "echec", err.Error(), err
}

// copierVersApplication : copie du message aux appareils abonnés quand un
// autre canal le porte (réglage « copie » du canal application, SPEC § 35).
// Elle tient à jour la pastille de l'icône. Jamais comptée pour la bascule
// ni pour la file d'attente : un téléphone éteint n'est pas une panne. Sans
// appareil abonné, rien n'est fait ni noté.
func (p *Postier) copierVersApplication(ctx context.Context, m *Message, r Reglages, loc *time.Location, dejaRecu bool) {
	a := r.Canaux.Application
	if dejaRecu || a == nil || !a.Actif || !a.Copie {
		return
	}
	if NombreAppareilsPush(ctx, p.opt.DB) == 0 {
		return
	}
	t0 := time.Now()
	present, err := p.envoyerPar(ctx, NomApplication, m, r.mise(loc, NomApplication))
	if !present {
		return
	}
	statut, msgErr, _ := issue(err)
	if errNote := NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: NomApplication, Groupe: m.groupeMontre(), Gravite: m.Gravite,
		Type: m.Type + " (copie)", Nb: m.Nb(), Statut: statut, Duree: time.Since(t0), Erreur: msgErr, Texte: Texte(m, r.mise(loc, NomApplication))}); errNote != nil {
		p.opt.Journal.Error("historique des envois", "erreur", errNote)
	}
}

// noter : résultat d'une vérification ou d'un envoi, avec anti-rebond.
// Change l'état après Echecs échecs ou Retours réussites de suite, et
// prévient (une fois) de la panne ou du retour.
//
// Une vérification réussie ne prouve pas qu'un envoi passe (bot Telegram exclu
// du groupe, droit d'écriture retiré). Donc (revue du 02/01) : Echecs envois
// refusés de suite sont une panne, même entre des vérifications réussies ; et
// le retour n'est annoncé que si le canal prend lui-même ce message.
func (p *Postier) noter(ctx context.Context, nom string, err error, verification bool) {
	p.mu.Lock()
	e := p.etats[nom]
	if e == nil {
		p.mu.Unlock()
		return
	}
	t := p.opt.Maintenant()
	if verification {
		e.verifieLe = t
	}
	c := p.reglages.Canaux
	role := roleCanal(c, nom)
	if err != nil {
		e.echecs, e.succes, e.erreur = e.echecs+1, 0, err.Error()
		if !verification {
			e.refus++
		}
		panne := !e.enPanne && max(e.echecs, e.refus) >= c.Echecs
		if panne {
			e.enPanne, e.depuis, e.essaiLe, e.attente = true, t, time.Time{}, 0
		}
		erreur := e.erreur
		p.mu.Unlock()
		if panne {
			p.opt.Journal.Warn("canal de notification en panne", "canal", nom, "role", role, "erreur", erreur)
			p.prevenirPanne(ctx, nom, role, erreur, t)
		}
		return
	}
	e.succes, e.echecs = e.succes+1, 0
	if !verification {
		e.refus = 0
	}
	if !e.enPanne || e.succes < c.Retours || e.essai || (verification && t.Before(e.essaiLe)) {
		p.mu.Unlock()
		return
	}
	e.essai = true
	p.mu.Unlock()
	if p.revenir(ctx, nom, role, e, t) {
		p.opt.Journal.Info("canal de notification revenu", "canal", nom, "role", role)
	}
}

// Attente entre deux essais de retour d'un canal qui répond aux vérifications
// mais refuse les messages : 5 min, 10 min, 20 min, puis 30 min.
const (
	attenteRetourMin = 5 * time.Minute
	attenteRetourMax = 30 * time.Minute
)

// revenir envoie « revenu à la normale » par le canal lui-même : c'est la
// preuve que les messages passent. Refusé, il reste en panne et les autres
// canaux ne reçoivent rien ; accepté, ils sont prévenus aussi.
func (p *Postier) revenir(ctx context.Context, nom, role string, e *etatCanal, t time.Time) bool {
	p.mu.Lock()
	ombre := p.reglages.Mode == Ombre
	m := messageRetour(i18n.Lire(p.reglages.Langue), nom, role, t)
	p.mu.Unlock()
	pris := ombre || p.envoyerA(ctx, nom, m) // mode ombre : rien ne part, la vérification suffit
	p.mu.Lock()
	e.essai = false
	// Canal retiré ou écarté pendant l'envoi : plus rien à annoncer.
	pris = pris && p.etats[nom] == e && e.t != nil
	if !pris {
		e.attente = min(max(2*e.attente, attenteRetourMin), attenteRetourMax)
		e.essaiLe = t.Add(e.attente)
		p.mu.Unlock()
		return false
	}
	e.enPanne, e.depuis, e.erreur, e.refus = false, t, "", 0
	p.mu.Unlock()
	p.annoncer(ctx, nom, m, true)
	return true
}

func messageRetour(l i18n.Langue, nom, role string, t time.Time) *Message {
	return &Message{Le: t, Groupe: "canal=" + nom, Gravite: alertes.Critique, Type: "retour_canal",
		Systeme: i18n.Tf(l, "✅ Canal %s (%s) revenu à la normale.", nom, i18n.T(l, role))}
}

// autresCanaux : canaux qui marchent, sauf nom.
func (p *Postier) autresCanaux(nom string) (autres []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for n, e := range p.etats {
		if n != nom && !e.enPanne {
			autres = append(autres, n)
		}
	}
	sort.Strings(autres)
	return autres
}

// prevenirPanne : message « canal en panne », envoyé par les AUTRES canaux.
func (p *Postier) prevenirPanne(ctx context.Context, nom, role, erreur string, t time.Time) {
	p.mu.Lock()
	l := i18n.Lire(p.reglages.Langue)
	p.mu.Unlock()
	// Rôle (« principal », « secours ») et erreur traduits s'ils sont au
	// catalogue ; le nom du canal reste tel quel.
	p.annoncer(ctx, nom, &Message{Le: t, Groupe: "canal=" + nom, Gravite: alertes.Critique, Type: "panne_canal", Son: true,
		Systeme: i18n.Tf(l, "⚠️ Canal %s (%s) en panne : %s\nLes alertes partent par : %s.", nom, i18n.T(l, role),
			i18n.Message(l, erreur), listeOuAucunL(l, p.autresCanaux(nom)))}, false)
}

// annoncer : panne ou retour de nom, dit aux autres canaux. dit : le canal
// lui-même a déjà reçu le message ; sinon, il attend en file s'il n'est parti
// par aucun.
func (p *Postier) annoncer(ctx context.Context, nom string, m *Message, dit bool) {
	p.mu.Lock()
	ombre := p.reglages.Mode == Ombre
	p.mu.Unlock()
	if ombre {
		_ = NoterEnvoi(ctx, p.opt.DB, Envoi{Le: m.Le, Canal: "ombre", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
			Statut: Ombre, Texte: m.Systeme})
		return
	}
	for _, n := range p.autresCanaux(nom) {
		dit = p.envoyerA(ctx, n, m) || dit
	}
	if !dit {
		p.mettreEnFile(ctx, m)
	}
}

// Prevenir : message de sécurité de mirador lui-même (connexion à
// l'interface : code 2FA faux, compte verrouillé, nouvelle adresse), sans
// alerte. Il suit le chemin des alertes critiques (canal principal, secours
// si panne, file d'attente si tout est en panne). En mode ombre, il est
// seulement noté dans l'historique des envois.
func (p *Postier) Prevenir(ctx context.Context, groupe, texte string) {
	p.recharger(ctx)
	t := p.opt.Maintenant()
	m := &Message{Le: t, Groupe: groupe, Gravite: alertes.Critique, Type: "securite", Systeme: texte, Son: true}
	p.mu.Lock()
	mode := p.reglages.Mode
	p.mu.Unlock()
	if mode == Ombre {
		_ = NoterEnvoi(ctx, p.opt.DB, Envoi{Le: t, Canal: "ombre", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
			Statut: Ombre, Texte: texte})
		return
	}
	p.envoyer(ctx, m, true)
}

// Informer : message d'information de mirador lui-même (résumé de la
// semaine, demande du 27/11), sans alerte ni son. Même chemin que Prevenir,
// avec la gravité « info » (canaux de l'info). En mode ombre : noté
// seulement dans l'historique des envois. Renvoie false si rien n'est encore
// parti : le message attend alors dans la file, ne pas le renvoyer.
func (p *Postier) Informer(ctx context.Context, groupe, texte string) bool {
	p.recharger(ctx)
	t := p.opt.Maintenant()
	m := &Message{Le: t, Groupe: groupe, Gravite: alertes.Info, Type: "resume", Systeme: texte}
	p.mu.Lock()
	mode := p.reglages.Mode
	p.mu.Unlock()
	if mode == Ombre {
		_ = NoterEnvoi(ctx, p.opt.DB, Envoi{Le: t, Canal: "ombre", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
			Statut: Ombre, Texte: texte})
		return true
	}
	return p.envoyer(ctx, m, true)
}

// Signaler : avertissement de mirador lui-même, sans règle d'alerte
// (appareil inconnu sur le réseau, IPAM, SPEC § 163). Même chemin
// qu'Informer, avec la gravité « avertissement » (canaux de
// l'avertissement). Renvoie false si rien n'est encore parti (voir Informer).
func (p *Postier) Signaler(ctx context.Context, groupe, texte string) bool {
	return p.avertir(ctx, groupe, "ipam", texte)
}

// SignalerServeur : Mirador parle de lui-même (tâche relancée, arrêt
// imprévu, SPEC § 552 et 553). Même chemin que Signaler.
func (p *Postier) SignalerServeur(ctx context.Context, groupe, texte string) bool {
	return p.avertir(ctx, groupe, "serveur", texte)
}

func (p *Postier) avertir(ctx context.Context, groupe, typ, texte string) bool {
	p.recharger(ctx)
	t := p.opt.Maintenant()
	m := &Message{Le: t, Groupe: groupe, Gravite: alertes.Avertissement, Type: typ, Systeme: texte}
	p.mu.Lock()
	mode := p.reglages.Mode
	p.mu.Unlock()
	if mode == Ombre {
		_ = NoterEnvoi(ctx, p.opt.DB, Envoi{Le: t, Canal: "ombre", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
			Statut: Ombre, Texte: texte})
		return true
	}
	return p.envoyer(ctx, m, true)
}

// Langue : langue des messages (Réglages › Interface).
func (p *Postier) Langue(ctx context.Context) i18n.Langue {
	p.recharger(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	return i18n.Lire(p.reglages.Langue)
}

// listeOuAucunL : canaux qui restent, ou « aucun », dans la langue des
// messages.
func listeOuAucunL(l i18n.Langue, noms []string) string {
	if len(noms) == 0 {
		return i18n.T(l, "aucun autre canal (messages gardés en file d'attente)")
	}
	out := ""
	for i, n := range noms {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

// envoyerPar : un envoi par le canal nom, lu sous verrou et tenu pendant
// l'envoi : un rechargement ne le ferme pas en cours de route (SPEC § 181
// (revue du 10/12)). present = false : canal absent ou écarté, rien envoyé.
func (p *Postier) envoyerPar(ctx context.Context, nom string, m *Message, o Mise) (present bool, err error) {
	t := p.prendre(nom)
	if t == nil {
		return false, nil
	}
	defer p.rendre(t)
	ctxE, annuler := context.WithTimeout(ctx, delaiEnvoi(t.canal))
	defer annuler()
	p.mu.Lock()
	o.SansSon = p.reglages.auCalme(m, p.opt.Maintenant())
	p.mu.Unlock()
	err = t.canal.Envoyer(ctxE, m, o)
	if _, _, echec := issue(err); echec == nil {
		p.mu.Lock()
		p.reussis[nom]++
		p.mu.Unlock()
	}
	return true, err
}

// envoyerA : un message par un canal précis (messages système, tests).
func (p *Postier) envoyerA(ctx context.Context, nom string, m *Message) bool {
	p.mu.Lock()
	r := p.reglages
	p.mu.Unlock()
	loc, _ := time.LoadLocation(r.Fuseau)
	t0 := time.Now()
	present, err := p.envoyerPar(ctx, nom, m, r.mise(loc, nom))
	if !present {
		return false // canal absent ou écarté (réglage invalide)
	}
	statut, msgErr, err := issue(err)
	_ = NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: nom, Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
		Nb: m.Nb(), Statut: statut, Duree: time.Since(t0), Erreur: msgErr, Texte: Texte(m, r.mise(loc, nom))})
	return err == nil
}

// --- File d'attente ----------------------------------------------------------------

func (p *Postier) mettreEnFile(ctx context.Context, m *Message) {
	c := *m
	c.Actives, c.Resolues = valeursFinies(m.Actives), valeursFinies(m.Resolues)
	ctx, finir := ctxEcriture(ctx)
	defer finir()
	b, err := json.Marshal(&c)
	if err == nil {
		err = func() error {
			tx, err := p.opt.DB.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback() //nolint:errcheck // sans effet après Commit
			if _, err := tx.ExecContext(ctx, `INSERT INTO file_notifications(cree_le, gravite, message) VALUES (?, ?, ?)`,
				ms(m.Le), m.Gravite, string(b)); err != nil {
				return err
			}
			// Bornée : au-delà de MaxFile, les plus anciens sont oubliés.
			if _, err := tx.ExecContext(ctx, `DELETE FROM file_notifications WHERE id NOT IN
				(SELECT id FROM file_notifications ORDER BY id DESC LIMIT ?)`, MaxFile); err != nil {
				return err
			}
			return tx.Commit()
		}()
	}
	if err != nil {
		p.opt.Journal.Error("file d'attente des notifications", "erreur", err)
		return
	}
	raison := "tous les canaux sont en panne"
	if m.SecoursSeul {
		raison = "canal de secours en panne : l'escalade partira à son retour"
	}
	_ = NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: "file", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
		Nb: m.Nb(), Statut: "en_file", Erreur: raison})
}

// valeursFinies : copie des alertes avec des valeurs que le JSON sait écrire
// (l'infini et « pas un nombre » faisaient échouer tout le message : il
// n'était pas gardé, revue du 25/12).
func valeursFinies(l []alertes.Alerte) []alertes.Alerte {
	out := slices.Clone(l)
	for i := range out {
		a := &out[i]
		a.Valeur, a.ValeurDebut, a.ValeurMax = alertes.Fini(a.Valeur), alertes.Fini(a.ValeurDebut), alertes.Fini(a.ValeurMax)
	}
	return out
}

// anciensTextes : textes joints d'un message mis en file par une version
// d'avant, rangés par empreinte des étiquettes.
type anciensTextes struct {
	Extraits             map[uint64][]string
	Changements, Raisons map[uint64]string
	Causes               map[uint64]Cause
	Instables, Fois      map[uint64]int
}

// lireEnFile relit un message de la file. Les textes d'une version d'avant
// sont rendus à leur alerte, sauf si deux alertes du message ont la même
// empreinte : on ne sait plus à laquelle ils sont.
func lireEnFile(brut []byte) (*Message, error) {
	var x struct {
		Message
		anciensTextes
	}
	if err := json.Unmarshal(brut, &x); err != nil {
		return nil, err
	}
	m, avant := &x.Message, &x.anciensTextes
	parEmpreinte, doubles := map[uint64]labels.Labels{}, map[uint64]bool{}
	for _, l := range [][]alertes.Alerte{m.Actives, m.Resolues} {
		for i := range l {
			l[i].SansSecret() // mis en file par une version d'avant (SPEC § 304)
			etq := l[i].Etiquettes
			h := etq.Hash()
			if autre, ok := parEmpreinte[h]; ok && !labels.Equal(autre, etq) {
				doubles[h] = true
			}
			parEmpreinte[h] = etq
		}
	}
	for h, etq := range parEmpreinte {
		if doubles[h] {
			continue
		}
		cle := cleAlerte(etq)
		reprendre(&m.Extraits, avant.Extraits, cle, h)
		reprendre(&m.Changements, avant.Changements, cle, h)
		reprendre(&m.Raisons, avant.Raisons, cle, h)
		reprendre(&m.Causes, avant.Causes, cle, h)
		reprendre(&m.Instables, avant.Instables, cle, h)
		reprendre(&m.Fois, avant.Fois, cle, h)
	}
	return m, nil
}

// reprendre : le texte rangé sous l'empreinte h passe sous la clé cle, si
// elle n'en a pas déjà un.
func reprendre[V any](textes *map[string]V, avant map[uint64]V, cle string, h uint64) {
	v, ok := avant[h]
	if _, deja := (*textes)[cle]; !ok || deja {
		return
	}
	if *textes == nil {
		*textes = map[string]V{}
	}
	(*textes)[cle] = v
}

// TailleFile : messages en attente.
func (p *Postier) TailleFile(ctx context.Context) int {
	var n int
	_ = p.opt.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_notifications`).Scan(&n)
	return n
}

// --- Boucle : vérifications, file, tests, heartbeat --------------------------------

// Boucle : un tour toutes les 5 s jusqu'à l'arrêt.
func (p *Postier) Boucle(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.Tour(ctx)
		}
	}
}

// Tour : vérifie les canaux arrivés à échéance, vide la file si un canal
// marche, fait les tests demandés, appelle le heartbeat.
func (p *Postier) Tour(ctx context.Context) {
	p.recharger(ctx)
	t := p.opt.Maintenant()
	p.mu.Lock()
	c := p.reglages.Canaux
	var dus []string
	for nom, e := range p.etats {
		iv := time.Duration(c.VerifAutres)
		if nom == NomTelegram && !e.enPanne {
			iv = time.Duration(c.VerifTelegram)
		}
		if t.Sub(e.verifieLe) >= iv {
			dus = append(dus, nom)
		}
	}
	// La file n'est vidée que si un canal qui la sert marche : principal ou
	// secours, ou n'importe lequel si une gravité part par tous les canaux
	// (revue du 16/12, SPEC § 230.3 : avant, un canal hors de l'ordre
	// d'envoi suffisait, et chaque tour retentait des envois voués à
	// l'échec, notés dans l'historique).
	unMarche := false
	for nom, e := range p.etats {
		sert := len(c.Tous) > 0 || nom == c.Principal || nom == c.Secours
		// En panne mais répond aux vérifications : un message de la file dira
		// si les envois passent de nouveau.
		unMarche = unMarche || (sert && (!e.enPanne || (e.t != nil && e.succes >= c.Retours)))
	}
	p.mu.Unlock()
	sort.Strings(dus)
	for _, nom := range dus {
		tc := p.prendre(nom)
		if tc == nil {
			continue // canal retiré pendant le tour, ou écarté (réglage invalide)
		}
		ctxV, annuler := context.WithTimeout(ctx, 20*time.Second)
		err := tc.canal.Verifier(ctxV)
		annuler()
		p.rendre(tc)
		p.noter(ctx, nom, err, true)
	}
	if unMarche && p.TailleFile(ctx) > 0 {
		p.viderFile(ctx)
	}
	p.faireTests(ctx)
	p.lireClics(ctx, t)
	p.battre(ctx, t)
}

// lireClics : appuis sur « Acquitter » sous les messages Telegram (SPEC
// § 17.10). Seuls les appuis venant du groupe configuré, et des personnes
// autorisées si la liste est remplie, sont pris en compte ; 20 par minute
// au plus. Le bot ne lit jamais les messages du groupe.
func (p *Postier) lireClics(ctx context.Context, t time.Time) {
	p.mu.Lock()
	cfg := p.reglages.Canaux.Telegram
	e := p.etats[NomTelegram]
	du := cfg != nil && cfg.Acquitter && e != nil && !e.enPanne && t.Sub(p.clicsLe) >= RythmeClics
	if du {
		p.clicsLe = t
	}
	offset := p.offset
	l := i18n.Lire(p.reglages.Langue) // réponses dans la langue des messages
	p.mu.Unlock()
	if !du {
		return
	}
	// Canal lu sous verrou et tenu jusqu'à la fin (SPEC § 181 (revue du 10/12)).
	tc := p.prendre(NomTelegram)
	if tc == nil {
		return
	}
	defer p.rendre(tc)
	tg, ok := tc.canal.(*telegram)
	if !ok {
		return
	}
	chat, _ := strconv.ParseInt(cfg.Chat, 10, 64)
	ctxL, annuler := context.WithTimeout(ctx, 20*time.Second)
	defer annuler()
	clics, err := tg.clics(ctxL, offset)
	if err != nil {
		p.opt.Journal.Warn("lecture des boutons Telegram", "erreur", err)
		return
	}
	// Alertes traitées par message : deux appuis lus ensemble portent le même
	// clavier d'origine, le second ne doit pas remettre la ligne du premier.
	traitees := map[int64]map[int64]bool{}
	retirer := func(c clicTelegram, id int64) {
		x := c.Callback.Message
		if traitees[x.ID] == nil {
			traitees[x.ID] = map[int64]bool{}
		}
		traitees[x.ID][id] = true
		tg.changerClavier(ctxL, x.Chat.ID, x.ID, clavierSans(x.Clavier.Lignes, traitees[x.ID]))
	}
	for _, c := range clics {
		p.mu.Lock()
		if c.UpdateID >= p.offset {
			p.offset = c.UpdateID + 1
		}
		p.mu.Unlock()
		cb := c.Callback
		if cb == nil || cb.Message == nil {
			continue
		}
		if cb.Message.Chat.ID != chat {
			continue // bouton d'un autre groupe : ignoré, sans réponse
		}
		if len(cfg.Acquitteurs) > 0 && !slices.Contains(cfg.Acquitteurs, cb.De.ID) {
			tg.repondreClic(ctxL, cb.ID, i18n.T(l, "Vous n'êtes pas autorisé à acquitter."))
			p.opt.Journal.Warn("acquittement Telegram refusé : personne non autorisée", "telegram_id", cb.De.ID)
			continue
		}
		var id int64
		action, num, _ := strings.Cut(cb.Data, ":")
		if action != "ack" && action != "sil" {
			continue
		}
		if id, err = strconv.ParseInt(num, 10, 64); err != nil || id <= 0 {
			continue
		}
		if !p.compterClic(t) {
			tg.repondreClic(ctxL, cb.ID, i18n.T(l, "Trop d'acquittements : réessayez dans une minute."))
			continue
		}
		qui := fmt.Sprintf("telegram:%d", cb.De.ID)
		if cb.De.Username != "" {
			qui += " (@" + cb.De.Username + ")"
		}
		maintenant := p.opt.Maintenant()
		if action == "sil" { // « Silence 1 h » (SPEC § 224.14)
			if err := silencerAlerte(ctx, p.opt.DB, id, qui, maintenant); err != nil {
				tg.repondreClic(ctxL, cb.ID, i18n.T(l, "Alerte déjà finie ou inconnue."))
				continue
			}
			p.opt.Journal.Info("silence posé depuis Telegram", "alerte", id, "qui", qui)
			tg.repondreClic(ctxL, cb.ID, i18n.Tf(l, "Silence posé pour 1 h sur l'alerte n° %d.", id))
			retirer(c, id)
			continue
		}
		if err := Acquitter(ctx, p.opt.DB, id, qui, "depuis Telegram", maintenant.Add(DureeAcquittement), maintenant); err != nil {
			tg.repondreClic(ctxL, cb.ID, i18n.T(l, "Alerte déjà finie ou inconnue."))
			continue
		}
		p.opt.Journal.Info("alerte acquittée depuis Telegram", "alerte", id, "qui", qui)
		tg.repondreClic(ctxL, cb.ID, i18n.Tf(l, "Alerte n° %d prise en charge pour %s : rappel ensuite si elle dure.", id,
			fmt.Sprintf("%.0f h", DureeAcquittement.Hours())))
		retirer(c, id)
	}
}

// compterClic : limite de débit des acquittements depuis Telegram.
func (p *Postier) compterClic(t time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t.Sub(p.minuteClics) >= time.Minute {
		p.minuteClics, p.nbClics = t, 0
	}
	p.nbClics++
	return p.nbClics <= MaxClicsMinute
}

// faireTests : demandes « notif-tester » déposées en base par la commande.
func (p *Postier) faireTests(ctx context.Context) {
	rows, err := p.opt.DB.QueryContext(ctx, `SELECT id, canal FROM tests_canaux WHERE fait_le = 0 ORDER BY id LIMIT 5`)
	if err != nil {
		return
	}
	type demande struct {
		id    int64
		canal string
	}
	var ds []demande
	for rows.Next() {
		var d demande
		if rows.Scan(&d.id, &d.canal) == nil {
			ds = append(ds, d)
		}
	}
	_ = rows.Close()
	for _, d := range ds {
		if fait, deja := p.testsFaits[d.id]; deja { // déjà envoyé : seul le résultat reste à écrire
			p.noterTest(ctx, d.id, fait)
			continue
		}
		statut, msgErr := "ok", ""
		// « canal#type » : essai d'un modèle des messages (SPEC § 82),
		// avec les alertes d'exemple.
		canal, typ, essaiModele := strings.Cut(d.canal, "#")
		p.mu.Lock()
		e := p.etats[canal]
		ecarte := ""
		if e != nil && e.t == nil {
			ecarte = e.erreur // canal écarté : sa raison (réglage invalide)
		}
		l := i18n.Lire(p.reglages.Langue)
		p.mu.Unlock()
		if e == nil {
			statut, msgErr = "echec", "canal non configuré ou désactivé"
		} else if ecarte != "" {
			statut, msgErr = "echec", ecarte
		} else {
			t := p.opt.Maintenant()
			m := &Message{Le: t, Groupe: "test", Gravite: alertes.Info, Type: "test",
				Systeme: i18n.Tf(l, "🧪 Message de test de mirador-server (canal %s).", canal)}
			if essaiModele {
				m = MessageExempleL(l, typ, t)
				m.Groupe = "test"
			}
			if !p.envoyerA(ctx, canal, m) {
				statut, msgErr = "echec", "envoi refusé (voir la commande envois)"
			} else {
				p.noter(ctx, canal, nil, false) // un envoi passe : le canal peut être revenu
			}
		}
		p.noterTest(ctx, d.id, resultatTest{ms(p.opt.Maintenant()), statut, msgErr})
	}
}

// resultatTest : résultat d'un test de canal.
type resultatTest struct {
	le             int64
	statut, erreur string
}

// noterTest écrit le résultat d'un test. Base qui refuse l'écriture (disque
// plein) : le résultat est gardé en mémoire ; avant, le même message de test
// repartait toutes les 5 s (SPEC § 625).
func (p *Postier) noterTest(ctx context.Context, id int64, r resultatTest) {
	if _, err := p.opt.DB.ExecContext(ctx, `UPDATE tests_canaux SET fait_le = ?, statut = ?, erreur = ? WHERE id = ?`,
		r.le, r.statut, r.erreur, id); err != nil {
		if p.testsFaits == nil {
			p.testsFaits = map[int64]resultatTest{}
		}
		p.testsFaits[id] = r // borné : 5 demandes lues par tour, toujours les mêmes
		return
	}
	delete(p.testsFaits, id)
}

// battre : heartbeat externe (HetrixTools), seulement si les règles ont été
// évaluées sans panne du stockage depuis moins de 3 intervalles.
func (p *Postier) battre(ctx context.Context, t time.Time) {
	p.mu.Lock()
	h := p.reglages.Canaux.Heartbeat
	client := p.hbClient
	du := h != nil && h.Actif && h.URL != "" && t.Sub(p.hbLe) >= time.Duration(h.Intervalle)
	p.mu.Unlock()
	if !du {
		return
	}
	iv := time.Duration(h.Intervalle)
	p.mu.Lock()
	p.hbLe = t
	p.mu.Unlock()
	if ok := p.opt.DerniereEvaluationOK(); t.Sub(ok) > 3*max(iv, time.Minute) {
		p.mu.Lock()
		p.hbErreur = "suspendu : les règles ne sont plus évaluées (stockage en panne ?)"
		p.mu.Unlock()
		p.opt.Journal.Warn("heartbeat suspendu : évaluation des règles en échec", "derniere_ok", ok)
		return
	}
	// Revue du 29/11 (S3) : les règles s'évaluent encore (lecture), mais
	// plus rien n'est écrit (disque plein…) : le service externe doit le voir.
	if p.opt.PanneStockage != nil {
		if raison := p.opt.PanneStockage(t); raison != "" {
			p.mu.Lock()
			p.hbErreur = "suspendu : " + raison
			p.mu.Unlock()
			p.opt.Journal.Warn("heartbeat suspendu : stockage en panne", "raison", raison)
			return
		}
	}
	url, err := secrets.Dechiffrer(p.opt.Cle, usageHeartbeat, h.URL)
	if err == nil {
		err = appelerHeartbeat(ctx, client, url)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.hbErreur = err.Error()
		p.opt.Journal.Warn("heartbeat en échec", "erreur", err)
		return
	}
	p.hbOK, p.hbErreur = t, ""
}

// TesterHeartbeat : appel immédiat de l'adresse enregistrée (bouton
// « Tester » de l'interface). Le service reçoit un « vivant » de plus.
func (p *Postier) TesterHeartbeat(ctx context.Context) error {
	p.mu.Lock()
	h, client := p.reglages.Canaux.Heartbeat, p.hbClient
	p.mu.Unlock()
	if h == nil || h.URL == "" || client == nil {
		return errors.New("heartbeat : aucune adresse enregistrée (enregistrer d'abord)")
	}
	url, err := secrets.Dechiffrer(p.opt.Cle, usageHeartbeat, h.URL)
	if err != nil {
		return err
	}
	return appelerHeartbeat(ctx, client, url)
}

func appelerHeartbeat(ctx context.Context, client *http.Client, url string) error {
	ctx, annuler := context.WithTimeout(ctx, 10*time.Second)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errors.New("heartbeat : adresse invalide")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("heartbeat : %w", sansSecret(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("heartbeat : HTTP %d", resp.StatusCode)
	}
	return nil
}

// Etat : état de chaque canal et du heartbeat.
func (p *Postier) Etat() (canaux []EtatCanal, hbOK time.Time, hbErreur string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.reglages.Canaux
	for nom, e := range p.etats {
		canaux = append(canaux, EtatCanal{Nom: nom, Role: roleCanal(c, nom), EnPanne: e.enPanne, Depuis: e.depuis, Verifie: e.verifieLe, Erreur: e.erreur})
	}
	sort.Slice(canaux, func(i, j int) bool { return canaux[i].Nom < canaux[j].Nom })
	return canaux, p.hbOK, p.hbErreur
}

// DemanderTest dépose une demande de test (commande) ; le serveur en marche
// l'exécute à son prochain tour (5 s). Renvoie le numéro de la demande.
func DemanderTest(ctx context.Context, db *sql.DB, canal string, t time.Time) (int64, error) {
	if !slices.Contains(nomsCanaux(), canal) {
		return 0, fmt.Errorf("canal %q inconnu", canal)
	}
	res, err := db.ExecContext(ctx, `INSERT INTO tests_canaux(canal, demande_le) VALUES (?, ?)`, canal, ms(t))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DemanderEssaiModele : essai d'un type de modèle sur un canal, avec les
// alertes d'exemple (SPEC § 82).
func DemanderEssaiModele(ctx context.Context, db *sql.DB, canal, typ string, t time.Time) (int64, error) {
	connu := false
	for _, x := range TypesModele {
		connu = connu || x[0] == typ
	}
	if !connu || !slices.Contains(nomsCanaux(), canal) {
		return 0, fmt.Errorf("essai : canal %q ou type %q inconnu", canal, typ)
	}
	res, err := db.ExecContext(ctx, `INSERT INTO tests_canaux(canal, demande_le) VALUES (?, ?)`, canal+"#"+typ, ms(t))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ResultatTest : statut ("" = pas encore fait) et erreur d'une demande de test.
func ResultatTest(ctx context.Context, db *sql.DB, id int64) (statut, erreur string, err error) {
	err = db.QueryRowContext(ctx, `SELECT statut, erreur FROM tests_canaux WHERE id = ?`, id).Scan(&statut, &erreur)
	return statut, erreur, err
}

// delaiEnvoi : 30 s par envoi, plus pour un canal qui attend une
// confirmation (Olvid).
func delaiEnvoi(c Canal) time.Duration {
	if d, ok := c.(interface{ DelaiEnvoi() time.Duration }); ok {
		return d.DelaiEnvoi()
	}
	return 30 * time.Second
}

// mise : options de mise en forme d'un envoi sur un canal (modèles des
// messages compris, SPEC § 82).
func (r Reglages) mise(loc *time.Location, canal string) Mise {
	return Mise{Fuseau: loc, Lien: r.Lien, Modeles: r.Modeles, Canal: canal, Langue: i18n.Lire(r.Langue)}
}
