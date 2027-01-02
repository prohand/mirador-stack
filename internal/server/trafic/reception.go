// SPDX-License-Identifier: GPL-3.0-or-later

package trafic

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/ingestion"
)

// Réception des résumés (POST protocole.CheminTrafic), dans l'ordre :
//
//  1. accueil commun des agents (places, débit par IP et par machine,
//     token, adresses autorisées) : ingestion.AccueillirLeger ;
//  2. machine de type collecteur seulement (403 sinon) ;
//  3. corps borné (MaxTaillePosteTrafic), JSON strict, Valider() ;
//  4. début de fenêtre ni dans le futur (> 2 min) ni plus vieux que 24 h ;
//  5. exportateur = équipement rattaché à CE collecteur (403 sinon) ;
//  6. écriture (une fenêtre renvoyée remplace la précédente).
//
// Rien du contenu (adresses, services) n'est jamais écrit dans le journal.

// Recepteur : point d'entrée des collecteurs.
type Recepteur struct {
	Ingestion  *ingestion.Ingestion
	Magasin    *Magasin
	Journal    *slog.Logger
	Maintenant func() time.Time

	// Compteurs (tests, métriques internes) : résumés rangés, refusés.
	Recus, Refuses atomic.Uint64
}

// Routes ajoute le point d'entrée au routeur des agents.
func (r *Recepteur) Routes(m *http.ServeMux) {
	m.HandleFunc("POST "+protocole.CheminTrafic, r.recevoir)
}

func (r *Recepteur) maintenant() time.Time {
	if r.Maintenant != nil {
		return r.Maintenant()
	}
	return heuresure.Maintenant()
}

// refuser : réponse courte, en texte, sans détail interne.
func (r *Recepteur) refuser(w http.ResponseWriter, code int, msg string) {
	r.Refuses.Add(1)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n") // #nosec G705 -- texte brut (nosniff), messages fixes
}

func (r *Recepteur) recevoir(w http.ResponseWriter, req *http.Request) {
	m, liberer, ok := r.Ingestion.AccueillirLeger(w, req)
	if !ok {
		return
	}
	defer liberer()
	if m.Type != "collecteur" {
		r.refuser(w, http.StatusForbidden, "réservé aux collecteurs")
		return
	}
	brut, err := io.ReadAll(io.LimitReader(req.Body, protocole.MaxTaillePosteTrafic+1))
	if err != nil {
		r.refuser(w, http.StatusBadRequest, "corps illisible")
		return
	}
	if len(brut) > protocole.MaxTaillePosteTrafic {
		r.refuser(w, http.StatusRequestEntityTooLarge, "résumé trop gros")
		return
	}
	var res protocole.TraficResume
	if err := lireStrict(brut, &res); err != nil {
		r.refuser(w, http.StatusBadRequest, "résumé illisible")
		return
	}
	if err := res.Valider(); err != nil {
		r.refuser(w, http.StatusBadRequest, "résumé invalide")
		return
	}
	if err := VerifierHeure(&res, r.maintenant()); err != nil {
		r.refuser(w, http.StatusBadRequest, "fenêtre trop vieille ou dans le futur")
		return
	}
	id, rattache, err := r.Magasin.Exportateur(req.Context(), m.ID, res.Exportateur)
	if err != nil {
		r.Journal.Error("trafic : lecture des équipements du collecteur", "collecteur", m.Nom, "erreur", err)
		r.refuser(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	if !rattache {
		// Le nom de l'exportateur vient du collecteur : il n'est pas écrit
		// dans le journal (texte libre venu du réseau).
		r.Journal.Warn("trafic : exportateur non rattaché à ce collecteur (à rattacher dans sa fiche)", "collecteur", m.Nom)
		r.refuser(w, http.StatusForbidden, "exportateur non rattaché à ce collecteur")
		return
	}
	if err := r.Magasin.Enregistrer(req.Context(), id, &res); err != nil {
		r.Journal.Error("trafic : écriture", "collecteur", m.Nom, "erreur", err)
		r.refuser(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	r.Recus.Add(1)
	w.WriteHeader(http.StatusNoContent)
}

// lireStrict : un seul document JSON, champs inconnus refusés.
func lireStrict(brut []byte, v any) error {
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
