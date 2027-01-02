// SPDX-License-Identifier: GPL-3.0-or-later

// Package flotte : ce que le serveur offre aux machines en plus de la
// réception des données (SPEC.md § 16.7) :
//
//   - enrôlement (jeton à usage unique → « en attente » → approbation → token) ;
//   - configuration à distance (valeurs typées, ETag) ;
//   - battement (« je suis vivant », version, état d'une mise à jour) ;
//   - mise à jour : version assignée, manifeste signé, binaire.
//
// Rien n'est jamais poussé vers une machine : c'est toujours elle qui demande.
// Le serveur ne signe rien : il ne fait que distribuer ce que mirador-release a
// signé sur le poste de l'utilisateur.
package flotte

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mirador-stack/internal/server/direct"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/ingestion"
)

// Options de la flotte.
type Options struct {
	DB              *sql.DB
	Ingestion       *ingestion.Ingestion // vérification des tokens, débits
	DossierVersions string               // binaires publiés de l'agent
	DossierAgent    string               // binaires embarqués dans l'image (défaut DossierAgentEmbarque)
	Journal         *slog.Logger
	Maintenant      func() time.Time
	// Cle : clé du serveur ; déchiffre les mots de passe SNMP des collecteurs
	// au moment de leur envoyer la configuration (SPEC § 23.15).
	Cle []byte
	// Direct : relevés « en direct » des pages des machines (SPEC § 97) ;
	// nil : pas de direct.
	Direct *direct.Hub
	// ReveilAlertes : évalue les règles d'alerte tout de suite (panne vue
	// par un agent, SPEC § 98) ; nil : rien.
	ReveilAlertes func()
	// Topologie : le module « Schéma réseau » est actif ; les collecteurs
	// relèvent alors LLDP, CDP et la table des MAC de leurs équipements
	// SNMP (SPEC § 214.6). nil : jamais.
	Topologie func() bool
	// Pays : recherche du pays d'une adresse (classements horaires du
	// trafic web, SPEC § 219 lot 3) ; renvoie nil si la GeoIP est coupée.
	// nil : jamais de pays.
	Pays func() func(netip.Addr) string
	// Fuseau : fuseau de l'interface (jours des cumuls du trafic web) ;
	// nil : celui de la machine.
	Fuseau func() *time.Location
	// ApresSSH : connexion SSH réussie enregistrée ; ApresAttaquesWeb :
	// requêtes d'attaque vues par l'agent (SPEC § 352 et 355). nil : rien.
	ApresSSH         func(ctx context.Context, machine string, e protocole.EvenementAgent, t time.Time)
	ApresAttaquesWeb func(machine string, l []protocole.AttaqueWeb, t time.Time)
	// ApresPanne : panne d'une machine enregistrée ; ApresDemande : machine
	// neuve en attente d'approbation (SPEC § 524). nil : rien.
	ApresPanne   func(machine string)
	ApresDemande func()
}

// Flotte : points d'entrée des machines (hors métriques et logs).
type Flotte struct {
	opt Options

	demandes *ingestion.Limiteur // enrôlement : demandes par IP
	echecs   *ingestion.Limiteur // enrôlement : jetons faux par IP

	mu         sync.Mutex
	battements map[int64]battement // écrits en base une fois par minute
	connus     map[int64]string    // dernier état écrit (version, démarrage, essai, échec…)
	pannes     limitePannes        // pannes vues par les agents, par minute (SPEC § 98)
}

type battement struct {
	le        int64
	b         protocole.Battement
	capacites string // en-tête X-Mirador-Capacites (vide : ancien agent)
	echange   string // en-tête X-Mirador-Echange (vide : ancien agent, ou sans HTTPS)
	cleDouble string // en-tête X-Mirador-Cle-Double (vide : ancien agent)
}

// Nouvelle prépare la flotte.
func Nouvelle(opt Options) *Flotte {
	if opt.Journal == nil {
		opt.Journal = slog.New(slog.DiscardHandler)
	}
	if opt.Maintenant == nil {
		opt.Maintenant = heuresure.Maintenant
	}
	return &Flotte{
		opt: opt,
		// Un agent en attente redemande toutes les 30 s ; plusieurs machines
		// peuvent s'enrôler en même temps derrière un même NAT.
		demandes:   ingestion.NouveauLimiteur(1, 20, 10_000),
		echecs:     ingestion.NouveauLimiteur(0.1, 10, 10_000),
		battements: make(map[int64]battement),
		connus:     make(map[int64]string),
	}
}

// Routes ajoute les points d'entrée au routeur des agents.
func (f *Flotte) Routes(m *http.ServeMux) {
	m.HandleFunc("POST "+protocole.CheminEnrolement, f.enroler)
	m.HandleFunc("GET "+protocole.CheminConfig, f.config)
	m.HandleFunc("POST "+protocole.CheminBattement, f.battre)
	m.HandleFunc("GET "+protocole.CheminMaj, f.maj)
	m.HandleFunc("GET "+protocole.CheminBinaire, f.binaire)
	m.HandleFunc("GET "+protocole.CheminInstallation, f.scriptInstallation)
	m.HandleFunc("GET "+protocole.CheminInstallationCollecteur, f.scriptInstallationCollecteur)
	m.HandleFunc("GET "+protocole.CheminInstallationWindows, f.scriptInstallationWindows)
	m.HandleFunc("GET "+protocole.CheminInstallationFreeBSD, f.scriptInstallationFreeBSD)
	m.HandleFunc("GET "+protocole.CheminInstallationBinaire, f.binaireAInstaller)
	m.HandleFunc("GET "+protocole.CheminInstallationSignatures, f.signaturesAInstaller)
	m.HandleFunc("GET "+protocole.CheminCles, f.cles)
	m.HandleFunc("POST "+protocole.CheminDirect, f.recevoirDirect)
	m.HandleFunc("POST "+protocole.CheminEvenement, f.recevoirEvenement)
	m.HandleFunc("POST "+protocole.CheminCoupures, f.recevoirCoupures)
	m.HandleFunc("POST "+protocole.CheminMarche, f.recevoirMarche)
	m.HandleFunc("POST "+protocole.CheminTraficWebHeure, f.recevoirHeuresWeb)
	m.HandleFunc("POST "+protocole.CheminAttaquesWeb, f.recevoirAttaquesWeb)     // requêtes d'attaque (SPEC § 355)
	m.HandleFunc("POST "+protocole.CheminTraficWebErreurs, f.recevoirErreursWeb) // 5xx gardées 24 h (SPEC § 219.17)
	m.HandleFunc("POST "+protocole.CheminToken, f.renouvelerToken)
}

// Boucle : écrit les battements en base une fois par minute, et à l'arrêt.
func (f *Flotte) Boucle(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	prochainNettoyage := time.Now().Add(2 * time.Minute) // au démarrage, puis chaque jour
	prochainMenage := time.Now().Add(time.Hour)
	for {
		select {
		case <-ctx.Done():
			fin, annuler := context.WithTimeout(context.Background(), 5*time.Second)
			defer annuler()
			if err := f.EcrireBattements(fin); err != nil {
				f.opt.Journal.Error("écriture des battements", "erreur", err)
			}
			return
		case <-t.C:
			if err := f.EcrireBattements(ctx); err != nil {
				f.opt.Journal.Error("écriture des battements", "erreur", err)
			}
			if time.Now().After(prochainMenage) {
				prochainMenage = time.Now().Add(time.Hour)
				f.oublierMachines(ctx, f.opt.Maintenant())
			}
			if time.Now().After(prochainNettoyage) && f.opt.DossierVersions != "" {
				prochainNettoyage = time.Now().Add(24 * time.Hour)
				faites, err := NettoyerVersions(ctx, f.opt.DB, f.opt.DossierVersions, "systeme", f.opt.Maintenant())
				if err != nil {
					f.opt.Journal.Warn("nettoyage des versions de l'agent", "erreur", err)
				}
				if len(faites) > 0 {
					f.opt.Journal.Info("versions de l'agent supprimées (inutiles, réimportables)", "versions", faites)
				}
			}
		}
	}
}

// oublierMachines : retire de la mémoire les machines supprimées, les
// demandes « Actualiser » de plus d'un jour et les essais de sondes
// périmés (relecture du 21/11). Une erreur de lecture ne retire rien.
func (f *Flotte) oublierMachines(ctx context.Context, t time.Time) {
	rows, err := f.opt.DB.QueryContext(ctx, `SELECT id FROM machines`)
	if err != nil {
		return
	}
	ids := map[int64]bool{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids[id] = true
		}
	}
	_ = rows.Close() // lecture seule
	if rows.Err() != nil {
		return
	}
	f.mu.Lock()
	for id := range f.connus {
		if !ids[id] {
			delete(f.connus, id)
		}
	}
	f.mu.Unlock()
	actualisations.mu.Lock()
	for id, n := range actualisations.m {
		if !ids[id] || n < t.Add(-24*time.Hour).UnixNano() {
			delete(actualisations.m, id)
		}
	}
	actualisations.mu.Unlock()
	demandesEssai.mu.Lock()
	limite := t.Add(-garderEssai).UnixNano()
	for id, parNom := range demandesEssai.m {
		for nom, n := range parNom {
			if n < limite {
				delete(parNom, nom)
			}
		}
		if !ids[id] || len(parNom) == 0 {
			delete(demandesEssai.m, id)
		}
	}
	demandesEssai.mu.Unlock()
}

// --- Aides HTTP --------------------------------------------------------------------

func repondreJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func erreur(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n") // #nosec G705 -- texte brut (nosniff), messages fixes
}

// lireJSON lit un petit document JSON, champs inconnus refusés.
func lireJSON(r *http.Request, v any) error {
	return lireJSONTaille(r, v, protocole.TailleMaxDemande)
}

// lireJSONTaille : comme lireJSON, avec une autre taille maximale (relevé
// du direct avec le trafic web).
func lireJSONTaille(r *http.Request, v any, max int) error {
	brut, err := io.ReadAll(io.LimitReader(r.Body, int64(max)+1))
	if err != nil {
		return err
	}
	if len(brut) > max {
		return errors.New("demande trop grosse")
	}
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("contenu en trop")
	}
	return nil
}

// audit écrit une ligne du journal d'audit (jamais de secret).
func audit(ctx context.Context, x interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, le int64, qui, action, objet, avant, apres, adresse string) error {
	_, err := x.ExecContext(ctx, `INSERT INTO audit(le, qui, action, objet, avant, apres, adresse) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		le, qui, action, objet, avant, apres, adresse)
	return err
}
