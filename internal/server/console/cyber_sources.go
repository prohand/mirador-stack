// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/transparence"
)

// Page « Cybersécurité », points ajoutés le 26/12 : domaines (SPEC § 394 et
// 395), sauvegardes (§ 397), clés SSH (§ 398), Windows (§ 399) et images
// Docker (§ 400).

const (
	cleNomsCles     = "cyber.noms_cles"
	maxNomsCles     = 500
	maxClesMontrees = 100
	rsaFaible       = 2048
	vieillesSignat  = 7 * unJour
	exprClesSSH     = `max by (instance, compte, genre, taille, empreinte) (last_over_time(mirador_cle_ssh_info[1h]))`
)

// Instant : lecteurParc donne les métriques du parc aux autres paquets.
func (l lecteurParc) Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error) {
	return l.c.instantParc(ctx, expr, t)
}

// --- Domaines ----------------------------------------------------------------------

const titreNomsNouveaux = "Nouveaux noms dans les certificats publics"

// domainesCyber : serveurs DNS changés, registre, adresse des sites et
// certificats inconnus.
func (c *Console) domainesCyber(ctx context.Context, t time.Time) []groupeCyber {
	ns := groupeCyber{Gravite: "erreur", Titre: "Serveurs DNS d'un domaine changés",
		Aide: "Qui tient les serveurs DNS tient le domaine : site, mails, certificats. Si c'est vous : « C'est voulu ». Sinon : se connecter tout de suite chez le bureau d'enregistrement, remettre les bons serveurs, changer le mot de passe et activer la double authentification."}
	dns := c.lireDNSPublic(ctx).Domaines
	for d, x := range dns {
		if n, ok := dernierNS(x); ok {
			ns.Lignes = append(ns.Lignes, ligneCyber{Objet: d, Texte: n.Apres, Depuis: time.Unix(n.Le, 0), Cle: coupeCle("ns|" + d + "|" + n.Apres),
				Lien: lienDomaine(d) + "#changements", Voir: "Voir le domaine"})
		}
	}
	registre, sansVerrou := c.registreCyber(ctx)
	adresses, perdus := c.sitesCyber(ctx, dns)
	grave := groupeCyber{Gravite: "attention", Titre: "Certificats créés par une autorité jamais vue",
		Aide: "Souvent un hébergeur ou un CDN qu'on vient d'ajouter : « C'est voulu ». Sinon, quelqu'un a pu se faire passer pour votre domaine : vérifier le DNS, puis demander à l'autorité d'annuler le certificat. Un enregistrement CAA limite les autorités permises."}
	noms := groupeCyber{Gravite: "info", Titre: titreNomsNouveaux,
		Aide: "Un certificat a été créé pour un nom jamais vu, par une autorité habituelle : presque toujours un nouveau service à vous. Tout le monde peut lire ces noms."}
	if c.CertificatsActifs() {
		m, err := transparence.Lire(ctx, c.db)
		c.lectureRatee(ctx, "certificats publics", err)
		for d, x := range m {
			for _, y := range x.Nouveaux {
				l := ligneCyber{Objet: d, Texte: y.Autorite + " · " + strings.Join(y.Noms, ", "), Depuis: time.Unix(y.Vu, 0), Cle: coupeCle("certif|" + d + "|" + y.ID),
					Lien: lienDomaine(d) + "#certificats", Voir: "Voir les certificats"}
				if y.Fin < t.Unix() {
					continue
				}
				if y.Grave() {
					grave.Lignes = append(grave.Lignes, l)
				} else {
					noms.Lignes = append(noms.Lignes, l)
				}
			}
		}
	}
	return []groupeCyber{ns, registre, adresses, grave, perdus, noms, sansVerrou}
}

// dernierNS : dernier changement de serveurs DNS, s'il n'a pas été remis
// comme avant depuis.
func dernierNS(x dnspublic.Domaine) (n dnspublic.Changement, ok bool) {
	origine := ""
	for _, y := range x.Changements { // du plus récent au plus ancien, ou l'inverse
		if y.Quoi != "NS" {
			continue
		}
		if !ok || y.Le > n.Le {
			n = y
		}
		ok = true
	}
	if !ok {
		return n, false
	}
	vieux := n.Le
	for _, y := range x.Changements {
		if y.Quoi == "NS" && y.Le <= vieux {
			vieux, origine = y.Le, y.Avant
		}
	}
	return n, origine != n.Apres
}

// --- Sauvegardes (SPEC § 397) --------------------------------------------------------

// cacheSauvCyber : la page Sauvegardes lit beaucoup ; dix minutes suffisent
// ici (le compteur du menu est refait toutes les minutes).
type cacheSauvCyber struct {
	mu     sync.Mutex
	expire time.Time
	gs     []groupeCyber
}

func (c *Console) sauvegardesCyber(ctx context.Context, t time.Time) []groupeCyber {
	if !c.sauvegardesActif() {
		return nil
	}
	c.sauvCyber.mu.Lock()
	defer c.sauvCyber.mu.Unlock()
	if t.Before(c.sauvCyber.expire) && t.After(c.sauvCyber.expire.Add(-10*time.Minute)) {
		return clonerGroupes(c.sauvCyber.gs)
	}
	sans := groupeCyber{Gravite: "attention", Titre: "Machines sans sauvegarde",
		Aide: "Après un rançongiciel ou une panne, il ne reste que les sauvegardes. Sauvegardée autrement ou sans intérêt : l'écrire sur la page Sauvegardes, ou « C'est voulu »."}
	vieilles := groupeCyber{Gravite: "attention", Titre: "Sauvegardes en échec ou en retard",
		Aide: "Pas de copie récente : en cas d'incident, tout ce qui a changé depuis serait perdu."}
	seules := groupeCyber{Gravite: "info", Titre: "Une seule copie de sauvegarde",
		Aide: "Un rançongiciel cherche d'abord les sauvegardes. Garder une deuxième copie ailleurs (autre site, stockage qu'on ne peut pas supprimer) : règle « 3-2-1 »."}
	suivi, lectures := suivreLectures(ctx)
	hr, _ := http.NewRequestWithContext(suivi, http.MethodGet, "/backups", nil)
	d := c.donneesVueSauvegardes(&req{r: hr, s: &auth.Session{}, t: t, l: i18n.FR})
	const page, voir = "/backups", "Sauvegardes"
	// Aucune sauvegarde lue nulle part : un seul point, pas un par machine.
	aucune := groupeCyber{Gravite: "attention", Titre: "Aucune sauvegarde connue",
		Aide: "Mirador reconnaît Proxmox Backup Server, vzdump, Veeam, restic, borg et les tâches qui ont « sauvegarde » dans leur nom. Déjà en place autrement : le dire sur la page Sauvegardes."}
	if len(d.MachinesSans) > 0 && d.NbSuivies == 0 && len(d.Copies) == 0 && len(d.SansSauvegarde) == 0 && len(d.Manuelles) == 0 {
		aucune.Lignes = []ligneCyber{{Texte: "machines sans sauvegarde visible", Cle: "sauv-rien|parc", Lien: page, Voir: voir}}
		d.MachinesSans = nil
	}
	for _, m := range d.MachinesSans {
		sans.Lignes = append(sans.Lignes, ligneCyber{Machine: m.Nom, Cle: coupeCle("sauv|" + m.Nom), Lien: page, Voir: voir})
	}
	for _, v := range d.SansSauvegarde {
		sans.Lignes = append(sans.Lignes, ligneCyber{Machine: v.Machine, Objet: strings.TrimSpace(v.Type + " " + v.ID + " " + v.Nom), Texte: "dans aucun travail de sauvegarde",
			Suivi: "sauv-vm|" + v.ID, Lien: page, Voir: voir})
	}
	for _, x := range d.Copies {
		objet := premierTexte(x.Nom, x.Groupe)
		l := ligneCyber{Objet: objet, Texte: x.Etat, Lien: page + "#copies", Voir: voir}
		switch {
		case x.Classe == "erreur" || x.Classe == "attention":
			l.Suivi = "sauv-vm|" + x.Groupe + "|" + objet
			vieilles.Lignes = append(vieilles.Lignes, l)
		case x.Classe == "ok" && x.NbCopies() == 1:
			l.Texte, l.Cle = x.Ou[0], coupeCle("sauv-une|"+x.Groupe+"|"+objet)
			seules.Lignes = append(seules.Lignes, l)
		}
	}
	gs := []groupeCyber{aucune, sans, vieilles, seules}
	if lectures.ratee.Load() {
		noterLecture(ctx, errors.New("sauvegardes illisibles"))
		return gs
	}
	c.sauvCyber.gs, c.sauvCyber.expire = clonerGroupes(gs), t.Add(10*time.Minute)
	return gs
}

// clonerGroupes : lirePointsCyber retire des lignes de ce qu'il reçoit.
func clonerGroupes(gs []groupeCyber) []groupeCyber {
	out := slices.Clone(gs)
	for i := range out {
		out[i].Lignes = slices.Clone(out[i].Lignes)
	}
	return out
}

// --- Clés SSH (SPEC § 398) -------------------------------------------------------------

type accesCle struct{ Machine, Compte string }

type cleSSH struct {
	Empreinte, Genre string
	Taille           int
	Nom              string
	Faible           bool
	Courte           bool // à remplacer avant fin 2027 (SPEC § 576)
	Acces            []accesCle
	NbMachines       int
	Reste            int // accès pas montrés
}

// Court : début de l'empreinte, assez pour la reconnaître.
func (k cleSSH) Court() string {
	s := strings.TrimPrefix(k.Empreinte, "SHA256:")
	return s[:min(len(s), 12)]
}

func (k cleSSH) Type() string {
	switch {
	case k.Genre == "autre":
		return "type inconnu"
	case k.Taille > 0 && k.Genre != "ed25519":
		return strings.ToUpper(k.Genre) + " " + strconv.Itoa(k.Taille)
	case k.Genre == "ed25519":
		return "Ed25519"
	}
	return strings.ToUpper(k.Genre)
}

type vueCles struct {
	Cles     []cleSSH
	Total    int
	Machines int // machines dont les clés sont lues
	Ailleurs []clesAilleurs
}

func cleFaible(genre string, taille int) bool {
	return genre == "dsa" || genre == "rsa" && taille > 0 && taille < rsaFaible
}

// cleCourte : courbe de moins de 384 bits (Ed25519, ECDSA 256), à ne plus
// utiliser après 2027 (avis du NIST du 30/12/2026, SPEC § 576).
func cleCourte(genre string, taille int) bool {
	return genre == "ed25519" || genre == "ecdsa" && taille > 0 && taille < 384
}

// clesCourtesCyber : une ligne par clé, pas par compte : la même clé ouvre
// souvent tout le parc, et c'est elle qu'on remplace.
func (c *Console) clesCourtesCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Clés SSH à remplacer avant fin 2027",
		Aide: "Clé Ed25519 ou ECDSA de 256 bits : pas d'attaque connue, mais à ne plus utiliser après 2027 (avis du NIST). En créer une neuve (« ssh-keygen -t ecdsa -b 384 »), l'ajouter, l'essayer, puis retirer l'ancienne."}
	for _, k := range c.toutesClesSSH(ctx, t) {
		if !k.Courte {
			continue
		}
		var ou []string
		for _, a := range k.Acces {
			if n := len(ou); n == 0 || ou[n-1] != a.Machine {
				ou = append(ou, a.Machine)
			}
		}
		texte := k.Type() + " · " + strings.Join(ou[:min(len(ou), 3)], ", ")
		if len(ou) > 3 {
			texte += " (+" + strconv.Itoa(len(ou)-3) + ")"
		}
		g.Lignes = append(g.Lignes, ligneCyber{Objet: premierTexte(k.Nom, k.Court()), Texte: texte, Cle: "cle-courte|" + k.Empreinte,
			Lien: "/cybersecurity?vue=connexions#cles", Voir: "Voir les clés"})
	}
	return g
}

// clesSSHCyber : clés trop faibles, une ligne par compte.
func (c *Console) clesSSHCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Clés SSH trop faibles",
		Aide: "Clé DSA, ou RSA de moins de 2048 bits : elle peut être cassée. En créer une neuve (« ssh-keygen -t ecdsa -b 384 »), l'ajouter, l'essayer, puis retirer l'ancienne de ~/.ssh/authorized_keys."}
	for _, e := range c.lireCyber(ctx, "clés SSH", exprClesSSH, t) {
		m, compte, genre, emp := e.Etiquettes.Get("instance"), e.Etiquettes.Get("compte"), e.Etiquettes.Get("genre"), e.Etiquettes.Get("empreinte")
		taille, _ := strconv.Atoi(e.Etiquettes.Get("taille"))
		if m == "" || !cleFaible(genre, taille) {
			continue
		}
		k := cleSSH{Empreinte: emp, Genre: genre, Taille: taille}
		g.Lignes = append(g.Lignes, ligneCyber{Machine: m, Objet: compte, Texte: k.Type() + " · " + k.Court(), Cle: coupeCle("cle-faible|" + m + "|" + compte + "|" + emp),
			Lien: "/cybersecurity?vue=connexions#cles", Voir: "Voir les clés"})
	}
	return g
}

// toutesClesSSH : chaque clé et ce qu'elle ouvre, la plus répandue d'abord.
func (c *Console) toutesClesSSH(ctx context.Context, t time.Time) (out []cleSSH) {
	noms := map[string]string{}
	_, err := lireJSONReglage(ctx, c.db, cleNomsCles, &noms)
	c.lectureRatee(ctx, "cybersécurité : noms des clés", err)
	par := map[string]*cleSSH{}
	for _, e := range c.lireCyber(ctx, "clés SSH", exprClesSSH, t) {
		emp, m := e.Etiquettes.Get("empreinte"), e.Etiquettes.Get("instance")
		if emp == "" || m == "" || c.anciensNoms()[m] != "" {
			continue
		}
		k := par[emp]
		if k == nil {
			taille, _ := strconv.Atoi(e.Etiquettes.Get("taille"))
			k = &cleSSH{Empreinte: emp, Genre: e.Etiquettes.Get("genre"), Taille: taille, Nom: noms[emp]}
			k.Faible, k.Courte = cleFaible(k.Genre, k.Taille), cleCourte(k.Genre, k.Taille)
			par[emp] = k
		}
		k.Acces = append(k.Acces, accesCle{m, e.Etiquettes.Get("compte")})
	}
	for _, k := range par {
		slices.SortFunc(k.Acces, func(a, b accesCle) int {
			return cmp.Or(comparerNaturel(a.Machine, b.Machine), cmp.Compare(a.Compte, b.Compte))
		})
		vues := map[string]bool{}
		for _, a := range k.Acces {
			vues[a.Machine] = true
		}
		k.NbMachines = len(vues)
		out = append(out, *k)
	}
	slices.SortFunc(out, func(a, b cleSSH) int {
		if a.Faible != b.Faible {
			return map[bool]int{true: -1, false: 1}[a.Faible]
		}
		return cmp.Or(cmp.Compare(b.NbMachines, a.NbMachines), cmp.Compare(a.Nom, b.Nom), cmp.Compare(a.Empreinte, b.Empreinte))
	})
	return out
}

// vueClesSSH : le tableau « qui ouvre quoi ».
func (c *Console) vueClesSSH(ctx context.Context, t time.Time) (v vueCles) {
	v.Cles = c.toutesClesSSH(ctx, t)
	machines := map[string]bool{}
	for i := range v.Cles {
		k := &v.Cles[i]
		for _, a := range k.Acces {
			machines[a.Machine] = true
		}
		if n := len(k.Acces); n > 12 {
			k.Acces, k.Reste = k.Acces[:12], n-12
		}
	}
	v.Total, v.Machines = len(v.Cles), len(machines)
	v.Cles = v.Cles[:min(len(v.Cles), maxClesMontrees)]
	v.Ailleurs = c.clesAilleurs(ctx, t)
	return v
}

// clesAilleurs : machine où d'autres clés peuvent ouvrir sans être vues
// (SPEC § 402).
type clesAilleurs struct {
	Machine  string
	Pourquoi []string
}

var motifsAilleurs = map[string]string{
	"commande": "un programme donne les clés (AuthorizedKeysCommand)", "certificats": "certificats SSH acceptés (TrustedUserCAKeys)",
	"match": "réglage à part pour certains comptes (Match)", "reseau": "dossiers personnels sur le réseau", "motif": "plus de cinq fichiers de clés", "trop": "trop de comptes ou de clés pour tout lire",
}

func (c *Console) clesAilleurs(ctx context.Context, t time.Time) (out []clesAilleurs) {
	par := map[string][]string{}
	for _, e := range c.lireCyber(ctx, "clés SSH", `max by (instance, motif) (last_over_time(mirador_cles_ssh_ailleurs[1h]))`, t) {
		m, texte := e.Etiquettes.Get("instance"), motifsAilleurs[e.Etiquettes.Get("motif")]
		if m != "" && texte != "" && c.anciensNoms()[m] == "" {
			par[m] = append(par[m], texte)
		}
	}
	for m, l := range par {
		slices.Sort(l)
		out = append(out, clesAilleurs{m, l})
	}
	slices.SortFunc(out, func(a, b clesAilleurs) int { return comparerNaturel(a.Machine, b.Machine) })
	return out
}

var reEmpreinteSSH = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

// postNomCle : nom donné à une clé (« portable de Léa ») ; vide : retiré.
func (c *Console) postNomCle(q *req) {
	const vers = "/cybersecurity?vue=connexions#cles"
	ctx, f := q.r.Context(), champs{q}
	emp, nom := f.texte("empreinte"), strings.TrimSpace(f.texte("nom"))
	if !reEmpreinteSSH.MatchString(emp) || len([]rune(nom)) > 60 || strings.ContainsAny(nom, "\r\n") {
		c.retour(q, vers, errors.New("nom de 60 caractères au plus"), "")
		return
	}
	c.verrouCyber.Lock()
	defer c.verrouCyber.Unlock()
	noms := map[string]string{}
	_, err := lireJSONReglage(ctx, c.db, cleNomsCles, &noms)
	if err == nil && nom != "" && noms[emp] == "" && len(noms) >= maxNomsCles {
		err = errors.New("trop de clés nommées : en retirer quelques-unes")
	}
	if err == nil {
		if noms[emp] = nom; nom == "" {
			delete(noms, emp)
		}
		var brut []byte
		if brut, err = json.Marshal(noms); err == nil {
			err = c.ecrireReglageAudite(ctx, cleNomsCles, string(brut), "cle_ssh_nom", emp+" : "+nom, q)
		}
	}
	c.retour(q, vers, err, "nom de la clé enregistré")
}

// --- Windows (SPEC § 399) ----------------------------------------------------------------

func (c *Console) windowsCyber(ctx context.Context, t time.Time) []groupeCyber {
	av := groupeCyber{Gravite: "attention", Titre: "Windows : antivirus arrêté",
		Aide: "Sécurité Windows › Protection contre les virus et menaces : l'activer. Un antivirus coupé sans raison est souvent le premier geste d'un intrus."}
	sig := groupeCyber{Gravite: "attention", Titre: "Windows : antivirus pas à jour depuis une semaine",
		Aide: "« Update-MpSignature » dans PowerShell (administrateur) force la mise à jour. Si elle échoue : Windows Update est peut-être bloqué."}
	disque := groupeCyber{Gravite: "info", Titre: "Windows : disque pas chiffré",
		Aide: "Ordinateur portable volé : tout se lit sans mot de passe. BitLocker (Windows Pro) ou « Chiffrement de l'appareil » ; garder la clé de récupération ailleurs que sur la machine."}
	coupes := map[string]bool{}
	ligne := func(genre, m string) ligneCyber {
		return ligneCyber{Machine: m, Cle: genre + m, Lien: lienMachine(m), Voir: "Voir la machine"}
	}
	for _, e := range c.lireCyber(ctx, "antivirus", `max by (instance) (last_over_time(mirador_windows_antivirus_ok[1h])) == 0`, t) {
		if m := e.Etiquettes.Get("instance"); m != "" {
			coupes[m] = true
			av.Lignes = append(av.Lignes, ligne("win-av|", m))
		}
	}
	for _, e := range c.lireCyber(ctx, "antivirus", `max by (instance) (last_over_time(mirador_windows_antivirus_signatures_timestamp_seconds[1h]))`, t) {
		le := time.Unix(int64(e.Valeur), 0)
		if m := e.Etiquettes.Get("instance"); m != "" && !coupes[m] && t.Sub(le) > vieillesSignat {
			l := ligne("win-sig|", m)
			l.Raisons = []raisonCyber{{"dernière mise à jour", le.In(fuseau.Load()).Format("02/01/2006")}}
			sig.Lignes = append(sig.Lignes, l)
		}
	}
	for _, e := range c.lireCyber(ctx, "chiffrement", `max by (instance) (last_over_time(mirador_windows_disque_chiffre[1h])) == 0`, t) {
		if m := e.Etiquettes.Get("instance"); m != "" {
			disque.Lignes = append(disque.Lignes, ligne("win-disque|", m))
		}
	}
	return []groupeCyber{av, sig, disque}
}

// --- Images Docker (SPEC § 400) -------------------------------------------------------------

func (c *Console) imagesCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Images Docker : une version plus récente est publiée",
		Aide: "Même étiquette, contenu plus récent : souvent des corrections de sécurité. « docker compose pull », puis « docker compose up -d ». Lire les notes de version avant une base de données."}
	for _, x := range c.imagesAnciennes(ctx, t) {
		g.Lignes = append(g.Lignes, ligneCyber{Machine: x.Machine, Objet: x.Nom, Texte: x.Image, Cle: coupeCle("img|" + x.Machine + "|" + x.Nom),
			Lien: "/containers/" + url.PathEscape(x.Machine) + "/" + url.PathEscape(x.Nom), Voir: "Voir le conteneur"})
	}
	return g
}
