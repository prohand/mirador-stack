// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"fmt"
	"html"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/cyber"
)

// Types de message.
const (
	TypeAlerte     = "alerte"     // nouvelles alertes (et résolutions du même groupe)
	TypeRappel     = "rappel"     // toujours en cours, non acquittées
	TypeResolution = "resolution" // seulement des fins
)

// Message : ce qui part pour un groupe d'alertes.
type Message struct {
	Le          time.Time
	Groupe      string // clé de regroupement (alertname, instance…)
	GroupeNote  string `json:",omitempty"` // la même, sans secret (groupeNote)
	Gravite     string // la plus haute du groupe
	Type        string
	Actives     []alertes.Alerte // en cours (nouvelles d'abord)
	Nouvelles   int              // les Nouvelles premières de Actives sont nouvelles
	Resolues    []alertes.Alerte
	Dependantes int  // alertes d'équipements dépendants tues à cause de ce groupe
	Son         bool // notification avec son
	// Remplis par l'envoi : canal de secours utilisé, canal en panne.
	Secours, CanalEnPanne string
	// Systeme : message de mirador lui-même (canal en panne, test…), sans alerte.
	Systeme string
	// EnFileDepuis : message gardé en file d'attente (tous les canaux en panne).
	EnFileDepuis time.Time
	// Escalade : alertes pas prises en charge à temps : envoyé aussi sur le
	// canal de secours (SPEC § 30).
	Escalade bool
	// SecoursSeul : escalade que le canal de secours n'a pas prise, gardée en
	// file pour lui seul (les autres canaux l'ont déjà reçue).
	SecoursSeul bool `json:",omitempty"`
	// Site : message d'un site injoignable (toutes ses machines muettes en
	// même temps, SPEC § 39) : mis en forme à part, une ligne par machine.
	Site string
	// Courant : ce site est privé de courant (SPEC § 436).
	Courant *Courant `json:",omitempty"`
	// Textes joints, par alerte (clé : cleAlerte). Noms JSON à part : la
	// version d'avant rangeait par empreinte (anciensTextes), elle relit
	// encore la file après un retour arrière, sans ces textes.
	//
	// Extraits : dernières lignes de logs, remplies juste avant l'envoi
	// (SPEC § 41).
	Extraits map[string][]string `json:"extraits_alertes,omitempty"`
	// Changements : « 12 min avant : 14 paquets mis à jour » par alerte
	// (SPEC § 47), rempli juste avant l'envoi.
	Changements map[string]string `json:"changements_alertes,omitempty"`
	// Causes : cause racine de conteneurs en boucle portée par l'alerte
	// (SPEC § 220).
	Causes map[string]Cause `json:"causes_alertes,omitempty"`
	// Raisons : raison précise par alerte (sonde : « délai dépassé »,
	// SPEC § 224.9), remplie juste avant l'envoi.
	Raisons map[string]string `json:"raisons_alertes,omitempty"`
	// Instables : alertes ouvertes et fermées en boucle → nombre de débuts
	// dans l'heure (SPEC § 224.12), dit une fois.
	Instables map[string]int `json:"instables_alertes,omitempty"`
	// Fois : nombre d'autres passages en alerte de la même alerte (règle et
	// machine) ces 7 derniers jours (SPEC § 224.15).
	Fois map[string]int `json:"fois_alertes,omitempty"`
}

// cleAlerte : clé d'une alerte dans les tables d'un message, ses étiquettes
// en toutes lettres (deux alertes différentes n'ont jamais la même).
func cleAlerte(etq labels.Labels) string { return etq.String() }

// groupeNote : clé d'un groupe, telle qu'elle est notée dans l'historique et
// envoyée au téléphone : adresses sans secret (SPEC § 304). etq : étiquettes
// d'une alerte du groupe (toutes ont les mêmes valeurs de regroupement).
// Regroupées par adresse, deux sondes qui ne diffèrent que par la partie
// retirée gardent deux groupes : le nom de la sonde est ajouté.
func groupeNote(cle string, etq labels.Labels) string {
	montrees, note := alertes.EtiquettesMontrees(etq), cle
	for _, n := range []string{"cible", "nom"} {
		if v := etq.Get(n); v != "" && v != montrees.Get(n) {
			note = strings.ReplaceAll(note, n+"="+v, n+"="+montrees.Get(n))
		}
	}
	if sonde := etq.Get("sonde"); note != cle && sonde != "" {
		note += ",sonde=" + sonde
	}
	return note
}

// groupeMontre : clé notée du groupe (messages sans alerte, ou mis en file
// par une version d'avant : Groupe seul est rempli).
func (m *Message) groupeMontre() string {
	switch {
	case m.GroupeNote != "":
		return m.GroupeNote
	case len(m.Actives) > 0:
		return groupeNote(m.Groupe, m.Actives[0].Etiquettes)
	case len(m.Resolues) > 0:
		return groupeNote(m.Groupe, m.Resolues[0].Etiquettes)
	}
	return m.Groupe
}

// Nb : nombre d'alertes dans le message.
func (m *Message) Nb() int { return len(m.Actives) + len(m.Resolues) }

// Mise en forme, reprise du modèle Telegram actuel (modèle Alertmanager d'origine,
// SPEC § 4.7) avec les ajouts mirador : valeur, durée, lien direct, canal de
// secours.

func pastille(g string) string {
	switch g {
	case alertes.Critique:
		return "🔴"
	case alertes.Avertissement:
		return "🟠"
	}
	return "🔵"
}

// Langue des messages (SPEC § 159) : le français reste la clé, l'anglais
// vient du catalogue (internal/i18n/en/notifications.json).

// deuxPoints : « : » à la française (espace avant), collé en anglais.
func deuxPoints(l i18n.Langue) string {
	if l == i18n.EN {
		return ": "
	}
	return " : "
}

// dateCourte : « 20/11 08:12 » ; en anglais « Nov 20 08:12 ».
func dateCourte(l i18n.Langue, t time.Time) string {
	if l == i18n.EN {
		return t.Format("Jan 2 15:04")
	}
	return t.Format("02/01 15:04")
}

// dureeL : durée dans la langue (« 4 j 2 h », « 4 d 2 h »).
func dureeL(l i18n.Langue, d time.Duration) string {
	return i18n.Valeur(l, durees.Precise(d.Round(time.Second)))
}

// libelleL : libellé lisible d'une règle, traduit s'il est au catalogue
// (le nom technique, lui, ne change jamais).
func libelleL(l i18n.Langue, regle string) string { return i18n.Message(l, alertes.Libelle(regle)) }

// accordL : « (s) » accordés en anglais ; en français, le texte reste tel
// quel (comme avant).
func accordL(l i18n.Langue, n int, s string) string {
	if l != i18n.EN {
		return s
	}
	return i18n.Pluriel(l, float64(n), s)
}

func valeur(v float64) string {
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// Mise : options de mise en forme.
type Mise struct {
	HTML   bool           // HTML de Telegram (sinon texte brut)
	Fuseau *time.Location // heures affichées
	Lien   string         // adresse de l'interface ("" = pas de lien)
	Langue i18n.Langue    // langue des messages (SPEC § 159)
	Max    int            // longueur maximale (0 = sans limite) ; au-delà : coupé proprement
	// Modèles des messages (SPEC § 82) et canal qui envoie ; TitreAPart :
	// le canal montre le titre à part (ntfy, e-mail, téléphone, Gotify).
	Modeles    map[string]Modele
	Canal      string
	TitreAPart bool
	// BlocCode : extraits de logs dans un bloc de code Markdown (« ``` » :
	// Discord, Slack, Mattermost) ; rien de ce qu'ils contiennent n'est
	// alors lu comme mise en forme, lien ou mention (revue du 28/11, M5).
	BlocCode bool
	// SansSon : heures calmes. Les canaux où la gravité décide du son (ntfy,
	// Gotify, Pushover) baissent aussi la priorité ; voir auCalme.
	SansSon bool
}

// extraitOctets : taille maximale des extraits de logs d'une alerte, en
// octets, comptée APRÈS échappement (revue du 28/11, B6 : en HTML, un
// guillemet devient « &#34; », 5 octets ; des logs pleins de guillemets
// dépassaient la limite de Telegram à eux seuls).
const extraitOctets = 1200

// blocLogs : extraits de logs mis en forme et bornés (les lignes les plus
// récentes sont gardées ; une ligne trop longue est raccourcie).
//   - HTML (Telegram, Matrix) : bloc <pre>, texte échappé ;
//   - BlocCode : bloc ``` ; les accents graves des logs sont remplacés par
//     « ˋ » (ils ne peuvent plus fermer le bloc) ;
//   - sinon : lignes en retrait, texte brut.
func blocLogs(lignes []string, o Mise) string {
	prep := func(l string) string {
		switch {
		case o.HTML:
			return html.EscapeString(l)
		case o.BlocCode:
			return strings.ReplaceAll(l, "`", "ˋ")
		}
		return "  " + l
	}
	var garde []string
	reste := extraitOctets
	for i := len(lignes) - 1; i >= 0; i-- {
		p := prep(lignes[i])
		if len(p)+1 > reste {
			if len(garde) > 0 {
				break // plus de place : les lignes plus anciennes sont laissées
			}
			// La plus récente ne tient pas seule : raccourcie (160
			// caractères au plus, la boucle est courte).
			r := []rune(lignes[i])
			for len(r) > 0 && len(p)+1 > reste {
				r = r[:len(r)-1]
				p = prep(string(r) + "…")
			}
			if len(r) == 0 {
				break
			}
		}
		garde = append([]string{p}, garde...)
		reste -= len(p) + 1
	}
	if len(garde) == 0 {
		return ""
	}
	corps := strings.Join(garde, "\n")
	switch {
	case o.HTML:
		return "<pre>" + corps + "</pre>\n"
	case o.BlocCode:
		return "```\n" + corps + "\n```\n"
	}
	return corps + "\n"
}

// neutre : texte venu d'une machine, pour Discord, Slack et Mattermost : ni
// faux lien [texte](adresse), ni début ou fin de bloc de code (SPEC § 320).
func neutre(s string) string {
	return strings.ReplaceAll(sansLiensMarkdown(s), "`", "ˋ")
}

// Texte met un message en forme.
func Texte(m *Message, o Mise) string {
	if o.Fuseau == nil {
		o.Fuseau = time.UTC
	}
	e := func(s string) string {
		if o.HTML {
			return html.EscapeString(s)
		}
		if o.BlocCode {
			return neutre(s)
		}
		return s
	}
	gras := func(s string) string {
		if o.HTML {
			return "<b>" + e(s) + "</b>"
		}
		return e(s)
	}
	ital := func(s string) string {
		if o.HTML {
			return "<i>" + e(s) + "</i>"
		}
		return e(s)
	}
	code := func(s string) string {
		if o.HTML {
			return "<code>" + e(s) + "</code>"
		}
		return e(s)
	}
	l := o.Langue
	dp := deuxPoints(l)
	var b strings.Builder
	if !m.EnFileDepuis.IsZero() {
		fmt.Fprintf(&b, "⏳ %s\n\n", e(i18n.Tf(l, "En attente depuis le %s (tous les canaux étaient en panne)",
			dateCourte(l, m.EnFileDepuis.In(o.Fuseau)))))
	}
	if m.Systeme != "" {
		// Texte écrit par mirador : déjà dans la langue des messages, ou
		// traduit ici s'il est au catalogue.
		b.WriteString(e(i18n.Message(l, m.Systeme)))
		return finir(b.String(), o) // limite du canal, comme les alertes (SPEC § 320)
	}
	if m.CanalEnPanne != "" {
		fmt.Fprintf(&b, "⚠️ %s\n\n", e(i18n.Tf(l, "Envoyé par le canal de secours %s (canal %s en panne)", m.Secours, m.CanalEnPanne)))
	}
	if txt, ok := texteModele(m, o); ok { // modèle de l'administrateur (SPEC § 82)
		b.WriteString(txt)
		return finir(b.String(), o)
	}
	switch {
	case m.Escalade:
		b.WriteString("⏫ " + gras(i18n.T(l, "Escalade")) + dp + e(i18n.T(l, "pas prise en charge à temps")) + "\n\n")
	case m.Type == TypeRappel:
		b.WriteString("🔁 " + gras(i18n.T(l, "Rappel")) + dp + e(i18n.T(l, "toujours en cours")) + "\n\n")
	}
	if m.Courant != nil {
		texteCourant(&b, m, o, e, gras, code)
		return finir(b.String(), o)
	}
	if m.Site != "" {
		texteSite(&b, m, o, e, gras, code)
		return finir(b.String(), o)
	}
	for _, a := range m.Actives {
		cle := cleAlerte(a.Etiquettes)
		depuis := a.ActiveLe
		if depuis.IsZero() {
			depuis = a.Debut
		}
		fmt.Fprintf(&b, "%s %s\n", pastille(a.Gravite), gras(i18n.Message(l, alertes.Libelle(alertes.Libelle(a.Regle)))))
		if a.Resume != "" {
			// Résumé traduit s'il est au catalogue, comme dans l'interface
			// (revue du 19/12, SPEC § 245) ; sinon tel quel.
			b.WriteString(e(i18n.Message(l, a.Resume)) + "\n")
		}
		if a.Description != "" {
			b.WriteString(ital(i18n.Message(l, a.Description)) + "\n")
		}
		if x, ok := cyber.TypeDeRegle(a.Regle, a.Etiquettes.Get); ok { // SPEC § 514
			b.WriteString(e("🎯 "+i18n.Tf(l, "Ressemble à : %s (%s)", i18n.T(l, x.Nom), x.ID)) + "\n")
		}
		if !a.AbsenteDepuis.IsZero() { // SPEC § 46
			fmt.Fprintf(&b, "%s\n", e(i18n.Tf(l, "📡 Données absentes depuis %s (%s) : la machine n'envoie plus rien",
				dateCourte(l, a.AbsenteDepuis.In(o.Fuseau)), dureeL(l, m.Le.Sub(a.AbsenteDepuis)))))
		}
		if a.AvecProcedure && a.ID > 0 && o.Lien != "" {
			b.WriteString(e(i18n.T(l, "📝 Procédure : voir l'alerte")) + "\n")
		}
		if n := m.Instables[cle]; n > 0 { // SPEC § 224.12
			b.WriteString(e("〰️ "+i18n.Tf(l, "Instable : ouverte %d fois en 1 h. Ses prochaines fermetures et réouvertures sont tues ; sa fin sera annoncée après %s de calme.",
				n, dureeL(l, InstableCalme))) + "\n")
		}
		if n := m.Fois[cle]; n > 0 { // SPEC § 224.15
			b.WriteString(e("🔂 "+dejaVue(l, n)) + "\n")
		}
		if r := m.Raisons[cle]; r != "" { // SPEC § 224.9
			b.WriteString(e("🔎 "+i18n.Tf(l, "Raison : %s", i18n.Message(l, r))) + "\n")
		}
		if ch := m.Changements[cle]; ch != "" {
			b.WriteString(e("🔧 "+ch) + "\n")
		}
		if c := m.Causes[cle]; c.Texte != "" { // SPEC § 220
			b.WriteString(e("🔗 "+c.Texte) + "\n")
			if c.Ligne != "" {
				b.WriteString(e(i18n.Tf(l, "📄 Dernière erreur de %s :", c.Conteneur)) + "\n")
				b.WriteString(blocLogs([]string{c.Ligne}, o))
			}
		}
		if lignes := m.Extraits[cle]; len(lignes) > 0 {
			b.WriteString(e(i18n.T(l, "📄 Derniers logs :")) + "\n")
			b.WriteString(blocLogs(lignes, o))
		}
		machine := a.Machine()
		if machine == "" {
			machine = "-"
		}
		if a.SansValeur { // règle oui/non : « valeur 0 » ne dit rien (SPEC § 224.10)
			fmt.Fprintf(&b, "%s · %s\n", code(machine), e(i18n.Tf(l, "depuis %s (%s)",
				dateCourte(l, depuis.In(o.Fuseau)), dureeL(l, m.Le.Sub(depuis)))))
		} else {
			fmt.Fprintf(&b, "%s · %s\n", code(machine), e(i18n.Tf(l, "depuis %s (%s) · valeur %s",
				dateCourte(l, depuis.In(o.Fuseau)), dureeL(l, m.Le.Sub(depuis)), valeur(a.Valeur))))
		}
		if a.AcquitteePar != "" {
			fmt.Fprintf(&b, "✔ %s\n", e(i18n.Tf(l, "acquittée par %s", auteurLisible(a.AcquitteePar))))
		}
		if o.Lien != "" && a.ID > 0 {
			fmt.Fprintf(&b, "%s/alerts/%d\n", e(o.Lien), a.ID)
		}
		b.WriteString("\n")
	}
	for _, a := range m.Resolues {
		cle := cleAlerte(a.Etiquettes)
		fmt.Fprintf(&b, "✅ %s%s%s\n", gras(i18n.T(l, "Résolu")), dp, e(libelleL(l, a.Regle)))
		if a.Resume != "" {
			// Résumé traduit s'il est au catalogue, comme dans l'interface
			// (revue du 19/12, SPEC § 245) ; sinon tel quel.
			b.WriteString(e(i18n.Message(l, a.Resume)) + "\n")
		}
		machine := a.Machine()
		if machine == "" {
			machine = "-"
		}
		duree := ""
		if !a.ActiveLe.IsZero() {
			duree = " (" + i18n.Tf(l, "durée %s", dureeL(l, a.Fin.Sub(a.ActiveLe))) + ")"
		}
		pic := ""
		if a.AuDessus && !a.SansValeur && a.ValeurMax > a.ValeurDebut { // pire moment (SPEC § 224.15)
			pic = " · " + i18n.Tf(l, "pic %s", valeur(a.ValeurMax))
		}
		fmt.Fprintf(&b, "%s · %s%s%s\n", code(machine), i18n.Tf(l, "fin %s", dateCourte(l, a.Fin.In(o.Fuseau))), duree, e(pic))
		if n := m.Fois[cle]; n > 0 {
			b.WriteString(e("🔂 "+dejaVue(l, n)) + "\n")
		}
		if n := m.Instables[cle]; n > 0 { // SPEC § 224.12
			b.WriteString(e("〰️ "+i18n.Tf(l, "Était instable (%d ouvertures en 1 h), calme depuis %s.", n, dureeL(l, InstableCalme))) + "\n")
		}
		b.WriteString("\n")
	}
	if m.Dependantes > 0 {
		fmt.Fprintf(&b, "%s\n", e(accordL(l, m.Dependantes,
			i18n.Tf(l, "(+ %d alerte(s) d'équipements dépendants en silence)", m.Dependantes))))
	}
	return finir(b.String(), o)
}

// finir : retire les lignes vides de la fin et coupe si trop long.
func finir(s string, o Mise) string {
	s = strings.TrimRight(s, "\n")
	if o.Max > 0 && len(s) > o.Max {
		s = couperTexteL(o.Langue, s, o.Max, o.HTML, o.BlocCode)
	}
	return s
}

// texteSite : message d'un site injoignable (SPEC § 39). Une ligne par
// machine plutôt qu'un bloc par alerte : le message reste court, même pour
// un site de 20 machines.
func texteSite(b *strings.Builder, m *Message, o Mise, e, gras, code func(string) string) {
	l := o.Langue
	heure := func(t time.Time) string { return dateCourte(l, t.In(o.Fuseau)) }
	machines := func(as []alertes.Alerte) string {
		noms := make([]string, 0, len(as))
		vu := map[string]bool{}
		for _, a := range as {
			if n := a.Machine(); n != "" && !vu[n] {
				vu[n] = true
				noms = append(noms, n)
			}
		}
		sort.Strings(noms)
		for i := range noms {
			noms[i] = code(noms[i])
		}
		return strings.Join(noms, ", ")
	}
	lien := func() {
		if o.Lien != "" {
			fmt.Fprintf(b, "%s\n", e(o.Lien+"/outages?site="+url.QueryEscape(m.Site)))
		}
	}
	if len(m.Actives) == 0 { // toutes les machines sont revenues
		debut, fin := m.Resolues[0].ActiveLe, m.Resolues[0].Fin
		for _, a := range m.Resolues {
			if d := debutActif(&a); d.Before(debut) || debut.IsZero() {
				debut = d
			}
			if a.Fin.After(fin) {
				fin = a.Fin
			}
		}
		fmt.Fprintf(b, "✅ %s\n", gras(i18n.Tf(l, "Site %s de nouveau joignable", m.Site)))
		fmt.Fprintf(b, "%s\n", e(accordL(l, len(m.Resolues), i18n.Tf(l, "Coupure de %s (%s → %s), %d machine(s) revenue(s) : ",
			dureeL(l, fin.Sub(debut)), heure(debut), heure(fin), len(m.Resolues))))+machines(m.Resolues))
		b.WriteString(e(i18n.T(l, "Les agents renvoient ce qu'ils ont gardé en mémoire (jusqu'à ~19 h) : le bilan est sur la page des coupures.")) + "\n")
		lien()
		return
	}
	depuis := debutActif(&m.Actives[0])
	for _, a := range m.Actives {
		if d := debutActif(&a); d.Before(depuis) {
			depuis = d
		}
	}
	fmt.Fprintf(b, "%s %s\n", pastille(m.Gravite), gras(i18n.Tf(l, "Site %s injoignable", m.Site)))
	fmt.Fprintf(b, "%s\n", e(i18n.Tf(l, "Toutes ses machines se sont tues en même temps : coupure d'internet ou de courant sur le site ? Depuis %s (%s).",
		heure(depuis), dureeL(l, m.Le.Sub(depuis)))))
	fmt.Fprintf(b, "%s %s\n", e(i18n.T(l, "Muettes :")), machines(m.Actives))
	if len(m.Resolues) > 0 {
		fmt.Fprintf(b, "%s %s\n", e(i18n.T(l, "Revenues :")), machines(m.Resolues))
	}
	b.WriteString(e(i18n.T(l, "Un seul message pour le site ; un autre au retour.")) + "\n")
	lien()
}

// couper : garde le début d'un texte brut, sur une fin de ligne, avec une
// mention.
func couper(s string, max int) string { return couperTexte(s, max, false, false) }

// couperTexte : comme couper. En HTML, jamais au milieu d'une balise ni
// d'un bloc ouvert (<pre>, <b>…) : on coupe avant (revue du 28/11, B6 :
// Telegram refusait le message coupé dans un <pre>, et l'alerte était
// perdue). En Markdown (blocCode), jamais au milieu d'un bloc ```.
func couperTexte(s string, max int, enHTML, blocCode bool) string {
	return couperTexteL(i18n.FR, s, max, enHTML, blocCode)
}

// couperTexteL : couperTexte avec la mention dans la langue des messages.
func couperTexteL(l i18n.Langue, s string, max int, enHTML, blocCode bool) string {
	suite := "\n" + i18n.T(l, "… (message coupé, voir l'interface)")
	limite := max - len(suite)
	if limite < 0 {
		limite = 0
	}
	coupe := s[:limite]
	// Entre deux alertes, sinon entre deux lignes, sinon entre deux mots. Jamais
	// dans la première moitié : une ligne vide juste après le titre faisait
	// disparaître toutes les alertes (revue du 02/01).
	for _, entre := range []string{"\n\n", "\n", " "} {
		if i := strings.LastIndex(coupe, entre); i > limite/2 {
			coupe = coupe[:i]
			break
		}
	}
	if enHTML {
		coupe = avantBaliseOuverte(coupe)
	}
	if blocCode && strings.Count(coupe, "```")%2 == 1 {
		coupe = coupe[:strings.LastIndex(coupe, "```")]
	}
	return strings.ToValidUTF8(strings.TrimRight(coupe, "\n"), "") + suite
}

// avantBaliseOuverte : texte HTML raccourci pour qu'aucune balise n'y reste
// ouverte (coupé avant la première balise non fermée) ni coupée en deux
// (« <pr », « &#3 »). Dans le HTML de Texte, tout « < » et tout « & »
// venus du texte sont échappés : chaque « < » est une vraie balise.
func avantBaliseOuverte(s string) string {
	if i := strings.LastIndexByte(s, '<'); i >= 0 && !strings.Contains(s[i:], ">") {
		s = s[:i]
	}
	if i := strings.LastIndexByte(s, '&'); i >= 0 && !strings.Contains(s[i:], ";") {
		s = s[:i]
	}
	type ouverte struct {
		nom string
		pos int
	}
	var pile []ouverte
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			break
		}
		j += i
		k := strings.IndexByte(s[j:], '>')
		if k < 0 {
			break
		}
		k += j
		balise := s[j+1 : k]
		if nom, ferme := strings.CutPrefix(balise, "/"); ferme {
			for n := len(pile) - 1; n >= 0; n-- {
				if pile[n].nom == nom {
					pile = pile[:n]
					break
				}
			}
		} else if !strings.HasSuffix(balise, "/") {
			nom, _, _ := strings.Cut(balise, " ")
			pile = append(pile, ouverte{nom, j})
		}
		i = k + 1
	}
	if len(pile) > 0 {
		s = s[:pile[0].pos]
	}
	return s
}

// dejaVue : « déjà vue 1 fois ces 7 derniers jours ».
func dejaVue(l i18n.Langue, n int) string {
	if n == 1 {
		return i18n.T(l, "Déjà vue 1 fois ces 7 derniers jours")
	}
	return i18n.Tf(l, "Déjà vue %d fois ces 7 derniers jours", n)
}

// auteurLisible : « web:admin » → « admin » dans un message.
func auteurLisible(qui string) string { return strings.TrimPrefix(qui, "web:") }
