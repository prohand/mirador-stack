// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/stockage/journaux"
)

// Fiche d'un conteneur (SPEC § 123, maquette validée le 23/11) : pastilles
// (image, projet, machine, politique, démarré, ports, application),
// bandeau « pourquoi » (sortie du test de santé ou code de sortie, plus les
// dernières erreurs de ses logs), 4 cases, graphiques comme ceux d'une
// machine (tableau « conteneur », même choix de période), conteneurs du
// même projet.

type pastilleCt struct{ Avant, Texte, Lien string }

type ligneLogCt struct{ Heure, Niveau, Classe, Msg string }

type ficheConteneur struct {
	L          ligneConteneur
	Pastilles  []pastilleCt
	Pourquoi   string // titre du bandeau ("" : pas de bandeau)
	Detail     string
	Logs       []ligneLogCt // dernières erreurs, dans l'ordre
	Cases      []caseConteneurs
	MemeProjet []ligneConteneur
	Rangees    []vueRangee
	Periode    string
	Periodes   []string
}

// lireFicheConteneur : nil si le conteneur n'est pas (ou plus) dans les
// métriques. Textes dans la langue lg (SPEC § 159).
func (c *Console) lireFicheConteneur(ctx context.Context, lg i18n.Langue, machine, nom, periode string, t time.Time) *ficheConteneur {
	var f *ficheConteneur
	var autres []ligneConteneur
	for _, l := range c.conteneursDuParc(ctx, t) {
		if l.Machine != machine {
			continue
		}
		if l.Nom == nom {
			f = &ficheConteneur{L: l}
		} else {
			autres = append(autres, l)
		}
	}
	if f == nil {
		return nil
	}
	un := []ligneConteneur{f.L}
	c.completerConteneurs(ctx, lg, un, t)
	f.L = un[0]
	l := f.L
	if l.Projet != "" {
		for _, a := range autres {
			if a.Projet == l.Projet {
				f.MemeProjet = append(f.MemeProjet, a)
			}
		}
	}
	// Pastilles.
	if l.Image != "" {
		f.Pastilles = append(f.Pastilles, pastilleCt{Texte: l.Image})
	}
	if l.Projet != "" {
		f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "projet"), Texte: l.Projet, Lien: "/containers?machine=" + url.QueryEscape(l.Machine)})
	}
	f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "sur"), Texte: l.Machine, Lien: "/machines/" + url.PathEscape(l.Machine)})
	if l.Politique != "" {
		f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "redémarrage :"), Texte: l.Politique})
	}
	if l.Depuis != "" {
		f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "démarré"), Texte: l.DepuisTexte})
	}
	for _, p := range l.Ports {
		f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "port"), Texte: p})
	}
	if l.Application != "" {
		f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "application"), Texte: l.Application, Lien: "/applications/" + url.PathEscape(l.Application)})
	}
	if c.basesVues.Load() && (c.baseDuConteneur(ctx, l.Machine, l.Nom, t) || c.fichiersDuConteneur(ctx, l.Machine, l.Nom, t)) {
		f.Pastilles = append(f.Pastilles, pastilleCt{Avant: i18n.T(lg, "base de données"), Texte: i18n.T(lg, "voir son état"), Lien: cheminBases})
	}
	if l.ImageChangee != "" {
		f.Pastilles = append(f.Pastilles, pastilleCt{Texte: l.ImageChangee})
	}
	// Bandeau « pourquoi ».
	switch {
	case l.ClasseSante == "erreur":
		f.Pourquoi = i18n.T(lg, "Test de santé en échec")
		if l.ProblemeDepuis != "" {
			f.Pourquoi += " (" + l.ProblemeDepuis + ")"
		}
		if l.SortieSante != "" {
			f.Detail = i18n.Tf(lg, "Dernière sortie du test : « %s »", l.SortieSante)
		}
	case l.ArreteATort():
		f.Pourquoi = i18n.T(lg, "Arrêté alors qu'il doit redémarrer")
		if l.ProblemeDepuis != "" {
			f.Pourquoi += " (" + l.ProblemeDepuis + ")"
		}
		f.Detail = i18n.Tf(lg, "politique « %s »", l.Politique)
		if l.CodeSortie != "" {
			f.Detail = texteCodeSortieL(lg, l.CodeSortie) + " · " + f.Detail
		}
	case l.OOM:
		f.Pourquoi = i18n.T(lg, "Tué faute de mémoire (OOM)")
		if l.Limite != "" {
			f.Detail = i18n.Tf(lg, "limite du conteneur : %s", l.Limite)
		}
	}
	if f.Pourquoi != "" {
		f.Logs = c.dernieresErreursConteneur(ctx, machine, nom, t)
	}
	f.Cases = c.casesFicheConteneur(ctx, lg, l, t)
	// Graphiques : tableau « conteneur », comme ceux d'une machine.
	if tb, _ := c.tableauOuCatalogue("conteneur"); tb != nil {
		v := url.Values{"periode": {periode}, "instance": {machine}, "name": {nom}}
		if vals, p, duree, err := lireFiltres(tb, v); err == nil {
			f.Periode, f.Periodes = p, periodesProposees
			f.Rangees = c.evaluerTableauL(ctx, lg, tb, vals, p, duree, t, nil)
		}
	}
	return f
}

// casesFicheConteneur : Santé (ou État), Processeur, Mémoire, Redémarrages,
// dans la langue lg (valeurs de l déjà écrites dans cette langue).
func (c *Console) casesFicheConteneur(ctx context.Context, lg i18n.Langue, l ligneConteneur, t time.Time) []caseConteneurs {
	sel := `{instance="` + echapperPromQL(l.Machine) + `", name="` + echapperPromQL(l.Nom) + `"}`
	valeur := func(expr string) (float64, bool) {
		ech, err := c.instant(ctx, expr, t)
		if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
			return 0, false
		}
		return ech[0].Valeur, true
	}
	var out []caseConteneurs
	switch {
	case !l.EnMarche:
		k := caseConteneurs{Titre: i18n.T(lg, "État"), Valeur: i18n.T(lg, l.Etat), Texte: i18n.T(lg, "arrêté")}
		if l.CodeSortie != "" {
			k.Texte = texteCodeSortieL(lg, l.CodeSortie)
		}
		if l.ArreteATort() {
			k.Classe = "erreur"
		}
		out = append(out, k)
	case l.ClasseSante == "erreur":
		k := caseConteneurs{Titre: i18n.T(lg, "Santé"), Valeur: i18n.T(lg, "Non sain"), Classe: "erreur", Texte: i18n.T(lg, "test de santé en échec")}
		if l.ProblemeDepuis != "" {
			k.Texte += " · " + l.ProblemeDepuis
		}
		out = append(out, k)
	case l.Sante == "Sain":
		out = append(out, caseConteneurs{Titre: i18n.T(lg, "Santé"), Valeur: i18n.T(lg, "Sain"), Texte: i18n.T(lg, "test de santé réussi")})
	default:
		out = append(out, caseConteneurs{Titre: i18n.T(lg, "Santé"), Valeur: "—", Texte: i18n.T(lg, "pas de test : seul l'état est suivi")})
	}
	cpu := caseConteneurs{Titre: i18n.T(lg, "Processeur"), Valeur: l.CPU, Texte: i18n.T(lg, "d'un cœur")}
	if v, ok := valeur(`max(max_over_time((100 * rate(node_docker_container_cpu_seconds_total` + sel + `[5m]))[24h:5m]))`); ok {
		cpu.Texte += " · " + i18n.Tf(lg, "max 24 h : %s", i18n.Valeur(lg, virgule(formatPct(v))))
	}
	mem := caseConteneurs{Titre: i18n.T(lg, "Mémoire"), Valeur: l.Memoire, Texte: i18n.T(lg, "pas de limite")}
	if !l.EnMarche {
		cpu.Texte, mem.Texte = i18n.T(lg, "arrêté"), i18n.T(lg, "arrêté")
	}
	out = append(out, cpu)
	if l.Limite != "" && l.PctMemoire >= 0 {
		mem.Texte = i18n.Tf(lg, "%d %% de la limite (%s)", l.PctMemoire, l.Limite)
		switch {
		case l.PctMemoire >= 90:
			mem.Classe = "erreur"
		case l.PctMemoire >= 75:
			mem.Classe = "attention"
		}
	}
	out = append(out, mem)
	redem := caseConteneurs{Titre: i18n.T(lg, "Redémarrages"), Valeur: strconv.Itoa(l.Redemarrages), Texte: "24 h"}
	if v, ok := valeur(`max(round(increase(node_docker_container_restart_count` + sel + `[7d])))`); ok {
		redem.Texte += " · " + i18n.Tf(lg, "%s sur 7 j", strconv.FormatFloat(v, 'f', 0, 64))
	}
	if l.OOM {
		redem.Texte += " · " + i18n.T(lg, "tué faute de mémoire")
		redem.Classe = "erreur"
	}
	return append(out, redem)
}

// reErreurLog : mots qui trahissent une erreur dans une ligne sans niveau.
var reErreurLog = regexp.MustCompile(`(?i)\b(error|err|fatal|panic|exception|critical|warn|warning)\b`)

// dernieresErreursConteneur : 3 dernières lignes d'erreur ou d'avertissement
// de ses logs sur 6 h (niveau lu, ou mot « error », « warn »… dans le texte).
func (c *Console) dernieresErreursConteneur(ctx context.Context, machine, nom string, t time.Time) []ligneLogCt {
	if c.opt.Logs == nil {
		return nil
	}
	ctx, fin := context.WithTimeout(ctx, 3*time.Second)
	defer fin()
	res, err := c.chercherLogsOctets(ctx, journaux.Requete{Debut: t.Add(-6 * time.Hour).UnixMilli(), Fin: t.UnixMilli(),
		Champs: map[string]string{"host": machine, "container": nom}, Limite: 300}, 2<<20)
	if err != nil {
		return nil
	}
	var out []ligneLogCt
	for _, l := range res.Lignes { // les plus récentes d'abord
		niveau := l.Champs["level"]
		classe := classeNiveau(niveau)
		if classe == "" {
			m := reErreurLog.FindString(l.Msg)
			if m == "" {
				continue
			}
			if classe = classeNiveau(strings.ToLower(m)); classe == "" {
				classe = "err" // exception, err…
			}
			niveau = "" // le mot est déjà dans le message
		}
		msg := l.Msg
		if r := []rune(msg); len(r) > 200 {
			msg = string(r[:200]) + "…"
		}
		out = append(out, ligneLogCt{Heure: time.UnixMilli(l.T).In(fuseau.Load()).Format("15:04:05"), Niveau: strings.ToUpper(niveau), Classe: classe, Msg: msg})
		if len(out) == 3 {
			break
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 { // ordre chronologique
		out[i], out[j] = out[j], out[i]
	}
	return out
}
