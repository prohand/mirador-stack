// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
	essais "mirador-stack/internal/sondes"
)

// Garde du contenu attendu des sondes de services du collecteur (SPEC
// § 181, revue du 10/12 ; même règle que le « contient » des checks de
// l'agent, revue du 28/11, M4, internal/agent/checks/contient.go).
//
// Une sonde HTTP avec « contenu », « champ JSON » (et « valeur JSON »), ou
// une sonde DNS avec « contenu » (adresse attendue), répond oui ou non. Un
// serveur compromis pourrait s'en servir comme d'un oracle et lire une
// page (ou une zone DNS) du LAN morceau par morceau en changeant le motif
// à chaque configuration. Deux garde-fous, décidés sur le collecteur :
//   - « MIRADOR_CHECKS_CONTIENT=non » dans le fichier local du collecteur
//     (fichier de root, même réglage que l'agent) : ces sondes ne sont
//     jamais faites ;
//   - sinon, un motif nouveau ou changé n'est pris en compte qu'une heure
//     au moins après le précédent changement accepté (l'ancien motif reste
//     en service en attendant ; une sonde nouvelle attend). L'état est
//     gardé sur disque : le collecteur redémarre à chaque configuration
//     reçue.
//
// Coût : un petit fichier JSON (1 000 sondes au plus), relu au démarrage,
// réécrit seulement quand un changement est accepté.

// DelaiContenu : délai minimal entre deux changements de motif.
const DelaiContenu = time.Hour

// motifSonde : ce que la sonde cherche dans la réponse.
type motifSonde struct {
	Contenu    string `json:"contenu,omitempty"`
	ChampJSON  string `json:"champ_json,omitempty"`
	ValeurJSON string `json:"valeur_json,omitempty"`
}

func motifDe(s essais.Sonde) motifSonde {
	return motifSonde{Contenu: s.Contenu, ChampJSON: s.ChampJSON, ValeurJSON: s.ValeurJSON}
}

// avecMotif : la sonde regarde-t-elle le contenu de la réponse ?
func avecMotif(s essais.Sonde) bool { return motifDe(s) != motifSonde{} }

// etatContenu : motifs acceptés et date du dernier changement accepté.
type etatContenu struct {
	Le      int64                 `json:"le"` // secondes Unix
	Valeurs map[string]motifSonde `json:"valeurs"`
}

// cleContenu : une sonde (changer de cible ou de type compte comme un
// changement).
func cleContenu(s essais.Sonde) string { return s.Type + "|" + s.Nom + "|" + s.Cible }

// FichierContenu : fichier d'état, à côté de la configuration distante
// ("" sans elle : configuration locale seule, pas de délai).
func FichierContenu(fichierConfigDistante string) string {
	if fichierConfigDistante == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(fichierConfigDistante), "sondes-contenu.json")
}

// filtrerContenu : sondes à faire. eff a la longueur de recues ; actifs[i]
// faux : sonde mise de côté. revoir : heure où un changement en attente
// pourra être accepté (zéro : rien en attente).
func filtrerContenu(recues []essais.Sonde, etat etatContenu, maintenant time.Time) (eff []essais.Sonde, actifs []bool, nouvel etatContenu, revoir time.Time) {
	eff = append([]essais.Sonde(nil), recues...)
	actifs = make([]bool, len(recues))
	courants := map[string]motifSonde{}
	change := false
	for i, s := range recues {
		actifs[i] = true
		if !avecMotif(s) {
			continue
		}
		courants[cleContenu(s)] = motifDe(s)
		ancien, connu := etat.Valeurs[cleContenu(s)]
		change = change || !connu || ancien != motifDe(s)
	}
	// Horloge revenue en arrière (date future) : délai compté comme passé.
	ecart := maintenant.Sub(time.Unix(etat.Le, 0))
	if !change || ecart >= DelaiContenu || ecart < 0 {
		nouvel = etatContenu{Le: etat.Le, Valeurs: courants}
		if change {
			nouvel.Le = maintenant.Unix()
		}
		return eff, actifs, nouvel, time.Time{}
	}
	// Changement trop tôt : motifs déjà acceptés gardés, nouveaux mis de côté.
	nouvel = etatContenu{Le: etat.Le, Valeurs: map[string]motifSonde{}}
	for i, s := range recues {
		if !avecMotif(s) {
			continue
		}
		ancien, connu := etat.Valeurs[cleContenu(s)]
		if !connu {
			actifs[i] = false // sonde nouvelle : elle attend
			continue
		}
		eff[i].Contenu, eff[i].ChampJSON, eff[i].ValeurJSON = ancien.Contenu, ancien.ChampJSON, ancien.ValeurJSON
		nouvel.Valeurs[cleContenu(s)] = ancien
	}
	return eff, actifs, nouvel, time.Unix(etat.Le, 0).Add(DelaiContenu)
}

// lireEtatContenu : état gardé (vide s'il manque ou s'il est illisible).
func lireEtatContenu(chemin string) etatContenu {
	var e etatContenu
	if b, err := os.ReadFile(chemin); err == nil { // #nosec G304 -- chemin fixé par le collecteur (dossier de la configuration distante)
		_ = json.Unmarshal(b, &e)
	}
	return e
}

// ecrireEtatContenu : écriture atomique (0600).
func ecrireEtatContenu(chemin string, e etatContenu) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(chemin), ".sondes-contenu-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), chemin)
}

// GardeContenu : réglages locaux de la garde.
type GardeContenu struct {
	SansContenu bool   // MIRADOR_CHECKS_CONTIENT=non
	Fichier     string // état du délai ("" : pas de délai)
	Journal     *slog.Logger
}

// appliquer : sondes à faire maintenant, et heure où revoir la liste
// (zéro : jamais).
func (g GardeContenu) appliquer(recues []essais.Sonde, maintenant time.Time) (eff []essais.Sonde, revoir time.Time) {
	if g.SansContenu {
		n := 0
		for _, s := range recues {
			if avecMotif(s) {
				n++
				continue
			}
			eff = append(eff, s)
		}
		if n > 0 && g.Journal != nil {
			g.Journal.Warn("sondes avec contenu attendu ignorées (MIRADOR_CHECKS_CONTIENT=non)", "nombre", n)
		}
		return eff, time.Time{}
	}
	if g.Fichier == "" {
		return recues, time.Time{}
	}
	etat := lireEtatContenu(g.Fichier)
	tous, actifs, nouvel, revoir := filtrerContenu(recues, etat, maintenant)
	if nouvel.Le != etat.Le || !maps.Equal(nouvel.Valeurs, etat.Valeurs) {
		if err := ecrireEtatContenu(g.Fichier, nouvel); err != nil && g.Journal != nil {
			g.Journal.Warn("sondes : état du contenu attendu non enregistré", "erreur", err)
		}
	}
	for i, s := range tous {
		if actifs[i] {
			eff = append(eff, s)
		}
	}
	if !revoir.IsZero() && g.Journal != nil {
		g.Journal.Warn("sondes : contenu attendu nouveau ou changé mis de côté (un changement par heure au plus)",
			"jusqu_a", revoir.Format(time.RFC3339))
	}
	return eff, revoir
}

// tournerServices : sondes de services (une tâche par sonde) après la
// garde du contenu ; liste revue à l'heure où un changement en attente
// devient permis (tâches arrêtées puis relancées).
func tournerServices(ctx context.Context, recues []essais.Sonde, g GardeContenu, envoyer func(*metrics.Batch), decl *Declencheurs) {
	for {
		eff, revoir := g.appliquer(recues, time.Now())
		ctxS, arreter := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for _, s := range eff {
			wg.Add(1)
			go func() {
				defer wg.Done()
				essais.Tourner(ctxS, s, OptionsSonde(decl.Canal(s.Nom)), func(s essais.Sonde, r essais.Resultat) {
					envoyer(LotSonde(s, r, time.Now()))
				})
			}()
		}
		if revoir.IsZero() {
			<-ctx.Done()
		} else {
			minuterie := time.NewTimer(time.Until(revoir) + time.Second)
			select {
			case <-ctx.Done():
			case <-minuterie.C:
			}
			minuterie.Stop()
		}
		arreter()
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
	}
}
