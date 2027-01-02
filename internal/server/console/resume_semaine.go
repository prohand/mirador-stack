// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/notif"
)

// Résumé de la semaine (demande du 27/11, maquette validée) : un message
// d'information, une fois par semaine, sur les canaux de l'info. Une ligne
// n'apparaît que s'il y a quelque chose à dire. Désactivable dans
// Réglages › Notifications. Réglage gardé à part des réglages des
// notifications (clé propre) : un retour à une version d'avant ne les abîme pas.

const (
	cleResume        = "resume.semaine" // réglage (JSON)
	cleResumeDernier = "resume.dernier" // jour du dernier envoi (AAAA-MM-JJ, fuseau de l'interface)
)

// ReglageResume : jour (1 = lundi … 7 = dimanche) et heure d'envoi.
type ReglageResume struct {
	Actif bool   `json:"actif"`
	Jour  int    `json:"jour"`
	Heure string `json:"heure"` // « 08:00 »
	// SansMois : pas de rapport de sécurité le 1er du mois (SPEC § 488).
	SansMois bool `json:"sans_mois,omitempty"`
}

// Jours : noms affichés (index 1 à 7).
var joursResume = []string{"", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi", "dimanche"}

func resumeDefaut() ReglageResume { return ReglageResume{Actif: true, Jour: 1, Heure: "08:00"} }

func (r ReglageResume) valider() error {
	if r.Jour < 1 || r.Jour > 7 {
		return errors.New("jour du résumé : lundi à dimanche")
	}
	if _, _, ok := heureMinute(r.Heure); !ok {
		return errors.New("heure du résumé : HH:MM")
	}
	return nil
}

// NomJour : « lundi ».
func (r ReglageResume) NomJour() string { return joursResume[min(max(r.Jour, 1), 7)] }

// heureMinute : « 08:00 » → 8, 0.
func heureMinute(s string) (int, int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

func (c *Console) lireResume(ctx context.Context) ReglageResume {
	r := resumeDefaut()
	if ok, err := lireJSONReglage(ctx, c.db, cleResume, &r); ok && (err != nil || r.valider() != nil) {
		return resumeDefaut()
	}
	return r
}

func (c *Console) ecrireResume(ctx context.Context, r ReglageResume, qui, ip string, t time.Time) error {
	if err := r.valider(); err != nil {
		return err
	}
	avant := c.lireResume(ctx)
	brut, _ := json.Marshal(r)
	return c.dansTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			cleResume, string(brut), t.Unix(), qui); err != nil {
			return err
		}
		brutAvant, _ := json.Marshal(avant)
		return Auditer(ctx, tx, qui, "resume_semaine", "", string(brutAvant), string(brut), ip, t)
	})
}

// tourResume : appelé chaque minute ; envoie le résumé le jour réglé, à
// partir de l'heure réglée, une seule fois ce jour-là (un serveur redémarré
// à 15 h l'envoie à 15 h, pas le lendemain).
func (c *Console) tourResume(ctx context.Context, t time.Time) {
	if c.informer == nil {
		return
	}
	if c.moment(ctx, t, c.lireResume(ctx), cleResumeDernier, "résumé de la semaine") {
		c.informer(ctx, "resume-semaine", c.texteResume(ctx, t))
	}
}

// moment : est-ce le moment d'un envoi hebdomadaire (jour réglé, heure
// passée, pas encore envoyé ce jour-là) ? Si oui, le jour est noté avant
// l'envoi : un envoi raté n'est pas répété toutes les minutes. Sert au
// résumé de la semaine et au rapport des sauvegardes (SPEC § 236.10).
func (c *Console) moment(ctx context.Context, t time.Time, r ReglageResume, cleDernier, quoi string) bool {
	l := t.In(fuseau.Load())
	jour := int(l.Weekday())
	if jour == 0 {
		jour = 7
	}
	h, m, _ := heureMinute(r.Heure)
	if !r.Actif || jour != r.Jour || l.Hour()*60+l.Minute() < h*60+m {
		return false
	}
	aujourdhui := l.Format("2006-01-02")
	var dernier string
	_ = c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleDernier).Scan(&dernier)
	if dernier == aujourdhui {
		return false
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleDernier, aujourdhui, t.Unix()); err != nil {
		c.journal.Error(quoi, "erreur", err)
		return false
	}
	return true
}

// accorderL : accorder dans une langue (en anglais : texte traduit, puis
// pluriel dès que n n'est pas 1).
func accorderL(l i18n.Langue, n int, texte string) string {
	if l != i18n.EN {
		return accorder(n, texte)
	}
	return i18n.Pluriel(l, float64(n), i18n.T(l, texte))
}

// texteResume : le message, sur les 7 jours qui finissent à fin, dans la
// langue des messages (SPEC § 159).
func (c *Console) texteResume(ctx context.Context, fin time.Time) string {
	loc := fuseau.Load()
	debut := fin.Add(-7 * 24 * time.Hour)
	r, errR := notif.LireReglages(ctx, c.db)
	l := i18n.Lire(r.Langue)
	jour := "02/01"
	if l == i18n.EN {
		jour = "Jan 2"
	}
	var b strings.Builder
	b.WriteString(i18n.Tf(l, "📋 Mirador · semaine du %s au %s", debut.In(loc).Format(jour), fin.Add(-time.Minute).In(loc).Format(jour)) + "\n")
	for _, ligne := range []string{
		c.ligneResumeAlertes(ctx, debut, fin, l),
		c.ligneResumeLongues(l),
		c.ligneResumeDispo(ctx, debut, fin, l),
		c.ligneResumeDisques(ctx, fin, l),
		c.ligneResumeTaches(ctx, debut, fin, l),
		c.ligneResumeMisesAJour(ctx, fin, l),
		c.ligneResumeEcheances(ctx, fin, l),
		c.ligneResumeEcheancesPerso(ctx, fin, l),
		c.ligneResumeSecurite(ctx, debut, fin, l),
		c.ligneResumeFlux(ctx, debut, fin, l),
		c.ligneResumeBlocage(ctx, fin, l),
		c.ligneResumeIntegrations(ctx, fin, l),
		c.ligneResumeMail(ctx, debut, fin, l),
	} {
		if ligne != "" {
			b.WriteString(ligne + "\n")
		}
	}
	if errR == nil && r.Lien != "" {
		b.WriteString(strings.TrimRight(r.Lien, "/") + "/\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// alerteSemaine : une alerte passée en alerte pendant la semaine.
type alerteSemaine struct {
	regle, gravite, machine, objet string
	duree                          time.Duration
}

func (c *Console) alertesSemaine(ctx context.Context, debut, fin time.Time) []alerteSemaine {
	rows, err := c.db.QueryContext(ctx, `SELECT regle, gravite, etiquettes, active_le, fin FROM alertes
		WHERE active_le >= ? AND active_le < ?`, debut.UnixMilli(), fin.UnixMilli())
	if err != nil {
		c.lectureRatee(ctx, "alertes de la période", err)
		return nil
	}
	defer rows.Close()
	var out []alerteSemaine
	for rows.Next() {
		var a alerteSemaine
		var etq string
		var le, f int64
		if rows.Scan(&a.regle, &a.gravite, &etq, &le, &f) != nil {
			continue
		}
		m := map[string]string{}
		_ = json.Unmarshal([]byte(etq), &m)
		for _, k := range []string{"instance", "host", "src_ip"} {
			if m[k] != "" {
				a.machine = m[k]
				break
			}
		}
		for _, k := range []string{"nom", "vm", "groupe", "tache", "cible", "name", "id"} {
			if m[k] != "" {
				a.objet = m[k]
				break
			}
		}
		if f == 0 || f > fin.UnixMilli() {
			f = fin.UnixMilli()
		}
		a.duree = time.Duration(f-le) * time.Millisecond
		out = append(out, a)
	}
	c.lectureRatee(ctx, "alertesSemaine", rows.Err())
	return out
}

func (c *Console) ligneResumeAlertes(ctx context.Context, debut, fin time.Time, l i18n.Langue) string {
	as := c.alertesSemaine(ctx, debut, fin)
	if len(as) == 0 {
		return i18n.T(l, "🔔 Aucune alerte")
	}
	crit := 0
	longue := as[0]
	for _, a := range as {
		if a.gravite == "critical" {
			crit++
		}
		if a.duree > longue.duree {
			longue = a
		}
	}
	s := fmt.Sprintf("🔔 %d %s", len(as), accorderL(l, len(as), "alerte(s)"))
	if crit > 0 {
		s += fmt.Sprintf(" (%d %s)", crit, accorderL(l, crit, "critique(s)"))
	}
	if longue.duree >= time.Minute {
		qui := i18n.Message(l, libelleRegle(longue.regle))
		if longue.machine != "" {
			qui = longue.machine + " · " + qui
		}
		s += " · " + i18n.Tf(l, "la plus longue : %s %s", qui, i18n.Valeur(l, i18n.T(l, dureeArret(int64(longue.duree.Seconds())))))
	}
	return s
}

// ligneResumeDispo : éléments sous 100 % sur la semaine (les 3 pires), même
// calcul que la page Disponibilité (pannes moins maintenances).
func (c *Console) ligneResumeDispo(ctx context.Context, debut, fin time.Time, l i18n.Langue) string {
	r, _ := notif.LireReglages(ctx, c.db)
	pannes := c.pannes(ctx, r.ReglesPanne, debut, fin)
	maint := c.maintenancesMachines(ctx, debut, fin)
	type el struct {
		nom string
		pc  float64
	}
	var els []el
	ajouter := func(cle, nom string, suivi time.Time) {
		d := debut
		if suivi.After(d) {
			d = suivi
		}
		total := fin.Unix() - d.Unix()
		if total <= 0 {
			return
		}
		arret := dureeDans(reunir(retirer(pannes[cle], maint[cle])), d.Unix(), fin.Unix())
		if arret > 0 {
			els = append(els, el{nom, 100 * (1 - float64(arret)/float64(total))})
		}
	}
	nb := 0
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Statut == "approuvee" {
				nb++
				ajouter("m:"+m.Nom, m.Nom, time.Unix(m.CreeLe, 0))
			}
		}
	}
	if ss, err := flotte.LireSondes(ctx, c.db); err == nil {
		for _, s := range ss {
			nb++
			ajouter("s:"+s.Nom, s.Nom, time.Time{})
		}
	}
	if nb == 0 {
		return ""
	}
	if len(els) == 0 {
		return i18n.T(l, "✅ Disponibilité : 100 % partout")
	}
	sort.Slice(els, func(i, j int) bool { return els[i].pc < els[j].pc })
	var parts []string
	for _, e := range els[:min(3, len(els))] {
		parts = append(parts, e.nom+" "+i18n.Valeur(l, pct(e.pc))+" %")
	}
	if len(els) > 3 {
		parts = append(parts, "+ "+strconv.Itoa(len(els)-3))
	}
	return i18n.T(l, "📉 Disponibilité sous 100 % :") + " " + strings.Join(parts, ", ")
}

// ligneResumeDisques : systèmes de fichiers pleins dans moins de 30 jours.
func (c *Console) ligneResumeDisques(ctx context.Context, t time.Time, l i18n.Langue) string {
	p := fusionPrevisions(c.previsionsDisques(ctx, `instance=~".+", `+fsIgnores, t), c.previsionsRAID(ctx, t))
	type d struct {
		cle   string
		jours float64
	}
	var ds []d
	for k, j := range p {
		if j < 30 {
			ds = append(ds, d{k, j})
		}
	}
	if len(ds) == 0 {
		return ""
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].jours < ds[j].jours })
	var parts []string
	for _, x := range ds[:min(3, len(ds))] {
		parts = append(parts, strings.Replace(x.cle, "|", " ", 1)+" ("+i18n.Valeur(l, strconv.Itoa(int(x.jours))+" j")+")")
	}
	if len(ds) > 3 {
		parts = append(parts, "+ "+strconv.Itoa(len(ds)-3))
	}
	return i18n.T(l, "💾 Plein dans moins de 30 j :") + " " + strings.Join(parts, ", ")
}

// reglesTaches : règles des tâches planifiées et des sauvegardes.
var reglesTaches = map[string]bool{"TacheEnEchec": true, "TacheEnEchecCritique": true, "TacheEnRetard": true,
	"TacheEnRetardCritique": true, "TacheAnormale": true, "SauvegardeEnEchec": true, "SauvegardeIllisible": true, "CopieDistanteIllisible": true, "SauvegardeTropAncienne": true,
	// Proxmox, PBS, Veeam et Commvault, modèle « Sauvegarde » : oubliées
	// jusqu'au 31/12 (SPEC § 569), le rapport disait « Aucun échec ».
	"SauvegardeProxmoxEnEchec": true, "SauvegardePBSAncienne": true, "SauvegardeAPIIllisible": true, "DepotSauvegardeHorsLigne": true,
	"SauvegardeIntrouvable": true, "SauvegardeAncienne": true, "SauvegardeTropPetite": true}

func (c *Console) ligneResumeTaches(ctx context.Context, debut, fin time.Time, l i18n.Langue) string {
	vus := map[string]bool{}
	var noms []string
	for _, a := range c.alertesSemaine(ctx, debut, fin) {
		if !reglesTaches[a.regle] {
			continue
		}
		n := strings.Trim(a.machine+" · "+a.objet, " ·")
		if n == "" {
			n = i18n.Message(l, libelleRegle(a.regle))
		}
		if !vus[n] {
			vus[n] = true
			noms = append(noms, n)
		}
	}
	if len(noms) == 0 {
		return ""
	}
	sort.Strings(noms)
	s := i18n.T(l, "🗄️ Tâches et sauvegardes en échec ou en retard :") + fmt.Sprintf(" %d (%s", len(noms), strings.Join(noms[:min(3, len(noms))], ", "))
	if len(noms) > 3 {
		s += ", …"
	}
	return s + ")"
}

func (c *Console) ligneResumeMisesAJour(ctx context.Context, t time.Time, l i18n.Langue) string {
	compter := func(expr string) int {
		n := 0
		if es, err := c.instantParc(ctx, expr, t); err == nil {
			for _, e := range es {
				if e.Valeur > 0 {
					n++
				}
			}
		}
		return n
	}
	sec, redem := compter(exprPaquetsSecurite), compter(exprRedemarrage)
	var parts []string
	if sec > 0 {
		parts = append(parts, i18n.Tf(l, "mises à jour de sécurité : %d %s", sec, accorderL(l, sec, "machine(s)")))
	}
	if redem > 0 {
		parts = append(parts, i18n.Tf(l, "redémarrage requis : %d", redem))
	}
	if len(parts) == 0 {
		return ""
	}
	return "🔒 " + majusculeDebut(parts[0]) + strings.Join(append([]string{""}, parts[1:]...), " · ")
}

func (c *Console) ligneResumeFlux(ctx context.Context, debut, fin time.Time, l i18n.Langue) string {
	if c.opt.Flux == nil || c.opt.Flux.Entrants == nil {
		return ""
	}
	b, err := c.opt.Flux.Entrants.Bilan(ctx, debut, fin, fluxbloques.Filtre{}, 1)
	if err != nil || b.Total == 0 {
		return ""
	}
	s := i18n.T(l, "🧱 Flux bloqués :") + " " + i18n.Valeur(l, nombreLisible(b.Total))
	if b.AvantConnu && b.Avant > 0 {
		// Arrondi comme la page Flux bloqués (même chiffre des deux côtés).
		d := int(math.Round(float64(b.Total-b.Avant) * 100 / float64(b.Avant)))
		signe := "+"
		if d < 0 {
			signe = "−"
			d = -d
		}
		s += " (" + signe + strconv.Itoa(d) + " %)"
	}
	for _, ip := range b.IPs {
		if ip.Nom != fluxbloques.Autres {
			s += " · " + i18n.T(l, "1ʳᵉ adresse") + " " + ip.Nom
			break
		}
	}
	return s
}

// ligneResumeIntegrations (demande du 21/12, SPEC § 259.5) : intégrations
// passées en erreur pendant la semaine (série mirador_integration_etat,
// écrite toutes les 2 min), « encore » pour celles qui le sont toujours.
// Les cartes déjà surveillées par leurs propres règles (sauvegardes,
// sondes…) n'y sont pas : leurs alertes sont dans la première ligne.
// Coût : une sous-requête par semaine, pas de 5 min sur 7 jours (2 016
// points par intégration réglée).
func (c *Console) ligneResumeIntegrations(ctx context.Context, fin time.Time, l i18n.Langue) string {
	semaine, err := c.instant(ctx, `max by (integration, nom) (max_over_time((`+MetriqueIntegration+` == bool 1)[7d:5m]))`, fin)
	if err != nil {
		return ""
	}
	encore := map[string]bool{}
	if es, err := c.instant(ctx, `max by (integration) (last_over_time(`+MetriqueIntegration+`[10m])) == 1`, fin); err == nil {
		for _, e := range es {
			encore[e.Etiquettes.Get("integration")] = true
		}
	}
	var noms []string
	for _, e := range semaine {
		if e.Valeur < 1 {
			continue
		}
		n := e.Etiquettes.Get("nom")
		if n == "" {
			n = e.Etiquettes.Get("integration")
		}
		if encore[e.Etiquettes.Get("integration")] {
			n += " (" + i18n.T(l, "encore") + ")"
		}
		noms = append(noms, n)
	}
	if len(noms) == 0 {
		return ""
	}
	sort.Strings(noms)
	s := i18n.T(l, "🔌 Intégrations en erreur :") + fmt.Sprintf(" %d (%s", len(noms), strings.Join(noms[:min(3, len(noms))], ", "))
	if len(noms) > 3 {
		s += ", …"
	}
	return s + ")"
}
