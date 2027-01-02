// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
	essais "mirador-stack/internal/sondes"
)

// Page « Sondes » (SPEC § 48, idée reprise de New Relic « synthetics ») :
// liste des sondes, dernier essai, temps de réponse sur 1 h, disponibilité
// sur 24 h ; ajout et retrait (administrateurs, code 2FA).
//
// Coût à l'ouverture : 6 requêtes (5 instantanées, 1 sur 1 h au pas de
// 1 min), quelques dizaines de séries.

// instanceServeur : nom des séries écrites par le serveur lui-même.
const instanceServeur = "mirador-server"

type ligneSonde struct {
	S                essais.Sonde
	Attendu          string // « code 200, contient … »
	Depuis           string // « serveur » ou nom du collecteur
	Etat, ClasseEtat string
	Courbe           template.HTML
	Dispo            string
	Probleme         bool
	SansDonnee       bool
	// Couleurs (retour du 19/11, SPEC § 70) : trait de la ligne (ok, lente,
	// echec), pastille du type, disponibilité (ok, attention, erreur).
	ClasseLigne string
	EnVue       bool // heures et bouton « Vérifier » sur la ligne : sonde à regarder ou pas encore essayée
	DispoClasse string
	// Frise : les 24 dernières heures, une case par heure (SPEC § 339).
	Frise template.HTML
	// Temps : « 12 ms » d'une sonde OK (téléphone : écrit en grand, sans « OK »).
	Temps      string
	Code       string // « Code 200 » sous l'état (HTTP)
	CodeClasse string // ok, info, attention, erreur
	DispoPct   int
	// Colonne « Cible » allégée (retour du 20/11, SPEC § 89) : adresse sans
	// « https:// » (cadenas à la place) et pastilles courtes.
	CibleCourte string
	HTTPS       bool
	Puces       []puceTache
	// Valeurs de tri (data-valeur, retour du 20/11) : état du plus grave au
	// meilleur, dernier temps de réponse (ms), disponibilité (%).
	TriEtat, TriDuree, TriDispo string
	// « Vérifier maintenant » (SPEC § 108) : possible, sinon pourquoi.
	Verifiable    bool
	PasVerifiable string
	// Heures du dernier essai et du prochain (retour du 12/12) :
	// « Dernier essai 14:32:05 », « Prochain vers 14:33:05 » ; vides
	// sans essai récent.
	Dernier, Prochain string
}

type donneesSondes struct {
	Lignes                    []ligneSonde
	EnEssai                   bool // juste après « Vérifier maintenant » (SPEC § 108)
	Total, OK, Echecs, Lentes int
	// Muettes : sans nouvelles (SPEC § 244) ; Pauses : en pause ;
	// SansEssai : pas encore essayées (SPEC § 249.12 : avant, comptées
	// nulle part et leur groupe disait « Tout va bien »).
	Muettes, Pauses, SansEssai int
	// PlusLente : la sonde au temps de réponse le plus long (retour du
	// 19/12, SPEC § 244 ; remplace la médiane, qui mélangeait ping et HTTPS).
	PlusLente *plusLente
	Depuis    []string // serveur + collecteurs (formulaire)
	Toutes    []string // machines approuvées (« Machine liée »)
	FiltreSur filtreSur
	// Grand parc (SPEC § 141) : recherche (nom, cible, machine) et « en
	// problème ». Les compteurs restent ceux de toutes les sondes.
	Q          string
	Probleme   bool
	NbProbleme int
	// Etat : tuile choisie (« ok », « echec », « lente ») : seules les
	// sondes dans cet état sont listées ; un 2e clic sur la tuile enlève
	// le filtre. Les compteurs ne changent pas.
	Etat   string
	Caches int // sondes masquées par la recherche ou le filtre
	// Etiquette : filtre « clé=valeur » (SPEC § 339) ; Puces : étiquettes
	// proposées (celles des sondes de la page et de leurs machines).
	Etiquette string
	Puces     []puceEtiquette
	// Decouverte : services trouvés sur le LAN (SPEC § 197), admin seulement.
	Decouverte *vueDecouverte
	// Beaucoup de sondes (retour du 12/12) : au-delà de SeuilGroupesSondes
	// sondes montrées, rangées par machine (ou par adresse visée si la
	// sonde n'a pas de machine) ; groupes sans problème repliés. Vue :
	// « machine » ou « liste » (choisie, sinon d'après le nombre).
	Groupes      []groupeSondes
	Vue          string
	VueAuto      bool // pas de choix : la page a décidé
	SeuilGroupes int
	HorsListe    int // vue liste : sondes au-delà de MaxLignesListe, non montrées
}

// MaxLignesListe : lignes de la vue « Liste » au plus (les autres :
// recherche ou vue par machine).
const MaxLignesListe = 250

// SeuilGroupesSondes : sondes montrées au-delà desquelles la page les
// range par machine.
const SeuilGroupesSondes = 30

// groupeSondes : sondes d'une machine (ou d'une adresse).
type groupeSondes struct {
	Titre   string
	Machine bool   // Titre est une machine du parc (lien vers sa fiche)
	Lien    string // page Sondes filtrée sur le groupe
	Lignes  []ligneSonde
	Total   int
	Echecs  int
	Lentes  int
	Muettes int // collecteur sans nouvelles : état inconnu
	// SansEssai : sondes du groupe pas encore essayées (SPEC § 249.12).
	SansEssai int
	Replie    bool // sans problème : fermé d'office (Lignes vide : un lien)
}

// Probleme : au moins une sonde en échec, sans nouvelles ou lente (mêmes
// cas que le filtre « en problème » de la page).
func (g groupeSondes) Probleme() bool { return g.Echecs > 0 || g.Muettes > 0 || g.Lentes > 0 }

// plusLente : tuile « La plus lente ».
type plusLente struct{ Nom, Duree string }

// ajoutSonde : panneau « + Ajouter une sonde » en haut de la page (retour du
// 19/11, SPEC § 69) : « Depuis une machine » (même bloc que la page machine)
// ou « À la main ».
type ajoutSonde struct {
	Machines []string          // machines avec agent (approuvées)
	Choisie  string            // machine choisie (?ajouter=NOM)
	Bloc     *vueSondesMachine // ses adresses et ports proposés
}

// cleSonde : séries d'une sonde (instance = depuis, sonde = nom).
func cleSonde(instance, nom string) string { return instance + "\x00" + nom }

func instanceDe(s essais.Sonde) string {
	if s.Depuis == essais.ServeurLocal {
		return instanceServeur
	}
	return s.Depuis
}

// fenetreSondes : dernière valeur d'une sonde lue sur 65 min (retour du
// 19/12, SPEC § 244). Une sonde peut être réglée jusqu'à 1 h entre deux
// essais ; avec les 5 min habituelles, une sonde à 10 min était « Pas
// encore d'essai » la moitié du temps.
const fenetreSondes = "65m"

// sondesLues : dernières valeurs des sondes, par cleSonde(instance, nom).
// Seules les séries de la sonde telle qu'elle est réglée comptent (même
// type, même cible) : une ancienne cible reste lisible 65 min et
// masquerait l'état actuel. Valeurs en plus de celles des séries :
//   - « age » : secondes depuis le dernier essai (lag) ;
//   - « dernier » : heure du dernier essai (secondes Unix) ;
//   - « erreur » : raison du dernier échec (la série la plus récente :
//     avant, une raison au hasard si deux erreurs dans les 5 min).
func (c *Console) sondesLues(ctx context.Context, t time.Time) map[string]map[string]alertes.Echantillon {
	out := map[string]map[string]alertes.Echantillon{}
	if c.lecteur == nil {
		return out
	}
	liste, err := flotte.LireSondes(ctx, c.db)
	if err != nil {
		return out
	}
	// Type et cible actuels de chaque sonde.
	reglees := make(map[string][2]string, len(liste))
	for _, s := range liste {
		reglees[cleSonde(instanceDe(s), s.Nom)] = [2]string{s.Type, s.Cible}
	}
	actuelle := func(e alertes.Echantillon) (string, bool) {
		k := cleSonde(e.Etiquettes.Get("instance"), e.Etiquettes.Get("sonde"))
		r, ok := reglees[k]
		// Séries sans type ni cible (anciennes sondes de certificats) : gardées.
		if !ok || (e.Etiquettes.Get("type") != "" && e.Etiquettes.Get("type") != r[0]) ||
			(e.Etiquettes.Get("cible") != "" && e.Etiquettes.Get("cible") != r[1]) {
			return "", false
		}
		return k, true
	}
	par := `(instance, sonde, type, cible)`
	derniere := func(nom string) string {
		return `max by ` + par + ` (last_over_time(` + nom + `[` + fenetreSondes + `]))`
	}
	for nom, expr := range map[string]string{
		"succes": derniere("mirador_sonde_succes"),
		"duree":  derniere("mirador_sonde_duree_secondes"),
		"lente":  derniere("mirador_sonde_lente"),
		"code":   derniere("mirador_sonde_code_http"),   // HTTP(S) : code reçu (retour du 19/11)
		"perte":  derniere("mirador_sonde_perte_ratio"), // ping (SPEC § 244)
		// Secondes depuis le dernier essai (horodatage du point, posé à la
		// fin de l'essai : collecteur.LotSonde) ; retour du 12/12.
		"age":    ageSondes(par),
		"echecs": derniere(essais.SerieEchecsSuite),
		// Fin du certificat du site (sondes HTTPS, SPEC § 89).
		"certif": derniere("mirador_sonde_certificat_fin_timestamp_seconds"),
		// Échange de clés post-quantique (sondes HTTPS, SPEC § 575).
		"pq": derniere("mirador_sonde_post_quantique"),
		// Autorité du certificat en P-256 (SPEC § 607).
		"p256": derniere("mirador_sonde_autorite_p256"),
	} {
		ech, err := c.instantParc(ctx, expr, t)
		if err != nil {
			continue
		}
		m := map[string]alertes.Echantillon{}
		for _, e := range ech {
			if k, ok := actuelle(e); ok {
				m[k] = e
			}
		}
		out[nom] = m
	}
	dernier := map[string]alertes.Echantillon{}
	for k, e := range out["age"] {
		dernier[k] = alertes.Echantillon{Etiquettes: e.Etiquettes, Valeur: float64(t.UnixMilli())/1000 - e.Valeur}
	}
	out["dernier"] = dernier
	// Raison : la série d'erreur la plus récente (plus petit lag).
	if ech, err := c.instantParc(ctx, `min by (instance, sonde, type, cible, erreur) (lag(mirador_sonde_erreur[`+fenetreSondes+`]))`, t); err == nil {
		m := map[string]alertes.Echantillon{}
		for _, e := range ech {
			if k, ok := actuelle(e); ok {
				if d, deja := m[k]; !deja || e.Valeur < d.Valeur {
					m[k] = e
				}
			}
		}
		out["erreur"] = m
	}
	// Dispo 24 h : moyenne de tous les points tant qu'ils tiennent sous
	// la limite des requêtes (500 000 points) ; au-delà (retour du 12/12,
	// jusqu'à 1 000 sondes : ~1,4 million de points), un point toutes les
	// N minutes (5 min pour 1 000 sondes : 288 000 points).
	if ech, err := c.instantParc(ctx, exprDispo24h(len(out["succes"])), t); err == nil {
		m := map[string]alertes.Echantillon{}
		for _, e := range ech {
			m[cleSonde(e.Etiquettes.Get("instance"), e.Etiquettes.Get("sonde"))] = e
		}
		out["dispo"] = m
	}
	return out
}

// pointsDispoMax : points lus au plus pour la dispo sur 24 h (sous
// alertes.LecteurPointsMax, avec de la marge).
const pointsDispoMax = 300_000

// exprDispo24h : requête de la dispo sur 24 h pour n sondes. Un essai par
// minute (intervalle par défaut), deux au plus (30 s) : 2 880 points par
// sonde et par jour au pire.
func exprDispo24h(n int) string {
	if n*2880 <= pointsDispoMax {
		return `avg by (instance, sonde) (avg_over_time(mirador_sonde_succes[24h]))`
	}
	pas := (n*1440 + pointsDispoMax - 1) / pointsDispoMax // minutes, arrondi au-dessus
	return fmt.Sprintf(`avg by (instance, sonde) (avg_over_time(mirador_sonde_succes[24h:%dm]))`, pas)
}

// ageSondes : secondes depuis le dernier essai. Lues sur les échecs de suite,
// envoyés à chaque essai : le succès manque après un essai de confirmation
// raté (SPEC § 523). Collecteur d'avant ce compteur : sur le succès.
func ageSondes(par string) string {
	age := func(nom string) string { return `min by ` + par + ` (lag(` + nom + `[` + fenetreSondes + `]))` }
	return age(essais.SerieEchecsSuite) + ` or ` + age("mirador_sonde_succes")
}

// nbSondesEnEchec : compteur du menu, comme la tuile « En échec » de la
// page (SPEC § 244) : dernier essai des 65 dernières minutes, sondes
// actives et cible actuelle seulement ; une sonde sans nouvelles n'est pas
// comptée. Une seconde requête seulement s'il y a des échecs.
func (c *Console) nbSondesEnEchec(ctx context.Context, t time.Time) int {
	if c.lecteur == nil {
		return 0
	}
	liste, err := flotte.LireSondes(ctx, c.db)
	if err != nil || len(liste) == 0 {
		return 0
	}
	ech, err := c.instantParc(ctx, `max by (instance, sonde, type, cible) (last_over_time(mirador_sonde_succes[`+fenetreSondes+`])) == 0`, t)
	if err != nil || len(ech) == 0 {
		return 0
	}
	actives := make(map[string]essais.Sonde, len(liste))
	for _, s := range liste {
		if !s.Pause {
			actives[cleSonde(instanceDe(s), s.Nom)] = s
		}
	}
	ages := map[string]float64{}
	if es, err := c.instantParc(ctx, ageSondes(`(instance, sonde)`), t); err == nil {
		for _, e := range es {
			ages[cleSonde(e.Etiquettes.Get("instance"), e.Etiquettes.Get("sonde"))] = e.Valeur
		}
	}
	n := 0
	for _, e := range ech {
		k := cleSonde(e.Etiquettes.Get("instance"), e.Etiquettes.Get("sonde"))
		s, ok := actives[k]
		if !ok || e.Etiquettes.Get("cible") != s.Cible || e.Etiquettes.Get("type") != s.Type {
			continue
		}
		if a, ok := ages[k]; ok && time.Duration(a*float64(time.Second)) > muetteApres(s) {
			continue // sans nouvelles : pas un échec
		}
		n++
	}
	return n
}

func (c *Console) pageSondes(q *req) {
	ctx := q.r.Context()
	// « + Ajouter une sonde » (?ajout=1, ?quoi=…, ?ajouter=MACHINE) : page
	// à part, bâtie comme « Ajouter une machine » (SPEC § 264).
	if v := q.r.URL.Query(); q.admin() && (v.Get("ajout") != "" || v.Get("quoi") != "" || v.Get("ajouter") != "") {
		c.pageAjoutSonde(q, v.Get("quoi"), essais.Sonde{})
		return
	}
	d := donneesSondes{SeuilGroupes: SeuilGroupesSondes, Depuis: []string{essais.ServeurLocal}, Toutes: c.nomsMachines(ctx), EnEssai: enEssai(q),
		Q: strings.TrimSpace(q.r.URL.Query().Get("q")), Probleme: q.r.URL.Query().Get("filtre") == "probleme"}
	// Tuiles OK / En échec / Lentes cliquables (demande du 10/12) : filtre
	// sur un état, valeurs d'une liste fermée.
	if e := q.r.URL.Query().Get("filtre"); bilanFiltre[e] != 0 {
		d.Etat = e
	}
	if len(d.Q) > 100 {
		d.Q = couperUTF8(d.Q, 100)
	}
	qmin := strings.ToLower(d.Q)
	d.Etiquette = couperUTF8(strings.TrimSpace(q.r.URL.Query().Get("etiquette")), 100)
	if cs, err := flotte.Collecteurs(ctx, c.db); err == nil {
		d.Depuis = append(d.Depuis, cs...)
	}
	liste, err := flotte.LireSondes(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	// Depuis une fiche (§ 68) : une seule sonde, ou celles d'une machine.
	// « hote » : sondes sans machine visant cette adresse (groupe replié
	// de la vue par machine, retour du 12/12).
	if nom, machine, hote := q.r.URL.Query().Get("sonde"), q.r.URL.Query().Get("machine"), q.r.URL.Query().Get("hote"); nom != "" || machine != "" || hote != "" {
		garde := liste[:0]
		for _, s := range liste {
			if (nom != "" && s.Nom == nom) || (machine != "" && s.Machine == machine) || (hote != "" && s.Machine == "" && hoteSonde(s) == hote) {
				garde = append(garde, s)
			}
		}
		liste = garde
		d.FiltreSur = filtreSur{q.Tf("la sonde « %s »", nom), "/probes"}
		switch {
		case machine != "":
			d.FiltreSur.Texte = q.Tf("la machine « %s »", machine)
		case hote != "" && nom == "":
			d.FiltreSur.Texte = q.Tf("l'adresse « %s »", hote)
		}
	}
	lues := c.sondesLues(ctx, q.t)
	courbes := map[string]alertes.Courbe{}
	if c.lecteur != nil && len(liste) > 0 {
		if cs, _, err := c.lecteur.PlageParc(ctx, `max by (instance, sonde) (mirador_sonde_duree_secondes)`, q.t.Add(-time.Hour), q.t, time.Minute); err == nil {
			for _, cb := range cs {
				courbes[cleSonde(cb.Etiquettes.Get("instance"), cb.Etiquettes.Get("sonde"))] = cb
			}
		}
	}
	frises, debutFrise := map[string]*friseSonde{}, q.t
	if len(liste) > 0 {
		frises, debutFrise = c.frisesSondes(ctx, q.t)
	}
	etiquettes, nbEtiquettes := c.lireEtiquettes(ctx), map[[2]string]int{}
	plusLongue := -1.0
	cols := c.collecteursParNom(ctx)
	for _, s := range liste {
		k := cleSonde(instanceDe(s), s.Nom)
		// vue : ce qui est montré ; sans identifiants ni requête dans la cible
		// pour un compte non admin (SPEC § 181, revue du 10/12).
		vue := s
		if !q.admin() {
			vue.Cible = essais.CibleSansSecret(s.Cible)
		}
		l := ligneSonde{S: vue, Depuis: s.Depuis, Attendu: attenduSondeL(q.l, s), Dispo: "—"}
		if s.Depuis == essais.ServeurLocal {
			l.Depuis = q.T(s.Depuis) // « serveur » ; sinon nom du collecteur
		}
		l.Verifiable, l.PasVerifiable = essaiPossible(s, cols)
		l.PasVerifiable = q.T(l.PasVerifiable)
		l.CibleCourte, l.HTTPS, l.Puces = pucesSondeL(q.l, vue, lues, k, q.t)
		// Texte interdit sur un collecteur qui ne le connaît pas : retiré de
		// sa configuration (il la refuserait) ; la page le dit (SPEC § 244).
		if m, ok := cols[s.Depuis]; ok && s.ContenuInterdit != "" && !flotte.ACapacite(m.Capacites, protocole.CapaciteSondesInterdit) {
			l.Puces = append(l.Puces, puceTache{q.T("texte interdit pas vérifié : collecteur à mettre à jour"), "at"})
		}
		var bilan int
		l.Etat, l.ClasseEtat, bilan = etatSondeLue(lues, s)
		l.Etat = q.T(l.Etat) // « Lente · 12 ms », « Échec : … »
		l.SansDonnee, l.Probleme = bilan == bilanSansEssai, bilan == bilanLente || bilan == bilanEchec
		l.Probleme = l.Probleme || bilan == bilanMuette
		switch bilan {
		case bilanOK:
			d.OK++
		case bilanLente:
			d.Lentes++
		case bilanEchec:
			d.Echecs++
		case bilanMuette:
			d.Muettes++
		case bilanPause:
			d.Pauses++
		case bilanSansEssai:
			d.SansEssai++
		}
		if bilan == bilanOK || bilan == bilanLente {
			if duree := lues["duree"][k].Valeur; plusLongue < 0 || duree > plusLongue {
				plusLongue = duree
				d.PlusLente = &plusLente{Nom: s.Nom, Duree: q.V(durees.Mesure(duree))}
			}
		}
		if l.Probleme {
			d.NbProbleme++
		}
		bonneEtiquette := d.Etiquette == ""
		for cle, v := range etiquettesSonde(etiquettes, s) {
			nbEtiquettes[[2]string{cle, v}]++
			bonneEtiquette = bonneEtiquette || d.Etiquette == cle+"="+v
		}
		// Filtres d'affichage : ligne non construite (courbe comprise).
		if !bonneEtiquette || (d.Probleme && !l.Probleme) || (d.Etat != "" && bilanFiltre[d.Etat] != bilan) || (qmin != "" && !strings.Contains(strings.ToLower(s.Nom+" "+vue.Cible+" "+s.Machine), qmin)) {
			d.Caches++
			continue
		}
		l.ClasseLigne = map[int]string{bilanOK: "ok", bilanLente: "lente", bilanEchec: "echec", bilanMuette: "muette", bilanPause: "pause"}[bilan]
		l.EnVue = bilan != bilanOK && bilan != bilanPause
		l.TriEtat = strconv.Itoa(map[int]int{bilanEchec: 0, bilanMuette: 1, bilanLente: 2, bilanSansEssai: 3, bilanOK: 4, bilanPause: 5}[bilan])
		if bilan == bilanOK || bilan == bilanLente {
			l.TriDuree = strconv.FormatFloat(lues["duree"][k].Valeur*1000, 'f', 1, 64)
		}
		l.Code, l.CodeClasse = codeSondeLu(lues, s)
		l.Code = q.T(l.Code)
		if dernier, prochain, passe := heuresEssai(lues, s, k, q.t); dernier != "" {
			l.Dernier = q.Tf("Dernier essai %s", dernier)
			l.Prochain = q.Tf("Prochain vers %s", prochain)
			switch {
			case bilan == bilanPause:
				l.Prochain = ""
			case passe: // collecteur en retard (marge d'envoi passée)
				l.Prochain = q.Tf("En retard (prévu vers %s)", prochain)
				l.EnVue = true // dernier essai bon, mais plus rien depuis : à voir
			}
		}
		if v, ok := lues["dispo"][k]; ok && !math.IsNaN(v.Valeur) {
			l.Dispo = q.V(virgule(strconv.FormatFloat(100*v.Valeur, 'f', dispoDecimales(v.Valeur), 64)) + " %")
			l.DispoPct = int(math.Round(100 * v.Valeur))
			l.TriDispo = strconv.FormatFloat(100*v.Valeur, 'f', 3, 64)
			switch {
			case v.Valeur >= 0.999:
				l.DispoClasse = "ok"
			case v.Valeur >= 0.99:
				l.DispoClasse = "attention"
			default:
				l.DispoClasse = "erreur"
			}
		}
		l.Frise = dessinFrise(q, frises[k], debutFrise)
		if bilan == bilanOK {
			l.Temps = q.V(durees.Mesure(lues["duree"][k].Valeur))
		}
		if cb, ok := courbes[k]; ok {
			g := ""
			switch l.ClasseEtat {
			case "erreur":
				g = alertes.Critique
			case "ok":
				g = "ok" // courbe verte (§ 70)
			}
			// Échelle : de 0 au seuil « lente » au moins (pointillé) ; un
			// petit écart de quelques ms ne fait pas une montagne.
			_, lente := s.Durees()
			l.Courbe = svgCourbeEchelleL(q.l, cb.T, cb.V, q.t.Add(-time.Hour), q.t, lente.Seconds(), true, g, 120, 28, true)
		}
		d.Lignes = append(d.Lignes, l)
	}
	sort.SliceStable(d.Lignes, func(i, j int) bool { return d.Lignes[i].Probleme && !d.Lignes[j].Probleme })
	d.Total = len(liste)
	if q.admin() && d.FiltreSur.Texte == "" {
		d.Decouverte = c.decouvertes(ctx, q.t)
	}
	// Vue par machine : choisie, ou d'office au-delà du seuil.
	d.Vue = q.r.URL.Query().Get("vue")
	if d.Vue != "liste" && d.Vue != "machine" {
		d.Vue, d.VueAuto = "liste", true
		if len(d.Lignes) > SeuilGroupesSondes {
			d.Vue = "machine"
		}
	}
	d.Puces = d.pucesEtiquettes(nbEtiquettes)
	if d.Vue == "machine" {
		d.Groupes = grouperSondes(d.Lignes, len(d.Lignes) > SeuilGroupesSondes)
	} else if len(d.Lignes) > MaxLignesListe {
		// Liste choisie avec des centaines de sondes : 2,5 Mio pour 1 000
		// (mesure du 12/12). Les sondes en problème sont déjà en tête.
		d.HorsListe = len(d.Lignes) - MaxLignesListe
		d.Lignes = d.Lignes[:MaxLignesListe]
	}
	c.rendre(q, "sondes", "Sondes", "sondes", d)
}

// hoteSonde : adresse ou nom visé par la sonde, sans port ni chemin
// (« 192.168.1.30 », « cloud.exemple.fr »).
func hoteSonde(s essais.Sonde) string {
	c := s.Cible
	if u, err := url.Parse(c); err == nil && u.Host != "" {
		return u.Hostname()
	}
	if h, _, err := net.SplitHostPort(c); err == nil {
		return h
	}
	return c
}

// grouperSondes : lignes rangées par machine (ou par adresse visée pour
// les sondes sans machine). Groupes à problème d'abord (les plus touchés
// en tête), puis les machines du parc, puis les adresses, par nom.
// replier : groupes sans problème repliés. Au-delà de MaxLignesListe sondes, leurs
// lignes ne sont pas envoyées (page légère) : un lien les remplace (SPEC § 421).
func grouperSondes(lignes []ligneSonde, replier bool) []groupeSondes {
	index := map[string]int{}
	var gs []groupeSondes
	for _, l := range lignes {
		cle, titre, machine := "m:"+l.S.Machine, l.S.Machine, true
		if l.S.Machine == "" {
			titre = hoteSonde(l.S)
			cle, machine = "h:"+titre, false
		}
		i, ok := index[cle]
		if !ok {
			i = len(gs)
			index[cle] = i
			lien := "/probes?machine=" + url.QueryEscape(titre)
			if !machine {
				lien = "/probes?hote=" + url.QueryEscape(titre)
			}
			gs = append(gs, groupeSondes{Titre: titre, Machine: machine, Lien: lien + "&vue=liste"})
		}
		g := &gs[i]
		g.Lignes = append(g.Lignes, l)
		g.Total++
		switch l.ClasseLigne {
		case "echec":
			g.Echecs++
		case "lente":
			g.Lentes++
		case "muette":
			g.Muettes++
		}
		if l.SansDonnee {
			g.SansEssai++
		}
	}
	// Un seul groupe : rien à replier (son lien ramènerait ici).
	for i := range gs {
		if replier && len(gs) > 1 && !gs[i].Probleme() {
			gs[i].Replie = true
			if len(lignes) > MaxLignesListe {
				gs[i].Lignes = nil
			}
		}
	}
	sort.SliceStable(gs, func(i, j int) bool {
		a, b := gs[i], gs[j]
		if a.Echecs != b.Echecs {
			return a.Echecs > b.Echecs
		}
		if a.Muettes != b.Muettes {
			return a.Muettes > b.Muettes
		}
		if a.Lentes != b.Lentes {
			return a.Lentes > b.Lentes
		}
		if a.Machine != b.Machine { // machines du parc avant les adresses
			return a.Machine
		}
		return strings.ToLower(a.Titre) < strings.ToLower(b.Titre)
	})
	return gs
}

// margeEnvoi : délai normal entre la fin d'un essai et son arrivée au
// serveur (file d'envoi du collecteur). Avant (retour du 19/12) :
// « Prochain imminent » dès l'heure prévue passée, souvent affiché alors
// que tout allait bien.
const margeEnvoi = 30 * time.Second

// heuresEssai : heure du dernier essai et du prochain (dernier +
// intervalle de la sonde, comme essais.Tourner), au fuseau de la console.
// Vides sans essai lu. passe : l'heure prévue est dépassée de plus que la
// marge d'envoi.
func heuresEssai(lues map[string]map[string]alertes.Echantillon, s essais.Sonde, k string, t time.Time) (dernier, prochain string, passe bool) {
	e, ok := lues["dernier"][k]
	if !ok || math.IsNaN(e.Valeur) || e.Valeur <= 0 {
		return "", "", false
	}
	d := time.UnixMilli(int64(e.Valeur * 1000))
	intervalle, _ := s.Durees()
	if n := lues["echecs"][k].Valeur; n > 0 && n < 3 { // essai rapproché après un échec
		intervalle = essais.AttenteApres(int(n), intervalle)
	}
	p := d.Add(intervalle)
	f := Fuseau()
	return d.In(f).Format("15:04:05"), p.In(f).Format("15:04:05"), p.Add(margeEnvoi).Before(t)
}

// sondeDuFormulaire : sonde lue dans le formulaire d'ajout ou de
// modification (vérifiée ensuite par flotte.EnregistrerSondes). En cas
// d'erreur, la sonde saisie est rendue quand même, pour réafficher le
// formulaire rempli (SPEC § 264).
func sondeDuFormulaire(f champs) (essais.Sonde, error) {
	var err error
	code := 0
	if v := f.texte("code_http"); v != "" {
		if c, e := strconv.Atoi(v); e != nil {
			err = errors.New("code attendu : un nombre (ex. 200)")
		} else {
			code = c
		}
	}
	certificat := 0
	if f.coche("certificat") {
		certificat = 14
		if v := f.texte("certificat_jours"); v != "" {
			if j, e := strconv.Atoi(v); e != nil {
				err = errors.New("alerte certificat : un nombre de jours (ex. 14)")
			} else {
				certificat = j
			}
		}
	}
	return essais.Sonde{Nom: f.texte("nom"), Type: f.texte("type"), Cible: f.texte("cible"), Depuis: f.texte("depuis"),
		Intervalle: f.texte("intervalle"), Lente: f.texte("lente"), Code: code, Contenu: f.texte("contenu"), ContenuInterdit: f.texte("contenu_interdit"),
		NonVerifie: f.coche("non_verifie"), Question: f.texte("question"), Machine: f.texte("machine"),
		ChampJSON: f.texte("champ_json"), ValeurJSON: f.texte("valeur_json"), Certificat: certificat}, err
}

// renommerSonde : le nouveau nom suit dans les services (§ 50), les
// étiquettes (§ 59), les silences et maintenances qui la nomment, et son
// objectif de disponibilité. Les séries déjà enregistrées gardent l'ancien nom
// (l'historique des mesures repart sous le nouveau).
func (c *Console) renommerSonde(ctx context.Context, q *req, ancien, nouveau string) {
	if svcs, err := servicesmetier.Lire(ctx, c.db); err == nil {
		change := false
		for i := range svcs {
			for j := range svcs[i].Composants {
				if x := &svcs[i].Composants[j]; x.Sorte == servicesmetier.Sonde && x.Nom == ancien {
					x.Nom, change = nouveau, true
				}
			}
		}
		if change {
			_ = servicesmetier.Enregistrer(ctx, c.db, svcs, q.qui(), q.ip.String(), q.t)
		}
	}
	if etq := c.lireEtiquettes(ctx)["s:"+ancien]; len(etq) > 0 {
		if c.enregistrerEtiquettes(ctx, q, "s:"+nouveau, etq, q.t) == nil {
			_ = c.enregistrerEtiquettes(ctx, q, "s:"+ancien, nil, q.t)
		}
	}
	if err := c.dansTx(ctx, func(tx *sql.Tx) error {
		if err := alertes.SuivreSelecteurs(ctx, tx, []string{"sonde"}, ancien, nouveau, q.t); err != nil {
			return err
		}
		return flotte.DeplacerObjectif(ctx, tx, "s:"+ancien, "s:"+nouveau)
	}); err != nil {
		c.journal.Error("sonde renommée : silences et objectif", "erreur", err)
	}
}

// codeSondeLu : HTTP(S), code de retour du dernier essai (« Code 200 »),
// montré sous l'état (retour du 19/11), et sa couleur : ok (2xx), info
// (3xx), attention (4xx), erreur (5xx). Vides sinon.
func codeSondeLu(lues map[string]map[string]alertes.Echantillon, s essais.Sonde) (texte, classe string) {
	if s.Type != essais.HTTP {
		return "", ""
	}
	c, ok := lues["code"][cleSonde(instanceDe(s), s.Nom)]
	if !ok || c.Valeur < 100 || c.Valeur > 599 {
		return "", ""
	}
	code := int(c.Valeur)
	switch {
	case code >= 500:
		classe = "erreur"
	case code >= 400:
		classe = "attention"
	case code >= 300:
		classe = "info"
	case code >= 200:
		classe = "ok"
	}
	return "Code " + strconv.Itoa(code), classe
}

// bilanFiltre : valeur du filtre « filtre= » d'une tuile → bilan gardé
// (jamais bilanSansEssai, qui vaut 0 : « pas de filtre »).
var bilanFiltre = map[string]int{"ok": bilanOK, "echec": bilanEchec, "lente": bilanLente}

// Bilan du dernier essai d'une sonde.
const (
	bilanSansEssai = iota
	bilanOK
	bilanLente
	bilanEchec
	// bilanMuette (SPEC § 244) : plus d'essai reçu depuis deux intervalles
	// et 2 min (collecteur arrêté, sonde bloquée). Avant : « Pas encore
	// d'essai » 5 min après le dernier point, comme une sonde neuve.
	bilanMuette
	bilanPause // sonde en pause (SPEC § 244)
)

// muetteApres : sans essai depuis ce temps, la sonde est « sans nouvelles ».
func muetteApres(s essais.Sonde) time.Duration {
	iv, _ := s.Durees()
	return 2*iv + 2*time.Minute
}

// etatSondeLue : texte et couleur du dernier essai (« OK · 12 ms »,
// « Échec : délai dépassé »…).
func etatSondeLue(lues map[string]map[string]alertes.Echantillon, s essais.Sonde) (etat, classe string, bilan int) {
	k := cleSonde(instanceDe(s), s.Nom)
	succes, ok := lues["succes"][k]
	age, aOk := lues["age"][k]
	switch {
	case s.Pause:
		return "En pause", "", bilanPause
	case !ok:
		return "Pas encore d'essai", "", bilanSansEssai
	case aOk && !math.IsNaN(age.Valeur) && time.Duration(age.Valeur*float64(time.Second)) > muetteApres(s):
		return "Sans nouvelles", "attention", bilanMuette
	case succes.Valeur == 1:
		// Une décimale sous 10 ms : un ping local affichait « 0 ms » (SPEC § 299).
		ms := durees.Mesure(lues["duree"][k].Valeur)
		if lues["lente"][k].Valeur == 1 {
			return "Lente · " + ms, "attention", bilanLente
		}
		return "OK · " + ms, "ok", bilanOK
	}
	raison := "échec"
	if e, ok := lues["erreur"][k]; ok {
		raison = e.Etiquettes.Get("erreur")
	}
	if raison == "échec" { // sans détail : pas « Échec : échec » (SPEC § 536)
		return "Échec", "erreur", bilanEchec
	}
	return "Échec : " + raison, "erreur", bilanEchec
}

func dispoDecimales(v float64) int {
	if v >= 0.9995 || v == 0 {
		return 0
	}
	return 1
}

// attenduSondeL : ce qui est vérifié, en clair, dans la langue l.
func attenduSondeL(l i18n.Langue, s essais.Sonde) string {
	var p []string
	switch s.Type {
	case essais.HTTP:
		if s.Code != 0 {
			p = append(p, i18n.Tf(l, "code %d", s.Code))
		} else {
			p = append(p, i18n.T(l, "code 200 à 399"))
		}
		if s.Contenu != "" {
			p = append(p, i18n.Tf(l, "contient « %s »", s.Contenu))
		}
		if s.ChampJSON != "" {
			if s.ValeurJSON != "" {
				p = append(p, "JSON "+s.ChampJSON+" = « "+s.ValeurJSON+" »")
			} else {
				p = append(p, i18n.Tf(l, "JSON %s présent", s.ChampJSON))
			}
		}
		if s.NonVerifie {
			p = append(p, i18n.T(l, "certificat non vérifié"))
		}
		if s.Certificat > 0 {
			p = append(p, i18n.Tf(l, "alerte %d j avant l'expiration du certificat", s.Certificat))
		}
	case essais.DNS:
		q := i18n.Tf(l, "demande %s", s.Question)
		if s.Contenu != "" {
			q += " → " + s.Contenu
		}
		p = append(p, q)
	}
	iv, lente := s.Durees()
	rythme := i18n.T(l, "chaque minute")
	if iv != time.Minute {
		rythme = i18n.Tf(l, "toutes les %s", i18n.Valeur(l, dureeLisible(iv)))
	}
	p = append(p, rythme, i18n.Tf(l, "lente au-delà de %s", i18n.Valeur(l, dureeLisible(lente))))
	return strings.Join(p, " · ")
}

func (c *Console) postSondes(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	if err := c.verifierCode(q); err != nil {
		if f.texte("action") == "ajouter" { // code 2FA faux : saisie gardée
			s, _ := sondeDuFormulaire(f)
			c.flash(q, "", err.Error())
			c.pageAjoutSonde(q, s.Type, s)
			return
		}
		c.retour(q, "/probes", err, "")
		return
	}
	liste, err := flotte.LireSondes(ctx, c.db)
	if err != nil {
		c.retour(q, "/probes", err, "")
		return
	}
	switch f.texte("action") {
	case "ajouter":
		// Refusée (nom déjà pris, cible invalide…) : le formulaire revient
		// rempli avec le message, au lieu d'une page vide (SPEC § 264).
		s, err := sondeDuFormulaire(f)
		if err == nil {
			err = c.enregistrerSondes(ctx, q, append(liste, s))
		}
		if err != nil {
			c.flash(q, "", err.Error())
			c.pageAjoutSonde(q, s.Type, s)
			return
		}
		c.retour(q, "/probes/"+url.PathEscape(s.Nom), nil, fmt.Sprintf("sonde « %s » ajoutée : premier essai dans la minute", s.Nom))
	case "modifier":
		// Modifier une sonde (retour du 19/11 : cible HTTPS à changer,
		// sonde à renommer) : mêmes vérifications qu'à l'ajout ; la machine
		// liée se change aussi (retour du 20/11).
		ancien := f.texte("ancien")
		retour := "/probes/" + url.PathEscape(ancien)
		i := slices.IndexFunc(liste, func(x essais.Sonde) bool { return x.Nom == ancien })
		if i < 0 {
			c.retour(q, "/probes", errors.New("sonde introuvable"), "")
			return
		}
		s, err := sondeDuFormulaire(f)
		if err != nil {
			c.retour(q, retour+"#modifier", err, "")
			return
		}
		if _, envoye := q.r.PostForm["machine"]; !envoye {
			s.Machine = liste[i].Machine // ancien formulaire : machine gardée
		}
		s.Pause = liste[i].Pause // la pause se change par son bouton
		// Formulaire sans le champ : ancienne valeur gardée, mais seulement
		// pour une sonde HTTP (champ caché et non envoyé pour les autres
		// types, SPEC § 264 ; le garder ferait refuser la sonde).
		if _, envoye := q.r.PostForm["contenu_interdit"]; !envoye && s.Type == essais.HTTP {
			s.ContenuInterdit = liste[i].ContenuInterdit
		}
		liste[i] = s
		if err = c.enregistrerSondes(ctx, q, liste); err != nil {
			c.retour(q, retour+"#modifier", err, "")
			return
		}
		ok := fmt.Sprintf("sonde « %s » modifiée : prise en compte dans la minute", s.Nom)
		if s.Nom != ancien {
			c.renommerSonde(ctx, q, ancien, s.Nom)
			ok = fmt.Sprintf("sonde « %s » modifiée : prise en compte dans la minute ; l'historique des mesures repart sous le nouveau nom", s.Nom)
		}
		c.retour(q, "/probes/"+url.PathEscape(s.Nom), nil, ok)
	case "decouverte":
		// Services trouvés sur le LAN (SPEC § 197).
		var n int
		if liste, n, err = c.ajouterDecouvertes(ctx, q, liste); err != nil {
			c.retour(q, "/probes#decouverte", err, "")
			return
		}
		err = c.enregistrerSondes(ctx, q, liste)
		c.retour(q, "/probes", err, fmt.Sprintf("%d sonde(s) ajoutée(s) : premier essai dans la minute", n))
	case "pause", "reprendre":
		// Pause (retour du 19/12, SPEC § 244) : la sonde est gardée mais pas
		// faite (travaux) ; ses alertes se ferment ; reprise par le même bouton.
		nom, pause := f.texte("nom"), f.texte("action") == "pause"
		retour := f.texte("retour")
		if !strings.HasPrefix(retour, "/probes") || strings.HasPrefix(retour, "//") {
			retour = "/probes"
		}
		i := slices.IndexFunc(liste, func(x essais.Sonde) bool { return x.Nom == nom })
		if i < 0 {
			c.retour(q, "/probes", fmt.Errorf("sonde « %s » introuvable", nom), "")
			return
		}
		liste[i].Pause = pause
		err = c.enregistrerSondes(ctx, q, liste)
		ok := fmt.Sprintf("sonde « %s » en pause : plus d'essai ni d'alerte jusqu'à la reprise", nom)
		if !pause {
			ok = fmt.Sprintf("sonde « %s » reprise : premier essai dans la minute", nom)
		}
		c.retour(q, retour, err, ok)
	case "supprimer":
		nom := f.texte("nom")
		garde := liste[:0]
		for _, s := range liste {
			if s.Nom != nom {
				garde = append(garde, s)
			}
		}
		if len(garde) == len(liste) {
			c.retour(q, "/probes", fmt.Errorf("sonde « %s » introuvable (déjà retirée ?)", nom), "")
			return
		}
		err = c.enregistrerSondes(ctx, q, garde)
		c.retour(q, "/probes", err, fmt.Sprintf("sonde « %s » retirée", nom))
	default:
		c.retour(q, "/probes", errors.New("action inconnue"), "")
	}
}

// nomsMachines : machines approuvées, triées (liste « Machine liée »).
func (c *Console) nomsMachines(ctx context.Context) []string {
	var out []string
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Statut == "approuvee" {
				out = append(out, m.Nom)
			}
		}
	}
	sort.Strings(out)
	return out
}

// textePostQuantique : échange de clés d'un site HTTPS (SPEC § 575).
func textePostQuantique(l i18n.Langue, oui bool) string {
	if oui {
		return i18n.T(l, "post-quantique : oui")
	}
	return i18n.T(l, "post-quantique : non")
}

// texteRefusChrome : autorité du certificat en P-256 (SPEC § 607).
const texteRefusChrome = "refusé par Chrome dès le 15 mars 2027"

// refuseParChrome : ce certificat d'une autorité P-256, valable jusqu'à fin
// (secondes Unix), sert encore le jour où Chrome les refuse. Un certificat fini
// avant sera renouvelé d'ici là, peut-être par une autre autorité.
func refuseParChrome(fin float64) bool { return fin > float64(essais.RefusP256.Unix()) }

// pucesSondeL : adresse courte et pastilles de la colonne « Cible » : ce qui
// diffère des réglages par défaut, et les infos utiles lues pendant l'essai
// (jours restants du certificat). Textes dans la langue l.
func pucesSondeL(l i18n.Langue, s essais.Sonde, lues map[string]map[string]alertes.Echantillon, k string, t time.Time) (cible string, https bool, p []puceTache) {
	cible = s.Cible
	if r, ok := strings.CutPrefix(cible, "https://"); ok {
		cible, https = r, true
	} else {
		cible = strings.TrimPrefix(cible, "http://")
	}
	switch s.Type {
	case essais.HTTP:
		if s.Code != 0 {
			p = append(p, puceTache{i18n.Tf(l, "code %d", s.Code), ""})
		}
		if s.Contenu != "" {
			p = append(p, puceTache{i18n.Tf(l, "contient « %s »", s.Contenu), ""})
		}
		if s.ContenuInterdit != "" {
			p = append(p, puceTache{i18n.Tf(l, "sans « %s »", s.ContenuInterdit), ""})
		}
		if s.ChampJSON != "" {
			if s.ValeurJSON != "" {
				p = append(p, puceTache{"JSON " + s.ChampJSON + " = " + entreGuillemets(l, s.ValeurJSON), ""})
			} else {
				p = append(p, puceTache{"JSON " + s.ChampJSON, ""})
			}
		}
		if s.NonVerifie {
			p = append(p, puceTache{i18n.T(l, "certificat non vérifié"), "at"})
		}
		if e, ok := lues["certif"][k]; ok && !math.IsNaN(e.Valeur) && e.Valeur > 0 {
			jours := int(math.Floor((e.Valeur - float64(t.Unix())) / 86400))
			seuil := max(14, s.Certificat)
			switch {
			case jours < 0:
				p = append(p, puceTache{i18n.T(l, "certificat expiré"), "er"})
			case jours < seuil:
				p = append(p, puceTache{i18n.Tf(l, "certificat : %d j", jours), "at"})
			default:
				p = append(p, puceTache{i18n.Tf(l, "certificat : %d j", jours), ""})
			}
		} else if s.Certificat > 0 {
			p = append(p, puceTache{i18n.Tf(l, "alerte certificat %d j", s.Certificat), ""})
		}
		if e, ok := lues["pq"][k]; ok && !math.IsNaN(e.Valeur) {
			p = append(p, puceTache{textePostQuantique(l, e.Valeur == 1), ""})
		}
		if e, ok := lues["p256"][k]; ok && e.Valeur == 1 && refuseParChrome(lues["certif"][k].Valeur) {
			p = append(p, puceTache{i18n.T(l, texteRefusChrome), "at"})
		}
	case essais.DNS:
		q := i18n.Tf(l, "demande %s", s.Question)
		if s.Contenu != "" {
			q = s.Question + " → " + s.Contenu
		}
		p = append(p, puceTache{q, ""})
	case essais.Ping:
		// Échos perdus au dernier essai (SPEC § 244).
		if e, ok := lues["perte"][k]; ok && !math.IsNaN(e.Valeur) && e.Valeur > 0 && !s.Pause {
			p = append(p, puceTache{i18n.Tf(l, "perte %d %%", int(math.Round(100*e.Valeur))), "at"})
		}
	}
	if iv, lente := s.Durees(); iv != essais.IntervalleDefaut || lente != essais.LenteDefaut {
		if iv != essais.IntervalleDefaut {
			p = append(p, puceTache{i18n.Tf(l, "toutes les %s", i18n.Valeur(l, dureeLisible(iv))), ""})
		}
		if lente != essais.LenteDefaut {
			p = append(p, puceTache{i18n.Tf(l, "lente au-delà de %s", i18n.Valeur(l, dureeLisible(lente))), ""})
		}
	}
	return cible, https, p
}

// enregistrerSondes : enregistre la liste, puis prévient le moteur
// d'alertes : les alertes d'une sonde supprimée ou renommée se ferment tout
// de suite (retour du 04/12 : elles restaient jusqu'à 5 min, vue d'ensemble
// comprise).
func (c *Console) enregistrerSondes(ctx context.Context, q *req, liste []essais.Sonde) error {
	if err := flotte.EnregistrerSondes(ctx, c.db, liste, q.qui(), q.t); err != nil {
		return err
	}
	if c.opt.Alertes != nil {
		c.opt.Alertes.SondesChangees(ctx)
	}
	return nil
}

// sondesReglees : sondes de la page Sondes (nil si illisibles).
func (c *Console) sondesReglees(ctx context.Context) []essais.Sonde {
	l, _ := flotte.LireSondes(ctx, c.db)
	return l
}
