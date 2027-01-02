// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/portsinternet"
)

// Suite de la page « Cybersécurité » : ports vus d'Internet (SPEC § 367),
// sudo sans mot de passe (§ 368), systèmes en fin de support et machines à
// redémarrer (§ 369), HTTPS trop ancien (§ 370).

const cheminInternet = "/cybersecurity?vue=internet"

func (c *Console) lireCyber(ctx context.Context, quoi, expr string, t time.Time) []alertes.Echantillon {
	l, err := c.instantParc(ctx, expr, t)
	c.lectureRatee(ctx, "cybersécurité : "+quoi, err)
	return l
}

// sudoCyber : comptes qui deviennent root sans mot de passe. Changé depuis
// moins d'une heure : la valeur la plus récente compte.
func (c *Console) sudoCyber(ctx context.Context, t time.Time) []groupeCyber {
	tout := groupeCyber{Gravite: "attention", Titre: "sudo sans mot de passe",
		Aide: "Un programme lancé par ce compte devient root sans rien demander. Retirer « NOPASSWD: » dans /etc/sudoers ou /etc/sudoers.d (avec visudo). Courant sur un VPS (compte créé par l'hébergeur) ou pour Ansible : si c'est voulu, « C'est voulu »."}
	peu := groupeCyber{Gravite: "info", Titre: "sudo sans mot de passe, pour quelques commandes seulement",
		Aide: "Normal pour une sauvegarde ou une supervision. À vérifier : aucune de ces commandes ne doit pouvoir lancer un autre programme ni écrire un fichier au choix."}
	// Une règle retirée reste lisible une heure : seul le dernier envoi compte.
	dernier := map[string]float64{}
	for _, e := range c.lireCyber(ctx, "sudo", `max by (instance) (max_over_time(timestamp(mirador_taches_systeme_lues)[1h:5m]))`, t) {
		dernier[e.Etiquettes.Get("instance")] = e.Valeur
	}
	for _, e := range c.lireCyber(ctx, "sudo", `max by (instance, compte, tout, commandes) (max_over_time(timestamp(mirador_sudo_sans_mot_de_passe)[1h:5m]))`, t) {
		m, compte := e.Etiquettes.Get("instance"), e.Etiquettes.Get("compte")
		if m == "" || compte == "" || e.Valeur < dernier[m] {
			continue
		}
		l := ligneCyber{Machine: m, Objet: compte, Lien: lienMachine(m), Voir: "Voir la machine"}
		if e.Etiquettes.Get("tout") != "true" {
			l.Raisons = []raisonCyber{{"commandes permises", e.Etiquettes.Get("commandes")}}
			l.entiere = "sudo-peu|" + m + "|" + compte + "|" + e.Etiquettes.Get("commandes")
			l.Cle = coupeCle(l.entiere) // une commande de plus : à revoir
			peu.Lignes = append(peu.Lignes, l)
			continue
		}
		l.Raisons = []raisonCyber{{Texte: "toutes les commandes"}}
		if compte == "ALL" {
			l.Raisons = []raisonCyber{{Texte: "tous les comptes, toutes les commandes"}}
		}
		l.Cle, l.ClePartout = coupeCle("sudo|"+m+"|"+compte), coupeCle("sudo*|"+compte)
		tout.Lignes = append(tout.Lignes, l)
	}
	return []groupeCyber{tout, peu}
}

// supportCyber : systèmes qui ne reçoivent plus de corrections, ou bientôt.
// Dates de l'inventaire (rien si « Échéances » est masqué).
func (c *Console) supportCyber(ctx context.Context, t time.Time) []groupeCyber {
	fini := groupeCyber{Gravite: "attention", Titre: "Systèmes qui ne reçoivent plus de corrections",
		Aide: "Fin de support passée : les nouvelles failles ne seront pas corrigées. Prévoir une montée de version. Support payant en plus (ESM, ELTS) : écrire sa date sur la fiche de la machine."}
	bientot := groupeCyber{Gravite: "info", Titre: "Fin de support dans moins de trois mois"}
	for _, e := range c.echeances(ctx, i18n.FR, "", t) {
		l := ligneCyber{Machine: e.Machine, Texte: strings.TrimSpace(e.Systeme + " · " + e.Support.ISO()), Lien: lienMachine(e.Machine), Voir: "Voir la machine"}
		switch {
		case e.Support.Passee():
			l.Cle = coupeCle("support|" + e.Machine + "|" + e.Support.ISO())
			fini.Lignes = append(fini.Lignes, l)
		case e.Support.Proche():
			l.Suivi = "support-bientot"
			bientot.Lignes = append(bientot.Lignes, l)
		}
	}
	return []groupeCyber{fini, bientot}
}

func (c *Console) redemarrageCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Machines à redémarrer",
		Aide: "Une mise à jour (noyau, bibliothèque) ne protège qu'après le redémarrage : en attendant, l'ancienne version tourne encore."}
	for _, e := range c.lireCyber(ctx, "redémarrages", exprRedemarrage+" == 1", t) {
		if m := e.Etiquettes.Get("instance"); m != "" {
			g.Lignes = append(g.Lignes, ligneCyber{Machine: m, Suivi: "redemarrer", Lien: lienMachine(m) + "#paquets", Voir: "Mises à jour"})
		}
	}
	return g
}

// tlsCyber : sites des sondes HTTPS qui acceptent encore TLS 1.0 ou 1.1.
func (c *Console) tlsCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Sites qui acceptent un HTTPS trop ancien",
		Aide: "TLS 1.0 et 1.1 sont abandonnés depuis 2021. nginx : « ssl_protocols TLSv1.2 TLSv1.3; ». Apache : « SSLProtocol -all +TLSv1.2 +TLSv1.3 ». HAProxy : « ssl-min-ver TLSv1.2 ». Refait une fois par jour : la ligne part au prochain test."}
	es, err := c.instantParc(ctx, `max by (sonde, cible) (last_over_time(mirador_sonde_tls_ancien[`+fenetreSondes+`])) == 1`, t)
	c.lectureRatee(ctx, "cybersécurité : TLS", err)
	for _, e := range es {
		nom, cible := e.Etiquettes.Get("sonde"), e.Etiquettes.Get("cible")
		if u, err := url.Parse(cible); err == nil && u.Host != "" {
			cible = u.Host // sans le chemin, qui peut porter un jeton
		}
		g.Lignes = append(g.Lignes, ligneCyber{Cle: coupeCle("tls|" + nom), Objet: nom, Texte: cible, Lien: "/probes/" + url.PathEscape(nom), Voir: "Voir la sonde"})
	}
	return g
}

// p256Cyber : sites dont une autorité de certification a une clé P-256, que
// Chrome et Edge refusent à partir du 15 mars 2027 (SPEC § 607). D'abord ceux
// dont le certificat sert encore ce jour-là, puis ceux à renouveler avant.
func (c *Console) p256Cyber(ctx context.Context, t time.Time) []groupeCyber {
	refuses := groupeCyber{Gravite: "attention", Titre: "Sites que Chrome refusera dès le 15 mars 2027",
		Aide:     "L'autorité qui a signé leur certificat a une clé P-256. Chrome et Edge afficheront une erreur, même si le certificat est encore valable. La clé du site n'est pas en cause.",
		Corriger: "Refaire le certificat chez une autorité en P-384 ou RSA (Let's Encrypt, par exemple). Certificat donné par un CDN comme Cloudflare : c'est lui qui le change."}
	avant := groupeCyber{Gravite: "info", Titre: "Autorité P-256 : certificats à renouveler avant le 15 mars 2027",
		Aide: "Ce certificat finit avant que Chrome ne refuse ces autorités : rien à faire, sauf si le suivant vient encore d'une autorité P-256. Mirador le dira."}
	derniere := func(serie string) string {
		return `max by (instance, sonde, cible) (last_over_time(` + serie + `[` + fenetreSondes + `]))`
	}
	es, err := c.instantParc(ctx, derniere("mirador_sonde_certificat_fin_timestamp_seconds")+` and `+derniere("mirador_sonde_autorite_p256"), t)
	c.lectureRatee(ctx, "cybersécurité : autorités P-256", err)
	vus := map[string]bool{}
	for _, e := range es {
		nom, cible := e.Etiquettes.Get("sonde"), e.Etiquettes.Get("cible")
		if vus[nom+"|"+cible] { // même sonde faite d'ailleurs depuis peu
			continue
		}
		vus[nom+"|"+cible] = true
		if u, err := url.Parse(cible); err == nil && u.Host != "" {
			cible = u.Host // sans le chemin, qui peut porter un jeton
		}
		l := ligneCyber{Cle: coupeCle("p256|" + nom), Objet: nom, Texte: cible, Lien: "/probes/" + url.PathEscape(nom), Voir: "Voir la sonde"}
		if refuseParChrome(e.Valeur) {
			refuses.Lignes = append(refuses.Lignes, l)
		} else {
			l.Cle = coupeCle("p256-avant|" + nom) // accepté ici ne cache pas un vrai refus plus tard
			avant.Lignes = append(avant.Lignes, l)
		}
	}
	return []groupeCyber{refuses, avant}
}

// --- Ports vus d'Internet ----------------------------------------------------

type portInternet struct {
	Port           int
	Nom, Danger    string
	Depuis         int64
	Nouveau, Voulu bool
}

type adresseInternet struct {
	IP       string
	Machines string
	portsinternet.Resultat
	Liste  []portInternet
	Noires []dnspublic.Presence // listes noires (SPEC § 372)
	Verif  bool                 // listes noires déjà demandées
}

type vueInternet struct {
	Possible   bool // boucle présente
	Texte      string
	Adresses   []adresseInternet
	Proposees  []adresseInternet // adresses publiques des machines, pas encore testées
	MaxAdresse int
}

// PortsAcceptes : dit si un port dangereux est « C'est voulu » ; l'alerte
// s'arrête aussi.
func PortsAcceptes(ctx context.Context, db *sql.DB) (func(ip string, port int) bool, error) {
	var l []pointAccepte
	_, err := lireJSONReglage(ctx, db, cleCyberAcceptes, &l)
	m := clesAcceptees(encoreAcceptes(l, time.Now()))
	return func(ip string, port int) bool { return m[cleInternet(ip, port)] }, err
}

func cleInternet(ip string, port int) string { return "net|" + ip + "|" + strconv.Itoa(port) }

// machinesParAdresse : IPv4 publique → machines vues avec elle.
func (c *Console) machinesParAdresse(ctx context.Context) map[string][]string {
	l, err := c.adressesMachines(ctx)
	c.lectureRatee(ctx, "ports vus d'Internet : machines", err)
	out := map[string][]string{}
	for _, x := range l {
		a := x.Prefixe.Addr()
		if a.Is4() && !flotte.AdresseLocale(a) && !slices.Contains(out[a.String()], x.Nom) {
			out[a.String()] = append(out[a.String()], x.Nom)
		}
	}
	return out
}

// AdressesSiennes dit si une adresse est à vous : celle d'une machine du parc,
// ou écrite dans « Vu d'Internet » (SPEC § 470). Erreur : une
// partie manque.
func (c *Console) AdressesSiennes(ctx context.Context) (func(string) bool, error) {
	machines, err := c.adressesMachines(ctx)
	ecrites, err2 := portsinternet.Lire(ctx, c.db)
	return func(ip string) bool {
		a, err := netip.ParseAddr(ip)
		return err == nil && (slices.Contains(ecrites, ip) || slices.ContainsFunc(machines, func(x adresseConnue) bool { return x.Prefixe.Contains(a) }))
	}, errors.Join(err, err2)
}

func nomsCourts(l []string) string {
	if len(l) > 4 {
		return strings.Join(l[:4], ", ") + "…"
	}
	return strings.Join(l, ", ")
}

func (c *Console) lireInternet(ctx context.Context) ([]string, map[string]portsinternet.Resultat) {
	l, err := portsinternet.Lire(ctx, c.db)
	m, err2 := portsinternet.Resultats(ctx, c.db)
	c.lectureRatee(ctx, "ports vus d'Internet", errors.Join(err, err2))
	return l, m
}

func (c *Console) vueInternet(q *req) vueInternet {
	ctx := q.r.Context()
	l, m := c.lireInternet(ctx)
	accepte := clesAcceptees(c.lireCyberAcceptes(ctx))
	noms, noires := c.machinesParAdresse(ctx), c.lireDNSPublic(ctx).Adresses
	v := vueInternet{Possible: c.opt.PortsInternet != nil, Texte: strings.Join(l, "\n"), MaxAdresse: portsinternet.MaxAdresses}
	for _, ip := range l {
		a := adresseInternet{IP: ip, Machines: nomsCourts(noms[ip]), Resultat: m[ip]}
		for _, p := range a.Ouverts() {
			s := portsinternet.ServiceDe(p.Port)
			a.Liste = append(a.Liste, portInternet{Port: p.Port, Nom: s.Nom, Danger: s.Danger, Depuis: p.Premiere, Nouveau: p.Nouveau(q.t), Voulu: accepte[cleInternet(ip, p.Port)]})
		}
		x, vu := noires[ip]
		a.Noires, a.Verif = x.Listes, vu
		slices.SortStableFunc(a.Liste, func(x, y portInternet) int { return cmp.Compare(rangDanger(x), rangDanger(y)) })
		v.Adresses = append(v.Adresses, a)
	}
	for ip, x := range noms {
		if !slices.Contains(l, ip) {
			slices.Sort(x)
			v.Proposees = append(v.Proposees, adresseInternet{IP: ip, Machines: nomsCourts(x)})
		}
	}
	slices.SortFunc(v.Proposees, func(a, b adresseInternet) int { return cmp.Compare(a.Machines+a.IP, b.Machines+b.IP) })
	return v
}

func rangDanger(p portInternet) int {
	if p.Voulu {
		return 3
	}
	return map[string]int{"erreur": 0, "attention": 1, "": 2}[p.Danger]
}

// portsInternetCyber : ce qui ne devrait pas répondre sur Internet.
func (c *Console) portsInternetCyber(ctx context.Context) []groupeCyber {
	graves := groupeCyber{Gravite: "erreur", Titre: "Services dangereux joignables depuis Internet",
		Aide: "Le serveur Mirador a pu s'y connecter de l'extérieur. Bases de données, partages de fichiers, bureau à distance : à fermer sur le pare-feu ou la box, et à joindre par un VPN."}
	pages := groupeCyber{Gravite: "attention", Titre: "Pages d'administration joignables depuis Internet",
		Aide: "Attaquées en continu : les garder derrière un VPN, ou limiter aux adresses connues."}
	l, m := c.lireInternet(ctx)
	for _, ip := range l {
		for _, p := range m[ip].Ouverts() {
			s := portsinternet.ServiceDe(p.Port)
			x := ligneCyber{Cle: cleInternet(ip, p.Port), Objet: ip, Raisons: []raisonCyber{{s.Nom, "tcp/" + strconv.Itoa(p.Port)}}, Lien: cheminInternet, Voir: "Voir les ports"}
			switch s.Danger {
			case graves.Gravite:
				graves.Lignes = append(graves.Lignes, x)
			case pages.Gravite:
				pages.Lignes = append(pages.Lignes, x)
			}
		}
	}
	return []groupeCyber{graves, pages}
}

// resoudreHote : remplacé dans les tests.
var resoudreHote = func(ctx context.Context, hote string) ([]netip.Addr, error) {
	ctx, fin := context.WithTimeout(ctx, 2*time.Second)
	defer fin()
	return net.DefaultResolver.LookupNetIP(ctx, "ip", hote)
}

// adressesDuServeur : celles de mirador lui-même (nom de l'interface et
// adresse d'ingestion). Vues d'ici, elles ne passent pas par le pare-feu.
func (c *Console) adressesDuServeur(q *req) (out []netip.Addr) {
	hotes := []string{q.r.Host}
	if u, err := url.Parse(lireInterface(q.r.Context(), c.db).Ingestion); err == nil && u.Host != "" {
		hotes = append(hotes, u.Host)
	}
	for _, h := range hotes {
		l, _ := adressesDeHote(q.r.Context(), sansPort(h)) // nom inconnu : pas de contrôle
		out = append(out, l...)
	}
	return out
}

// sansPort : « [2001:db8::1]:443 » → « 2001:db8::1 ».
func sansPort(hote string) string {
	if x, _, err := net.SplitHostPort(hote); err == nil {
		hote = x
	}
	return strings.Trim(hote, "[]")
}

// adressesDeHote : celles d'un nom (2 s au plus), ou l'adresse elle-même. Triées :
// le DNS les rend dans un ordre qui change.
func adressesDeHote(ctx context.Context, hote string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(hote); err == nil {
		return []netip.Addr{a.Unmap()}, nil
	}
	l, err := resoudreHote(ctx, hote)
	out := make([]netip.Addr, len(l))
	for i, a := range l {
		out[i] = a.Unmap().WithZone("")
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out), err
}

// postInternet : adresses à tester, ou « Tester maintenant ».
func (c *Console) postInternet(q *req, action string) {
	if c.opt.PortsInternet == nil {
		c.retour(q, cheminInternet, errors.New("action inconnue"), "")
		return
	}
	if action == "tester" {
		c.opt.PortsInternet.Demander()
		if c.opt.DNSPublic != nil {
			c.opt.DNSPublic.Demander()
		}
		c.retour(q, cheminInternet, nil, "test lancé : résultat dans une minute environ (une fois par minute au plus)")
		return
	}
	f := champs{q}
	mots := strings.FieldsFunc(f.texte("adresses"), func(r rune) bool { return strings.ContainsRune(" ,;\t\r\n", r) })
	mots = append(mots, q.r.PostForm["proposee"]...)
	l, err := portsinternet.Valider(mots)
	if err == nil && len(l) > 0 {
		siennes := c.adressesDuServeur(q)
		for _, x := range l {
			if a, _ := netip.ParseAddr(x); slices.Contains(siennes, a) {
				err = errors.New("adresse du serveur Mirador lui-même : vue d'ici, elle ne passe pas par son pare-feu : " + x)
			}
		}
	}
	if err == nil {
		var brut []byte
		if brut, err = json.Marshal(l); err == nil {
			err = c.ecrireReglageAudite(q.r.Context(), portsinternet.CleReglage(), string(brut), "ports_internet", strings.Join(l, ", "), q)
		}
	}
	if err == nil {
		c.opt.PortsInternet.Demander()
		if c.opt.DNSPublic != nil {
			c.opt.DNSPublic.Demander()
		}
		c.oublierCompteurCyber()
	}
	if err != nil {
		garderCoches(q, "adresses", "proposee")
	}
	ok := "adresses enregistrées : premier test dans une minute environ"
	if len(l) == 0 {
		ok = "plus aucune adresse testée"
	}
	c.retour(q, cheminInternet, err, ok)
}

// garderCoches : liste refusée : les cases cochées rejoignent le champ de
// texte, réaffiché tel que saisi (voir champsGardes). Avant, tout était à
// retaper pour une seule ligne fausse (revue du 25/12).
func garderCoches(q *req, champ, cases string) {
	if l := q.r.PostForm[cases]; len(l) > 0 {
		q.r.PostForm.Set(champ, strings.TrimSpace(q.r.PostForm.Get(champ)+"\n"+strings.Join(l, "\n")))
	}
}
