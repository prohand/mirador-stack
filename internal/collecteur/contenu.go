// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"mirador-stack/internal/atomique"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/anciens"
	"mirador-stack/internal/gardien"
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
// Une sonde en pause n'est plus envoyée par le serveur (SPEC § 244) : son
// motif déjà accepté reste en mémoire 30 jours (paquet anciens), et elle
// repart tout de suite à la reprise.
//
// Coût : un petit fichier JSON (1 000 sondes en service et 1 000 anciennes
// au plus), relu au démarrage, réécrit seulement quand il change.

// DelaiContenu : délai minimal entre deux changements de motif.
const DelaiContenu = time.Hour

// motifSonde : ce que la sonde cherche dans la réponse.
//
// Question (sonde DNS avec adresse attendue) : revue du 17/12. Le nom
// demandé fait partie de la question posée à l'oracle (« ce nom donne-t-il
// cette adresse ? ») : avant, un serveur compromis changeait seulement la
// Question à chaque configuration, sans délai. omitempty : un fichier
// d'état écrit avant reste lisible (voir memeMotif).
type motifSonde struct {
	Contenu string `json:"contenu,omitempty"`
	// ContenuInterdit (SPEC § 244) : même oracle que Contenu (« la page
	// contient-elle ce texte ? »), donc même délai. omitempty : un fichier
	// d'état écrit avant reste le même motif.
	ContenuInterdit string `json:"contenu_interdit,omitempty"`
	ChampJSON       string `json:"champ_json,omitempty"`
	ValeurJSON      string `json:"valeur_json,omitempty"`
	Question        string `json:"question,omitempty"`
}

func motifDe(s essais.Sonde) motifSonde {
	m := motifSonde{Contenu: s.Contenu, ContenuInterdit: s.ContenuInterdit, ChampJSON: s.ChampJSON, ValeurJSON: s.ValeurJSON}
	if m != (motifSonde{}) {
		// Le nom demandé ne compte que pour une sonde qui regarde la
		// réponse : une sonde DNS sans adresse attendue n'est pas gardée.
		m.Question = s.Question
	}
	return m
}

// avecMotif : la sonde regarde-t-elle le contenu de la réponse ?
func avecMotif(s essais.Sonde) bool { return motifDe(s) != motifSonde{} }

// memeMotif : ancien (gardé sur disque) et nouveau sont-ils le même motif ?
// Un état écrit avant la revue du 17/12 n'a pas de Question : ce motif-là
// est repris tel quel une fois (pas compté comme un changement), puis la
// Question est enregistrée.
func memeMotif(ancien, nouveau motifSonde) bool {
	if ancien.Question == "" {
		nouveau.Question = ""
	}
	return ancien == nouveau
}

// remettreMotif : la sonde garde le motif m (ancien, ou celui de la
// première de deux sondes en double).
func remettreMotif(s *essais.Sonde, m motifSonde) {
	s.Contenu, s.ContenuInterdit, s.ChampJSON, s.ValeurJSON = m.Contenu, m.ContenuInterdit, m.ChampJSON, m.ValeurJSON
	if m.Question != "" {
		s.Question = m.Question
	}
}

// etatContenu : motifs acceptés et date du dernier changement accepté.
type etatContenu struct {
	Le      int64                 `json:"le"` // secondes Unix
	Valeurs map[string]motifSonde `json:"valeurs"`
	// Anciens : motifs acceptés de sondes qui ne sont plus demandées
	// (pause, retrait). Voir aRetenir.
	Anciens map[string]anciens.Garde[motifSonde] `json:"anciens,omitempty"`
}

// aRetenir : motifs en service qui pourront revenir sans attendre. Un motif
// DNS sans Question (état écrit avant la revue du 17/12) est laissé de
// côté : memeMotif l'accepte avec n'importe quelle Question, il ne doit pas
// pouvoir servir des jours après.
func aRetenir(valeurs map[string]motifSonde) map[string]motifSonde {
	out := make(map[string]motifSonde, len(valeurs))
	for cle, m := range valeurs {
		if m.Question != "" || !strings.HasPrefix(cle, "dns|") {
			out[cle] = m
		}
	}
	return out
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
//
// Revue du 16/12, SPEC § 230 : chaque motif nouveau ou changé compte pour
// un changement. Avant, tous les motifs changés dans la même configuration
// passaient d'un coup à la fin du délai : un serveur compromis pouvait
// poser jusqu'à 1 000 questions par heure (une par sonde) au lieu d'une.
// Maintenant, un seul motif nouveau ou changé est accepté par heure, dans
// l'ordre de la liste ; les autres attendent leur tour (l'ancien motif
// reste en service, une sonde nouvelle attend). Seule exception : la toute
// première fois (aucun changement encore accepté sur ce collecteur), tout
// est accepté d'un coup (installation). Même règle que l'agent
// (internal/agent/checks/contient.go).
func filtrerContenu(recues []essais.Sonde, etat etatContenu, maintenant time.Time) (eff []essais.Sonde, actifs []bool, nouvel etatContenu, revoir time.Time) {
	eff = append([]essais.Sonde(nil), recues...)
	actifs = make([]bool, len(recues))
	for i := range actifs {
		actifs[i] = true
	}
	premier := etat.Le == 0
	// Horloge revenue en arrière (date future) : délai compté comme passé.
	ecart := maintenant.Sub(time.Unix(etat.Le, 0))
	permis := premier || ecart >= DelaiContenu || ecart < 0 // un changement peut passer
	nouvel = etatContenu{Le: etat.Le, Valeurs: map[string]motifSonde{}}
	connus := anciens.Connus(etat.Valeurs, etat.Anciens, maintenant)
	enAttente := false
	for i, s := range recues {
		if !avecMotif(s) {
			continue
		}
		cle := cleContenu(s)
		if m, deja := nouvel.Valeurs[cle]; deja {
			// Même sonde en double : la première décide (pas de question en plus).
			remettreMotif(&eff[i], m)
			continue
		}
		ancien, connu := connus[cle]
		switch {
		case connu && memeMotif(ancien, motifDe(s)):
			// rien de changé
		case permis:
			// Changement accepté : il compte pour toute l'heure qui suit.
			nouvel.Le = maintenant.Unix()
			permis = premier
		case connu && (ancien.Question != "" || motifDe(s).Question == ""):
			remettreMotif(&eff[i], ancien)
			enAttente = true
		default:
			// Sonde nouvelle, ou sonde DNS changée dont l'ancien motif (état
			// écrit avant la revue du 17/12) n'a pas de Question : l'ancien
			// motif ne peut pas être remis en entier, elle attend.
			actifs[i] = false // sonde nouvelle : elle attend
			enAttente = true
			continue
		}
		nouvel.Valeurs[cle] = motifDe(eff[i])
	}
	nouvel.Anciens = anciens.Suite(etat.Anciens, aRetenir(etat.Valeurs), nouvel.Valeurs, maintenant, essais.MaxSondes)
	if enAttente {
		revoir = time.Unix(nouvel.Le, 0).Add(DelaiContenu)
	}
	return eff, actifs, nouvel, revoir
}

// lireEtatContenu : état gardé (vide s'il manque ou s'il est illisible).
func lireEtatContenu(chemin string) etatContenu {
	var e etatContenu
	if b, err := os.ReadFile(chemin); err == nil { // #nosec G304 -- chemin fixé par le collecteur (dossier de la configuration distante)
		_ = json.Unmarshal(b, &e)
	}
	return e
}

// ecrireEtatContenu : écriture atomique avec fsync (0600, paquet atomique).
func ecrireEtatContenu(chemin string, e etatContenu) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomique.Ecrire(chemin, b, 0o600)
}

// GardeContenu : réglages locaux de la garde.
type GardeContenu struct {
	SansContenu bool   // MIRADOR_CHECKS_CONTIENT=non
	Fichier     string // état du délai ("" : pas de délai)
	Dossier     string // état des sondes, essais ratés de suite ("" : en mémoire)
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
	if nouvel.Le != etat.Le || !maps.Equal(nouvel.Valeurs, etat.Valeurs) || !maps.Equal(nouvel.Anciens, etat.Anciens) {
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
	// Essais ratés de suite : gardés à côté de la garde du contenu (SPEC § 274).
	fichier := ""
	if g.Dossier != "" {
		fichier = filepath.Join(g.Dossier, "sondes-suites.json")
	}
	suites := essais.OuvrirSuites(fichier, time.Now())
	for {
		eff, revoir := g.appliquer(recues, time.Now())
		ctxS, arreter := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for _, s := range eff {
			wg.Add(1)
			go func() {
				defer wg.Done()
				gardien.Lancer(ctxS, "sonde : "+s.Nom, func(ctxS context.Context) {
					o := OptionsSonde(decl.Canal(s.Nom))
					o.Suites = suites
					// Chemin réseau tracé quand la sonde tombe en échec (SPEC § 248.8).
					o.Tracer = func(s essais.Sonde, tr essais.Trace) { envoyer(LotTrace(s, tr, time.Now())) }
					essais.Tourner(ctxS, s, o, func(s essais.Sonde, r essais.Resultat) {
						envoyer(LotSonde(s, r, time.Now()))
					})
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
