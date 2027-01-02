// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/texte"
)

// Rapport de la semaine des sauvegardes (SPEC § 236.10, retour du 17/12) :
// un message d'information, une fois par semaine, sur les canaux de l'info.
// Même mécanique que le résumé de la semaine (jour, heure, un envoi par
// jour) ; désactivable sur la page Sauvegardes, et coupé avec le module.
// Contenu : l'état de la page au moment de l'envoi (échecs, retards, VM
// sans copie récente, stockage, base du serveur).

const (
	cleRapportSauv        = "sauvegardes.rapport"         // réglage (JSON)
	cleRapportSauvDernier = "sauvegardes.rapport.dernier" // jour du dernier envoi
	groupeRapportSauv     = "rapport-sauvegardes"
	maxNomsRapport        = 3 // noms cités par ligne, puis « … »
)

// rapportSauvDefaut : actif, le lundi à 8 h 30 (après le résumé de 8 h).
func rapportSauvDefaut() ReglageResume { return ReglageResume{Actif: true, Jour: 1, Heure: "08:30"} }

func (c *Console) lireRapportSauv(ctx context.Context) ReglageResume {
	r := rapportSauvDefaut()
	if ok, err := lireJSONReglage(ctx, c.db, cleRapportSauv, &r); ok && (err != nil || r.valider() != nil) {
		return rapportSauvDefaut()
	}
	return r
}

func (c *Console) ecrireRapportSauv(ctx context.Context, r ReglageResume, qui, ip string, t time.Time) error {
	if err := r.valider(); err != nil {
		return err
	}
	avant := c.lireRapportSauv(ctx)
	brut, _ := json.Marshal(r)
	return c.dansTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			cleRapportSauv, string(brut), t.Unix(), qui); err != nil {
			return err
		}
		brutAvant, _ := json.Marshal(avant)
		return Auditer(ctx, tx, qui, "sauvegardes_rapport", "", string(brutAvant), string(brut), ip, t)
	})
}

// tourRapportSauv : appelé chaque minute ; rien si le module Sauvegardes
// est coupé ou le rapport désactivé.
func (c *Console) tourRapportSauv(ctx context.Context, t time.Time) {
	if c.informer == nil || !c.sauvegardesActif() {
		return
	}
	if c.moment(ctx, t, c.lireRapportSauv(ctx), cleRapportSauvDernier, "rapport des sauvegardes") {
		c.informer(ctx, groupeRapportSauv, c.texteRapportSauv(ctx, t))
	}
}

// texteRapportSauv : le message, dans la langue des messages. Les données
// sont celles de la page, lues sans requête web (requête fabriquée, sans
// session ni filtre).
func (c *Console) texteRapportSauv(ctx context.Context, t time.Time) string {
	r, errR := notif.LireReglages(ctx, c.db)
	l := i18n.Lire(r.Langue)
	hr, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/backups", nil)
	q := &req{r: hr, s: &auth.Session{}, t: t, l: l}
	d := c.donneesVueSauvegardes(q)
	loc := fuseau.Load()
	jour := "02/01"
	if l == i18n.EN {
		jour = "Jan 2"
	}
	var b strings.Builder
	b.WriteString(i18n.Tf(l, "💾 Mirador · sauvegardes, semaine du %s au %s",
		t.Add(-7*24*time.Hour).In(loc).Format(jour), t.Add(-time.Minute).In(loc).Format(jour)) + "\n")
	lignes := []string{
		i18n.Tf(l, "✅ %d %s · réussies sur 24 h : %d", len(d.Lignes), accorderL(l, len(d.Lignes), "sauvegarde(s)"), d.NbReussies24),
		ligneRapport(l, "❌ En échec :", nomsSauv(d.Lignes, sauvEchec)),
		ligneRapport(l, "⏰ En retard :", nomsSauv(d.Lignes, sauvRetard)),
		ligneRapport(l, "⚠️ Durée ou taille inhabituelle :", nomsSauv(d.Lignes, sauvAttention)),
		ligneRapport(l, "🖥️ VM ou machines sans copie récente :", nomsCopies(d.Copies)),
		ligneRapport(l, "🚫 Sans aucune sauvegarde :", nomsSans(d)),
		ligneRapport(l, "🏠 Sans copie récente hors du site :", nomsSansHorsSite(d.HorsSite)),
		ligneRapport(l, "✋ Sauvegarde manuelle à refaire :", nomsManuelles(d.Manuelles)),
		ligneRapport(l, "🧪 Essai de restauration à faire :", nomsEssais(d.Essais)),
		ligneRapport(l, "📦 Stockage à regarder :", nomsStockage(l, d.Stockages)),
	}
	tout := true
	for i, s := range lignes {
		if s == "" {
			continue
		}
		if i > 0 {
			tout = false
		}
		b.WriteString(s + "\n")
	}
	if d.relevesIllisibles { // sans page ni session : dit ici
		tout = false
		b.WriteString("⚠️ " + i18n.T(l, texteRelevesIllisibles) + "\n")
	}
	// Base du serveur mirador : seulement si elle pose question.
	if d.ServeurQuand == "" || len(d.ServeurNote) > 1 && d.ServeurNote[1] != "chaque jour" {
		tout = false
		s := i18n.T(l, "🗄️ Base du serveur Mirador :") + " "
		if d.ServeurQuand == "" {
			s += i18n.T(l, "la base du serveur n'est pas sauvegardée")
		} else {
			s += i18n.T(l, "dernière réussie") + " " + d.ServeurQuand + " · " + i18n.T(l, d.ServeurNote[1])
		}
		b.WriteString(s + "\n")
	}
	if tout {
		b.WriteString(i18n.T(l, "👍 Rien à signaler") + "\n")
	}
	if errR == nil && r.Lien != "" {
		b.WriteString(strings.TrimRight(r.Lien, "/") + "/backups\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// ligneRapport : « ❌ En échec : 2 (pve1 · vzdump, nas · borg) » ; vide
// s'il n'y a personne.
func ligneRapport(l i18n.Langue, titre string, noms []string) string {
	if len(noms) == 0 {
		return ""
	}
	cites := make([]string, 0, maxNomsRapport)
	for _, n := range noms[:min(maxNomsRapport, len(noms))] {
		cites = append(cites, texte.Ligne(n, 80)) // nom venu d'une machine
	}
	s := i18n.T(l, titre) + fmt.Sprintf(" %d (%s", len(noms), strings.Join(cites, ", "))
	if len(noms) > maxNomsRapport {
		s += ", …"
	}
	return s + ")"
}

// nomsSauv : « machine · sauvegarde » des lignes d'une catégorie (déjà
// triées par la page).
func nomsSauv(ls []ligneSauv, categorie string) []string {
	var out []string
	for _, x := range ls {
		if x.Categorie == categorie {
			out = append(out, strings.Trim(x.Machine+" · "+x.Nom, " ·"))
		}
	}
	return out
}

// nomsCopies : VM ou machines dont la dernière copie est en échec, absente
// ou en retard (les anciennes, sans doute supprimées, sont tues).
func nomsCopies(cs []copieVM) []string {
	var out []string
	for _, x := range cs {
		if x.Classe == "erreur" || x.Classe == "attention" {
			out = append(out, strings.TrimSpace(x.Groupe+" "+x.Nom))
		}
	}
	return out
}

// nomsSans : VM sans travail de sauvegarde, puis machines sans sauvegarde
// connue (couverture).
func nomsSans(d vueSauvegardes) []string {
	var out []string
	for _, v := range d.SansSauvegarde {
		out = append(out, strings.TrimSpace(v.ID+" "+v.Nom))
	}
	for _, m := range d.MachinesSans {
		out = append(out, m.Nom)
	}
	return out
}

// nomsManuelles : machines sauvegardées à la main dont le rappel est passé
// (SPEC § 238).
func nomsManuelles(ms []machineManuelle) []string {
	var out []string
	for _, m := range ms {
		if m.ARefaire {
			out = append(out, strings.Trim(m.Nom+" · "+m.Quoi, " ·"))
		}
	}
	return out
}

// nomsStockage : datastores presque pleins, pleins bientôt, ou dont la
// vérification ou le nettoyage a échoué.
func nomsStockage(l i18n.Langue, ss []stockageSauv) []string {
	var out []string
	for _, s := range ss {
		var pb []string
		if s.Classe == "erreur" || s.Classe == "attention" {
			pb = append(pb, fmt.Sprintf("%d %%", s.Pct))
		}
		if s.PleinBientot && s.PleinDans != "" {
			pb = append(pb, i18n.Tf(l, "plein dans %s", s.PleinDans))
		}
		switch {
		case s.Verif == nil:
		case s.Verif.Absent:
			pb = append(pb, i18n.T(l, "aucune vérification vue"))
		case !s.Verif.OK:
			pb = append(pb, i18n.T(l, "vérification en échec"))
		case s.Verif.Ancien:
			pb = append(pb, i18n.T(l, "vérification ancienne"))
		}
		switch {
		case s.GC == nil:
		case s.GC.Absent:
			pb = append(pb, i18n.T(l, "aucun nettoyage vu"))
		case !s.GC.OK:
			pb = append(pb, i18n.T(l, "nettoyage en échec"))
		case s.GC.Ancien:
			pb = append(pb, i18n.T(l, "nettoyage ancien"))
		}
		switch {
		case s.Elagage == nil:
		case !s.Elagage.OK:
			pb = append(pb, i18n.T(l, "élagage en échec"))
		case s.Elagage.Ancien:
			pb = append(pb, i18n.T(l, "élagage ancien"))
		}
		if len(pb) > 0 {
			out = append(out, s.Machine+" / "+s.Nom+" : "+strings.Join(pb, " · "))
		}
	}
	return out
}
