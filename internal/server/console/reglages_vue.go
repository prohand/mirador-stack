// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/majserveur"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/certsyslog"
	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/version"
)

// Réglages, Utilisateurs et Sécurité plus clairs (SPEC § 38) : l'état du
// moment sur chaque carte, un bilan de sécurité, des pastilles. Tout est lu
// en base à l'affichage ; rien de plus n'est collecté ni gardé.

// etatsServeur : version en service, dernière publiée (si déjà lue, sans
// appel réseau) et issue de la dernière mise à jour.
func (c *Console) etatsServeur(q *req) []pastilleEtat {
	ps := []pastilleEtat{{q.T("version") + " " + version.Version, ""}}
	c.derniere.mu.Lock()
	derniere := c.derniere.version
	c.derniere.mu.Unlock()
	if derniere != "" && majserveur.ValiderVersion(version.Version) == nil {
		if majserveur.Comparer(derniere, version.Version) > 0 {
			ps = append(ps, pastilleEtat{q.Tf("%s disponible", derniere), "attention"})
		} else {
			ps = append(ps, pastilleEtat{q.T("à jour"), "ok"})
		}
	}
	if c.opt.MajEtat != "" {
		var e majserveur.Etat
		if majserveur.LireJSON(filepath.Join(c.opt.MajEtat, majserveur.NomEtat), &e) == nil && e.Etat == majserveur.EtatEchec {
			ps = append(ps, pastilleEtat{q.T("dernière mise à jour en échec"), "erreur"})
		}
	}
	return ps
}

// pastilleEtat : un petit texte d'état sur une carte (classe : ok,
// attention, erreur, ou vide pour neutre).
type pastilleEtat struct {
	Texte, Classe string
}

// etatCarte : état d'une page de Réglages, montré à côté de son lien.
type etatCarte struct {
	Pastilles []pastilleEtat
	Jauge     int    // 0 à 100, -1 = pas de jauge
	Texte     string // place prise
}

// donneesReglages : page d'accueil des Réglages.
type donneesReglages struct {
	Etats  map[string]etatCarte // par clé de section (notifications, conservation…)
	Cartes []carteReglages
}

// carteReglages : une carte par groupe d'onglets, avec toutes ses pages
// (SPEC § 584 ; avant : une carte par page, 17 en tout).
type carteReglages struct {
	Titre, Icone, Teinte string
	Lignes               []ligneReglages
}

// ligneReglages : une page, et le plus important de son état.
type ligneReglages struct {
	Titre, Href, Aide string
	Texte, Classe     string // Classe vide : texte simple, sans pastille
	Detail            string // l'état en entier (au survol)
}

func (c *Console) pageReglages(q *req) {
	d := c.donneesReglages(q)
	d.Cartes = cartesReglages(q, d.Etats, c.olvidActive(q.r.Context()), q.admin())
	c.rendre(q, "reglages", "Réglages", "reglages", d)
}

// cartesReglages range les pages par groupe, dans l'ordre des onglets.
func cartesReglages(q *req, etats map[string]etatCarte, olvid, admin bool) (out []carteReglages) {
	for _, g := range groupesReglages {
		k := carteReglages{Titre: q.T(g), Icone: iconesReglages[g][0], Teinte: iconesReglages[g][1]}
		for _, s := range slices.Concat(sectionsReglages, pagesLieesReglages) {
			if s.Groupe != g || (s.Cle == "olvid" && !olvid) || (!admin && reglagesAdmin[s.Href]) {
				continue
			}
			l := ligneReglages{Titre: q.T(s.Titre), Href: s.Href, Aide: q.T(s.Aide)}
			if s.Titre == g { // « Fonctions » dans la carte « Fonctions »
				l.Titre = q.T("Toutes les fonctions")
			}
			l.Texte, l.Classe, l.Detail = etats[s.Cle].resume()
			k.Lignes = append(k.Lignes, l)
		}
		if len(k.Lignes) > 0 {
			out = append(out, k)
		}
	}
	return out
}

// resume : la pastille la plus grave ; sinon la première verte ; sinon tous les
// textes. detail : tout, s'il y a plus à dire.
func (e etatCarte) resume() (texte, classe, detail string) {
	var tous []string
	if e.Texte != "" {
		tous = append(tous, e.Texte)
	}
	for _, p := range e.Pastilles {
		tous = append(tous, p.Texte)
	}
	detail = strings.Join(tous, " · ")
	switch {
	case e.Jauge >= 90:
		return e.Texte, "erreur", detail
	case e.Jauge >= 75:
		return e.Texte, "attention", detail
	}
	for _, cl := range []string{"erreur", "attention", "ok"} {
		if i := slices.IndexFunc(e.Pastilles, func(p pastilleEtat) bool { return p.Classe == cl }); i >= 0 {
			return e.Pastilles[i].Texte, cl, detail
		}
	}
	if e.Texte != "" {
		return e.Texte, "", detail
	}
	return detail, "", detail
}

func (c *Console) donneesReglages(q *req) donneesReglages {
	ctx := q.r.Context()
	d := donneesReglages{Etats: map[string]etatCarte{}}
	sans := func(p ...pastilleEtat) etatCarte { return etatCarte{Pastilles: p, Jauge: -1} }

	// Notifications : principal (et son état), secours, mode.
	if r, err := notif.LireReglages(ctx, c.db); err == nil {
		var ps []pastilleEtat
		pannes := map[string]bool{}
		if c.opt.Postier != nil {
			etats, _, _ := c.opt.Postier.Etat()
			for _, e := range etats {
				pannes[e.Nom] = e.EnPanne
			}
		}
		switch {
		case r.Canaux.Principal == "", len(canauxActifs(r.Canaux)) == 0:
			ps = append(ps, pastilleEtat{q.T("aucun canal"), "erreur"})
		case !slices.Contains(canauxActifs(r.Canaux), r.Canaux.Principal):
			// Choisi comme principal mais pas réglé : vert à tort avant (SPEC § 274).
			ps = append(ps, pastilleEtat{majusculeDebut(r.Canaux.Principal) + " " + q.T("pas réglé"), "erreur"})
		case pannes[r.Canaux.Principal]:
			ps = append(ps, pastilleEtat{majusculeDebut(r.Canaux.Principal) + " " + q.T("en panne"), "erreur"})
		default:
			ps = append(ps, pastilleEtat{majusculeDebut(r.Canaux.Principal) + " " + q.T("principal"), "ok"})
		}
		if r.Canaux.Secours == "" {
			ps = append(ps, pastilleEtat{q.T("pas de secours"), "attention"})
		} else {
			ps = append(ps, pastilleEtat{q.T("secours") + " " + r.Canaux.Secours, ""})
		}
		if r.Mode == "actif" {
			ps = append(ps, pastilleEtat{q.T("envoi actif"), ""})
		} else {
			ps = append(ps, pastilleEtat{q.T("mode ombre : rien n'est envoyé"), "attention"})
		}
		d.Etats["notifications"] = sans(ps...)
	}

	// Conservation : place prise sur le plafond total.
	if cons, err := LireConservation(ctx, c.db); err == nil {
		var pris int64
		if c.opt.Metriques != nil {
			b, a := c.opt.Metriques.Taille()
			pris += b + a
		}
		if c.opt.Logs != nil {
			pris += c.opt.Logs.Taille()
		}
		e := etatCarte{Jauge: -1}
		// Un plafond à 0 veut dire « sans plafond » pour cette partie : la
		// jauge n'a alors pas de sens (relecture du 21/11 : elle comptait
		// toute la place prise contre les seuls plafonds posés).
		if plafond := cons.MaxBrut + cons.MaxAgrege + cons.MaxLogs; cons.MaxBrut > 0 && cons.MaxAgrege > 0 && cons.MaxLogs > 0 {
			e.Jauge = min(100, int(math.Round(100*float64(pris)/float64(plafond))))
			e.Texte = q.Tf("%s pris sur %s", q.V(tailleLisible(pris)), q.V(tailleLisible(plafond)))
		} else {
			e.Texte = q.Tf("%s (sans plafond)", q.V(tailleLisible(pris)))
		}
		d.Etats["conservation"] = e
	}

	// Sauvegardes : dernière réussie, et rien depuis plus de 2 jours.
	{
		var ps []pastilleEtat
		if r, err := sauvegarde.LireReglages(ctx, c.db); err == nil && !r.Actif {
			ps = append(ps, pastilleEtat{q.T("planification arrêtée"), "attention"})
		}
		switch e, ok, _ := sauvegarde.DerniereReussie(ctx, c.db); {
		case !ok:
			ps = append(ps, pastilleEtat{q.T("aucune sauvegarde réussie"), "attention"})
		case q.t.Sub(time.Unix(e.Fin, 0)) > 48*time.Hour:
			ps = append(ps, pastilleEtat{q.T("dernière") + " " + q.V(depuis(e.Fin*1000)), "attention"})
		default:
			ps = append(ps, pastilleEtat{q.T("dernière") + " " + q.V(depuis(e.Fin*1000)), "ok"})
		}
		d.Etats["sauvegardes"] = sans(ps...)
	}

	// Certificats des collecteurs : le plus proche de sa fin.
	if cols, err := certsyslog.ListerCollecteurs(ctx, c.db); err == nil {
		var ps []pastilleEtat
		fin := int64(0)
		erreur := false
		for _, col := range cols {
			if col.Etat.Erreur != "" {
				erreur = true
			}
			if col.Etat.Fin > 0 && (fin == 0 || col.Etat.Fin < fin) {
				fin = col.Etat.Fin
			}
		}
		switch {
		case len(cols) == 0:
			ps = append(ps, pastilleEtat{q.T("pas de collecteur"), ""})
		case fin == 0:
			ps = append(ps, pastilleEtat{q.T("aucun certificat obtenu"), ""})
		default:
			jours := int(time.Unix(fin, 0).Sub(q.t).Hours() / 24)
			classe := "ok"
			if jours < 14 {
				classe = "attention"
			}
			ps = append(ps, pastilleEtat{q.Tf("valable %d j", jours), classe})
		}
		if erreur {
			ps = append(ps, pastilleEtat{q.T("erreur de renouvellement"), "erreur"})
		}
		d.Etats["certificats"] = sans(ps...)
	}

	// Sites, types et groupes : tailles des listes.
	l := c.lireListes(ctx)
	// nombre : « 3 sites », accordé dans la langue de la page.
	nombre := func(n int, format string) string { return accorderTexteL(q.l, q.Tf(format, n)) }
	d.Etats["sites"] = sans(pastilleEtat{nombre(len(l.Sites), "%d site(s)"), ""},
		pastilleEtat{nombre(len(l.Types), "%d type(s)"), ""},
		pastilleEtat{nombre(len(l.Groupes), "%d groupe(s)"), ""})

	// Interface : fuseau ; adresses à renseigner.
	{
		ri := lireInterface(ctx, c.db)
		ps := []pastilleEtat{{ri.Fuseau, ""}}
		if ri.Ingestion == "" {
			ps = append(ps, pastilleEtat{q.T("adresse d'ingestion vide"), "attention"})
		}
		if rn, err := notif.LireReglages(ctx, c.db); err == nil && rn.Lien == "" {
			ps = append(ps, pastilleEtat{q.T("pas de lien dans les messages"), ""})
		}
		d.Etats["interface"] = sans(ps...)
	}

	// Export : dernier export (journal d'audit).
	{
		var le int64
		_ = c.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(le), 0) FROM audit WHERE action = 'export_configuration'`).Scan(&le)
		if le == 0 {
			d.Etats["export"] = sans(pastilleEtat{q.T("dernier export : jamais"), ""})
		} else {
			d.Etats["export"] = sans(pastilleEtat{q.T("dernier export") + " " + q.V(depuis(le*1000)), ""})
		}
	}

	// Cartes qui n'avaient pas d'état (revue de l'interface du 11/12, SPEC
	// § 192). Rien n'est demandé au réseau ici : la dernière version publiée
	// n'est montrée que si la page « Mise à jour du serveur » l'a déjà lue.
	d.Etats["serveur"] = sans(c.etatsServeur(q)...)
	if r := lireStatut(ctx, c.db); r.Actif {
		d.Etats["statut"] = sans(pastilleEtat{q.T("active"), "ok"}, pastilleEtat{nombre(len(r.Applications), "%d application(s)"), ""})
	} else {
		d.Etats["statut"] = sans(pastilleEtat{q.T("désactivée"), ""})
	}
	if r, _ := lireDomotique(ctx, c.db); r.Actif {
		d.Etats["domotique"] = sans(pastilleEtat{q.T("activé"), "ok"})
	} else {
		d.Etats["domotique"] = sans(pastilleEtat{q.T("désactivé"), ""})
	}
	if ipam.Actif(ctx, c.db) {
		d.Etats["ipam"] = sans(pastilleEtat{q.T("activé"), "ok"})
	} else {
		d.Etats["ipam"] = sans(pastilleEtat{q.T("désactivé"), ""})
	}
	switch o := c.lireOIDC(ctx); {
	case o.pret():
		d.Etats["sso"] = sans(pastilleEtat{q.T("active"), "ok"})
	case o.Actif:
		d.Etats["sso"] = sans(pastilleEtat{q.T("incomplète : bouton caché"), "attention"})
	default:
		d.Etats["sso"] = sans(pastilleEtat{q.T("désactivée"), ""})
	}

	// Fonctions : nombre de cases cochées (SPEC § 283).
	{
		n, total := 0, 0
		dl := donneesFonctions{Geo: c.etatGeoIP("")}
		dl.CVEEtat, _ = cve.LireEtat(ctx, c.db)
		var ps []pastilleEtat
		for _, g := range c.groupesFonctions(q, lireInterface(ctx, c.db), &dl) {
			for _, l := range g.Lignes {
				if l.Champ == "" {
					continue
				}
				total++
				if l.Coche {
					n++
				}
				if l.Etat.Classe == "erreur" {
					ps = append(ps, pastilleEtat{q.T(l.Titre) + " " + q.T("en erreur"), "erreur"})
				}
			}
		}
		d.Etats["fonctions"] = sans(append([]pastilleEtat{{q.Tf("%d activées sur %d", n, total), ""}}, ps...)...)
	}

	// Accès : comptes et points de sécurité à regarder.
	if us, err := auth.ListerUtilisateurs(ctx, c.db); err == nil {
		d.Etats["utilisateurs"] = sans(pastilleEtat{nombre(len(us), "%d compte(s)"), ""})
		if s, err := LireSecurite(ctx, c.db); err == nil {
			n := 0
			for _, p := range bilanSecurite(s, us, c.codesSeulAdmin(ctx, us)) {
				if !p.OK {
					n++
				}
			}
			if n > 0 {
				d.Etats["securite"] = sans(pastilleEtat{nombre(n, "%d point(s) à regarder"), "attention"})
			} else {
				d.Etats["securite"] = sans(pastilleEtat{q.T("rien à signaler"), "ok"})
			}
		}
	}
	return d
}

// --- Sécurité : bilan --------------------------------------------------------

// pointBilan : une ligne du bilan de sécurité (OK = rien à faire).
type pointBilan struct {
	OK          bool
	Texte, Lien string
}

// codesSeulAdmin : codes de secours qui restent au seul administrateur actif
// (SPEC § 597). -1 : plusieurs administrateurs, 2FA pas encore créée (déjà dit
// sur sa propre ligne), ou lecture impossible.
func (c *Console) codesSeulAdmin(ctx context.Context, us []auth.Utilisateur) int {
	var seul *auth.Utilisateur
	for i := range us {
		if us[i].Desactive || us[i].Role != auth.RoleAdmin {
			continue
		}
		if seul != nil {
			return -1
		}
		seul = &us[i]
	}
	if seul == nil || seul.TOTP == "" {
		return -1
	}
	n, err := auth.CodesSecoursRestants(ctx, c.db, seul.ID)
	if err != nil {
		c.lectureRatee(ctx, "sécurité : codes de secours", err)
		return -1
	}
	return n
}

// bilanSecurite : ce qui va bien et ce qui est à regarder, d'après les
// réglages et les comptes. Seulement des faits déjà en base. codes : ceux qui
// restent au seul administrateur (codesSeulAdmin).
func bilanSecurite(s Securite, us []auth.Utilisateur, codes int) []pointBilan {
	out := []pointBilan{{OK: true, Texte: "2FA obligatoire pour tous les comptes"}}
	var sans2FA []string
	admins := 0
	for _, u := range us {
		if u.Desactive {
			continue
		}
		if u.TOTP == "" {
			sans2FA = append(sans2FA, u.Nom)
		}
		if u.Role == auth.RoleAdmin {
			admins++
		}
	}
	if len(sans2FA) > 0 {
		out = append(out, pointBilan{Texte: fmt.Sprintf("%d %s pas encore créé sa 2FA (%s) : à faire à la première connexion",
			len(sans2FA), accorderVerbe(len(sans2FA), "compte(s) n'a(ont)"), strings.Join(sans2FA, ", ")), Lien: "/users"})
	}
	switch {
	case admins == 1 && codes == 0:
		out = append(out, pointBilan{Texte: "Un seul administrateur, et aucun code de secours : sans son téléphone, il ne peut plus entrer. En créer dans « Mon compte »", Lien: "/account#secours"})
	case admins == 1:
		out = append(out, pointBilan{OK: true, Texte: "Un seul administrateur : garder ses codes de secours à l'abri (« Mon compte »)", Lien: "/account"})
	}
	switch {
	case strings.TrimSpace(s.IPs) == "" && s.FiltreProxy:
		out = append(out, pointBilan{OK: true, Texte: "Adresses filtrées par le proxy (déclaré dans « Accès »)", Lien: "#acces"})
	case strings.TrimSpace(s.IPs) == "":
		out = append(out, pointBilan{Texte: "Interface ouverte à toutes les adresses : la limiter dans « Accès » ci-dessous, ou cocher « Adresses déjà filtrées par le proxy »", Lien: "#acces"})
	default:
		out = append(out, pointBilan{OK: true, Texte: "Interface limitée aux adresses autorisées"})
	}
	out = append(out, pointBilan{OK: true, Texte: fmt.Sprintf("Verrouillage après %d échecs, pendant %s", s.Echecs, dureeCourte(time.Duration(s.Verrou)))})
	out = append(out, pointBilan{OK: true, Texte: fmt.Sprintf("Sessions fermées après %s sans activité, %s au plus",
		dureeCourte(time.Duration(s.Inactivite)), dureeCourte(time.Duration(s.DureeMax)))})
	return out
}

// accorderVerbe : remplace « (ont) » selon le nombre (« 1 compte n'a »,
// « 2 comptes n'ont »).
func accorderVerbe(n int, texte string) string {
	if n >= 2 {
		return strings.ReplaceAll(strings.ReplaceAll(texte, "a(ont)", "ont"), "(s)", "s")
	}
	return strings.ReplaceAll(strings.ReplaceAll(texte, "a(ont)", "a"), "(s)", "")
}

// --- Utilisateurs --------------------------------------------------------------

// ligneUtilisateur : un compte et ce qui protège sa connexion.
type ligneUtilisateur struct {
	auth.Utilisateur
	Passkeys, Secours int
	Moi               bool
	Acces             auth.Perimetre // accès limité (SPEC § 176), vide = tout le parc
}

// Choisi : ce site (ou ce groupe) fait-il partie de l'accès du compte ?
func (l ligneUtilisateur) Choisi(sorte, valeur string) bool {
	return l.Acces.Sorte == sorte && slices.Contains(l.Acces.Valeurs, valeur)
}

type donneesUtilisateurs struct {
	Lignes            []ligneUtilisateur
	Listes            ListesMachines // sites et groupes proposés pour l'accès limité (SPEC § 176)
	Admins, Sans2FA   int
	Actifs, Desactive int
}

func (c *Console) donneesUtilisateurs(q *req) (donneesUtilisateurs, error) {
	ctx := q.r.Context()
	us, err := auth.ListerUtilisateurs(ctx, c.db)
	var d donneesUtilisateurs
	d.Listes = c.lireListes(ctx)
	for _, u := range us {
		l := ligneUtilisateur{Utilisateur: u, Moi: u.Nom == q.u.Nom, Acces: auth.PerimetreDe(u)}
		// Valeurs gardées mais plus dans les listes (site renommé) : proposées
		// quand même, cochées, pour pouvoir les retirer.
		for _, v := range l.Acces.Valeurs {
			if l.Acces.Sorte == auth.PerimetreSite && !slices.Contains(d.Listes.Sites, v) {
				d.Listes.Sites = append(d.Listes.Sites, v)
			}
			if l.Acces.Sorte == auth.PerimetreGroupe && !slices.Contains(d.Listes.Groupes, v) {
				d.Listes.Groupes = append(d.Listes.Groupes, v)
			}
		}
		if pk, err := auth.ListerPasskeys(ctx, c.db, u.ID); err == nil {
			l.Passkeys = len(pk)
		}
		l.Secours, _ = auth.CodesSecoursRestants(ctx, c.db, u.ID)
		if u.Desactive {
			d.Desactive++
		} else {
			d.Actifs++
			if u.Role == auth.RoleAdmin {
				d.Admins++
			}
			if u.TOTP == "" {
				d.Sans2FA++
			}
		}
		d.Lignes = append(d.Lignes, l)
	}
	return d, err
}

// --- Sécurité : durées saisies avec leur unité -------------------------------

// enUnite : durée affichée dans l'unité du champ (« 30 » pour 30 min) si
// elle tombe juste, sinon telle quelle (« 1h30m »).
func enUnite(d alertes.Duree, unite string) string {
	u := uniteDuree(unite)
	if u > 0 && time.Duration(d)%u == 0 {
		return strconv.FormatInt(int64(time.Duration(d)/u), 10)
	}
	return d.String()
}

func uniteDuree(unite string) time.Duration {
	switch unite {
	case "min":
		return time.Minute
	case "h":
		return time.Hour
	case "j":
		return 24 * time.Hour
	}
	return 0
}

// lireDureeUnite : un nombre seul est compté dans l'unité du champ ; une
// durée écrite (« 90m », « 1h30m ») est toujours acceptée.
func lireDureeUnite(r *http.Request, champ, unite string) (alertes.Duree, error) {
	v := strings.TrimSpace(r.PostFormValue(champ))
	if n, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64); err == nil && uniteDuree(unite) > 0 {
		if !(n >= 0 && n <= 1e6) { // « NaN » compris
			return 0, fmt.Errorf("%s : nombre hors limites", champ)
		}
		return alertes.Duree(time.Duration(n * float64(uniteDuree(unite)))), nil
	}
	d, err := alertes.LireDuree(v)
	if err != nil {
		return 0, fmt.Errorf("%s : nombre de %s, ou durée (ex. 30m, 12h)", champ, unite)
	}
	return d, nil
}
