// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/messagerie"
)

// Un message de la messagerie, en quatre onglets (SPEC § 412) : résumé,
// journal, antispam, sécurité.

// etapeMail : une ligne de « Ce qui s'est passé ».
type etapeMail struct {
	T                          int64
	Classe, Titre, Lien, Texte string // Lien : adresse IP à la fin du titre
}

// regleMail : une règle de l'antispam, avec son explication.
type regleMail struct {
	messagerie.Regle
	Dit string // en clair, ou l'explication de Rspamd
}

// controleMail : SPF, DKIM… : ce que l'antispam en a dit.
type controleMail struct {
	Nom, Classe, Resultat, Aide string
	Trouve                      []string
}

// lieuMail : d'où vient une adresse.
type lieuMail struct{ Drapeau, Pays, Reseau string }

type detailMail struct {
	Etapes             []etapeMail
	Classement         etatMail
	AvecDetail         bool // analyse complète encore gardée
	Regles             []regleMail
	SansEffet          []regleMail
	Controles          []controleMail
	Listes             []regleMail // listes noires où se trouve l'adresse
	ListesLiens        []regleMail // listes noires où se trouve un lien ou un domaine du message
	EcritAutre         string      // expéditeur montré, d'un autre domaine que le vrai
	Lieu               lieuMail
	Activite           messagerie.ActiviteIP
	Dehors             bool // adresse d'Internet
	Alertes            int  // à voir dans l'onglet Sécurité
	Bloquee, PeutBloqu bool
}

// Calme : ni attaque vue depuis cette adresse, ni liste noire.
func (d detailMail) Calme() bool {
	a := d.Activite
	return a.Avant+a.Essais+a.Blocages == 0 && len(d.Listes) == 0
}

// reglesMail : les règles courantes de mailcow et de Rspamd, en clair. Les
// autres gardent l'explication de Rspamd, en anglais.
var reglesMail = map[string]string{
	"MAILCOW_INTERNAL_ALIAS":           "Alias réservé à vos boîtes : un mail venu de dehors est refusé.",
	"MAILCOW_BLACK":                    "Expéditeur sur la liste noire réglée dans mailcow.",
	"MAILCOW_WHITE":                    "Expéditeur sur la liste blanche réglée dans mailcow.",
	"SPAM_TRAP":                        "Adresse piège : tout ce qui y arrive est du spam.",
	"GLOBAL_SMTP_FROM_BL":              "Expéditeur sur la liste noire de tout le serveur.",
	"GLOBAL_SMTP_FROM_WL":              "Expéditeur sur la liste blanche de tout le serveur.",
	"GLOBAL_MIME_FROM_BL":              "Adresse affichée sur la liste noire de tout le serveur.",
	"GLOBAL_MIME_FROM_WL":              "Adresse affichée sur la liste blanche de tout le serveur.",
	"GLOBAL_RCPT_BL":                   "Destinataire sur la liste noire de tout le serveur.",
	"CLAM_VIRUS":                       "Virus trouvé par l'antivirus.",
	"BAYES_SPAM":                       "Ressemble aux spams déjà appris.",
	"BAYES_HAM":                        "Ressemble aux bons mails déjà appris.",
	"FUZZY_DENIED":                     "Presque identique à un spam déjà connu.",
	"FUZZY_PROB":                       "Ressemble à un spam déjà connu.",
	"FUZZY_WHITE":                      "Presque identique à un bon mail déjà connu.",
	"LOCAL_FUZZY_DENIED":               "Presque identique à un spam appris sur ce serveur.",
	"NEURAL_SPAM":                      "Jugé comme un spam par l'apprentissage automatique.",
	"NEURAL_HAM":                       "Jugé comme un bon mail par l'apprentissage automatique.",
	"R_SPF_ALLOW":                      "SPF : ce serveur a le droit d'envoyer pour ce domaine.",
	"R_SPF_FAIL":                       "SPF : ce serveur n'a pas le droit d'envoyer pour ce domaine.",
	"R_SPF_SOFTFAIL":                   "SPF : ce serveur n'est pas prévu pour ce domaine.",
	"R_DKIM_ALLOW":                     "DKIM : la signature est bonne.",
	"R_DKIM_REJECT":                    "DKIM : la signature est fausse.",
	"DMARC_POLICY_ALLOW":               "DMARC : l'expéditeur affiché est bien le vrai.",
	"DMARC_POLICY_REJECT":              "DMARC : expéditeur imité, son domaine demande de refuser.",
	"DMARC_POLICY_QUARANTINE":          "DMARC : expéditeur imité, son domaine demande de mettre à part.",
	"DMARC_POLICY_SOFTFAIL":            "DMARC : le contrôle a échoué, mais le domaine ne demande rien.",
	"VIOLATED_DIRECT_SPF":              "Envoyé en direct par un serveur que SPF interdit.",
	"HFILTER_HOSTNAME_UNKNOWN":         "L'adresse du serveur n'a pas de nom valable dans le DNS.",
	"RDNS_NONE":                        "L'adresse du serveur n'a pas de nom dans le DNS (pas de reverse).",
	"RDNS_DNSFAIL":                     "Le nom de l'adresse n'a pas pu être lu dans le DNS.",
	"HFILTER_HELO_IP_A":                "Le serveur se présente avec un nom qui mène à une autre adresse.",
	"HFILTER_HELO_BADIP":               "Le serveur se présente avec une adresse au lieu d'un nom.",
	"BAD_REP_POLICIES":                 "SPF, DKIM ou DMARC sont bons, mais le message ou son serveur sont mal vus.",
	"ONCE_RECEIVED":                    "Passé par un seul serveur avant d'arriver.",
	"MIME_GOOD":                        "Format du message habituel.",
	"MIME_HTML_ONLY":                   "Message en HTML seul, sans version texte.",
	"R_MISSING_CHARSET":                "L'alphabet du texte n'est pas indiqué.",
	"MISSING_MID":                      "Pas de Message-ID.",
	"MISSING_DATE":                     "Pas de date.",
	"MISSING_SUBJECT":                  "Pas de sujet.",
	"MISSING_TO":                       "Pas de destinataire affiché.",
	"MX_INVALID":                       "Le domaine de l'expéditeur ne peut pas recevoir de réponse.",
	"FORGED_SENDER":                    "L'expéditeur affiché n'est pas celui de l'enveloppe.",
	"FORGED_RECIPIENTS":                "Le destinataire affiché n'est pas le vrai.",
	"PHISHING":                         "Un lien affiche une adresse et mène à une autre.",
	"PH_SURBL_MULTI":                   "Un lien mène à un site d'hameçonnage connu.",
	"DBL_SPAM":                         "Un domaine du message est connu pour le spam (Spamhaus).",
	"DBL_PHISH":                        "Un domaine du message est connu pour l'hameçonnage (Spamhaus).",
	"URIBL_BLACK":                      "Un lien du message est sur une liste noire (URIBL).",
	"RBL_SPAMHAUS_SBL":                 "Adresse connue pour le spam (Spamhaus).",
	"RBL_SPAMHAUS_CSS":                 "Adresse connue pour le spam (Spamhaus).",
	"RBL_SPAMHAUS_XBL":                 "Adresse d'une machine piratée (Spamhaus).",
	"RBL_SPAMHAUS_PBL":                 "Adresse d'une box ou d'un particulier, pas d'un serveur de mail (Spamhaus).",
	"RCVD_IN_DNSWL_MED":                "Adresse connue comme sérieuse (DNSWL).",
	"RCVD_IN_DNSWL_HI":                 "Adresse connue comme très sérieuse (DNSWL).",
	"SPOOFED_UNAUTH":                   "Une de vos adresses utilisée sans être connecté.",
	"BULK_HEADER":                      "Envoi en nombre.",
	"PRECEDENCE_BULK":                  "Envoi en nombre.",
	"IP_REPUTATION_SPAM":               "Cette adresse a surtout envoyé du spam ici.",
	"IP_REPUTATION_HAM":                "Cette adresse a surtout envoyé de bons mails ici.",
	"GREYLIST":                         "Premier contact : l'expéditeur doit réessayer.",
	"RATELIMITED":                      "Trop d'envois en peu de temps.",
	"MIME_BAD_EXTENSION":               "Pièce jointe d'un genre dangereux.",
	"MIME_BAD_ATTACHMENT":              "Pièce jointe d'un genre dangereux.",
	"MIME_ENCRYPTED_ARCHIVE":           "Archive jointe protégée par mot de passe : l'antivirus ne peut pas la lire.",
	"SUSPICIOUS_RECIPS":                "Destinataires qui se ressemblent trop.",
	"REPLYTO_DOM_NEQ_FROM_DOM":         "La réponse part vers un autre domaine que l'expéditeur.",
	"FREEMAIL_REPLYTO_NEQ_FROM":        "La réponse part vers une autre adresse, chez un fournisseur gratuit.",
	"SUBJ_ALL_CAPS":                    "Sujet tout en majuscules.",
	"RCVD_NO_TLS_LAST":                 "Arrivé sans chiffrement.",
	"MANY_INVISIBLE_PARTS":             "Beaucoup de texte invisible.",
	"ZERO_FONT":                        "Texte écrit en taille zéro.",
	"R_PARTS_DIFFER":                   "Les versions texte et HTML ne disent pas la même chose.",
	"HTML_SHORT_LINK_IMG_2":            "Presque rien d'autre qu'une image avec un lien.",
	"HTML_SHORT_LINK_IMG_3":            "Presque rien d'autre qu'une image avec un lien.",
	"HTML_SHORT_LINK_IMG_1":            "Presque rien d'autre qu'une image avec un lien.",
	"DMARC_POLICY_ALLOW_WITH_FAILURES": "DMARC : bon, avec une partie des contrôles en échec.",
}

// controlesMail : pour chaque contrôle, ses réponses possibles ; la première
// présente l'emporte.
var controlesMail = []struct {
	Nom, Aide string
	Optionnel bool // rien à dire s'il manque
	Reponses  []struct{ Regle, Classe, Resultat string }
}{
	{"SPF", "Le serveur a-t-il le droit d'envoyer pour ce domaine ?", false, []struct{ Regle, Classe, Resultat string }{
		{"R_SPF_ALLOW", "ok", "réussi"}, {"R_SPF_FAIL", "erreur", "échoué"}, {"R_SPF_SOFTFAIL", "attention", "pas prévu"},
		{"R_SPF_NEUTRAL", "", "sans avis"}, {"R_SPF_PERMFAIL", "attention", "règle mal écrite"}, {"R_SPF_DNSFAIL", "", "DNS sans réponse"}, {"R_SPF_NA", "", "pas de règle"}}},
	{"DKIM", "Le message est-il signé, et inchangé depuis ?", false, []struct{ Regle, Classe, Resultat string }{
		{"R_DKIM_ALLOW", "ok", "réussi"}, {"R_DKIM_REJECT", "erreur", "échoué"}, {"R_DKIM_PERMFAIL", "attention", "signature illisible"},
		{"R_DKIM_TEMPFAIL", "", "DNS sans réponse"}, {"R_DKIM_NA", "", "pas signé"}}},
	{"DMARC", "L'expéditeur affiché est-il le vrai ?", false, []struct{ Regle, Classe, Resultat string }{
		{"DMARC_POLICY_ALLOW", "ok", "réussi"}, {"DMARC_POLICY_ALLOW_WITH_FAILURES", "ok", "réussi"}, {"DMARC_POLICY_REJECT", "erreur", "échoué"},
		{"DMARC_POLICY_QUARANTINE", "erreur", "échoué"}, {"DMARC_POLICY_SOFTFAIL", "attention", "échoué, sans consigne"}, {"DMARC_BAD_POLICY", "attention", "règle mal écrite"},
		{"DMARC_DNSFAIL", "", "DNS sans réponse"}, {"DMARC_NA", "", "pas de règle"}}},
	{"ARC", "Message transféré : les contrôles d'avant sont-ils intacts ?", true, []struct{ Regle, Classe, Resultat string }{
		{"ARC_ALLOW", "ok", "réussi"}, {"ARC_REJECT", "attention", "échoué"}, {"ARC_INVALID", "attention", "échoué"}}},
	{"Chiffrement", "Arrivé par une connexion chiffrée ?", true, []struct{ Regle, Classe, Resultat string }{
		{"RCVD_TLS_ALL", "ok", "oui"}, {"RCVD_TLS_LAST", "ok", "oui"}, {"RCVD_NO_TLS_LAST", "attention", "non"}}},
	{"Antivirus", "Recherche de virus dans le message.", true, []struct{ Regle, Classe, Resultat string }{
		{"CLAM_VIRUS", "erreur", "virus trouvé"}, {"CLAM_VIRUS_FAIL", "attention", "antivirus sans réponse"}}},
}

// listeNoire : règle qui dit « cette adresse, ou un lien, est sur une liste ».
func listeNoire(nom string) bool {
	if strings.HasSuffix(nom, "_FAIL") || strings.Contains(nom, "DNSWL") {
		return false
	}
	for _, p := range []string{"RBL_", "RCVD_IN_", "SPAMHAUS", "BLOCKLISTDE", "MAILSPIKE", "URIBL_", "SURBL", "PH_SURBL", "ABUSE_SURBL", "MW_SURBL", "CRACKED_SURBL", "DBL_", "MSBL_EBL", "RSPAMD_URIBL", "RSPAMD_EMAILBL", "SEM_URIBL"} {
		if strings.HasPrefix(nom, p) {
			return true
		}
	}
	return false
}

// listeDeLiens : la règle vise un lien ou un domaine écrit dans le message,
// pas l'adresse du serveur qui l'a envoyé (SPEC § 468).
func listeDeLiens(nom string) bool {
	return strings.HasPrefix(nom, "DBL_") || strings.Contains(nom, "SURBL") || strings.Contains(nom, "URIBL") || strings.Contains(nom, "EMAILBL") || strings.HasPrefix(nom, "MSBL_EBL")
}

// Etiquette : « spam » ou « virus » dans la liste, à côté de l'état. Vide si
// l'état le dit déjà (« indésirable »).
func (l ligneMail) Etiquette() (e etatMail) {
	if x := classementMail(l.Message, nil); (x.Cle == "spam" || x.Cle == "virus") && l.Etat != messagerie.Spam || x.Cle == "virus" {
		return x
	}
	return e
}

func classementMail(m *messagerie.Message, a *messagerie.Analyse) etatMail {
	_, virus := a.Regle("CLAM_VIRUS")
	if virus || slices.ContainsFunc(m.Symboles, func(s messagerie.Symbole) bool { return s.Nom == "CLAM_VIRUS" }) {
		return etatMail{"virus", "virus", "erreur"}
	}
	switch m.Action {
	case "":
		return etatMail{}
	case "reject":
		return etatMail{"spam", "spam", "erreur"}
	case "add header", "rewrite subject":
		return etatMail{"spam", "spam", "attention"}
	case "greylist", "soft reject":
		return etatMail{"attente", "pas encore jugé", ""}
	}
	return etatMail{"sain", "correct", "ok"}
}

func controlesDe(a *messagerie.Analyse) (l []controleMail, alertes int) {
	for _, c := range controlesMail {
		x := controleMail{Nom: c.Nom, Resultat: "pas dit", Aide: c.Aide}
		trouve := false
		for _, r := range c.Reponses {
			if y, ok := a.Regle(r.Regle); ok {
				x.Classe, x.Resultat, x.Trouve, trouve = r.Classe, r.Resultat, y.Trouve, true
				break
			}
		}
		if !trouve && c.Optionnel {
			continue
		}
		if x.Classe == "erreur" {
			alertes++
		}
		l = append(l, x)
	}
	return l, alertes
}

// domaineDe : « exemple.org » pour « a@exemple.org ».
func domaineDe(adresse string) string {
	return strings.ToLower(adresse[strings.LastIndexByte(adresse, '@')+1:])
}

// memeMaison : même domaine, ou l'un sous l'autre (« mail.exemple.org »).
func memeMaison(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

// etapesMail : de l'arrivée à la livraison. L'heure vient de la ligne de
// journal quand elle est encore gardée, sinon du message.
func etapesMail(lg i18n.Langue, m *messagerie.Message, lignes []messagerie.Ligne, classement etatMail, suites map[string][]messagerie.Suite) (l []etapeMail) {
	ligne := func(motif string) (int64, string) {
		for _, x := range lignes {
			if strings.Contains(x.Texte, motif) {
				return x.T, x.Programme
			}
		}
		return m.T, ""
	}
	t, prog := ligne(": client=")
	debut := etapeMail{T: t, Classe: "ok", Lien: m.IP, Texte: prog}
	switch {
	case m.Compte != "" && m.IP != "":
		debut.Titre = i18n.Tf(lg, "Envoyé par %s, depuis", m.Compte)
	case m.Compte != "":
		debut.Titre = i18n.Tf(lg, "Envoyé par %s", m.Compte)
	case m.IP != "":
		debut.Titre = i18n.T(lg, "Reçu de")
	default:
		debut.Titre = i18n.T(lg, "Créé par le serveur")
	}
	l = append(l, debut)
	if m.Qid != "" {
		t, prog = ligne(": message-id=")
		l = append(l, etapeMail{T: max(t, debut.T), Classe: "ok", Titre: i18n.Tf(lg, "Mis dans la file, numéro %s", m.Qid), Texte: prog})
	}
	if m.Action != "" && (m.Score != 0 || m.Seuil != 0) { // Stalwart ne dit pas son score
		score := func(v float64) string { return i18n.Valeur(lg, virgule(fmt.Sprintf("%.1f", v))) }
		titre := i18n.Tf(lg, "Antispam : score %s", score(m.Score))
		if m.Seuil > 0 {
			titre = i18n.Tf(lg, "Antispam : score %s, refus à partir de %s", score(m.Score), score(m.Seuil))
		}
		l = append(l, etapeMail{T: l[len(l)-1].T, Classe: cmp.Or(classement.Classe, "attention"), Titre: titre, Texte: i18n.T(lg, actionMail(m.Action))})
	}
	if m.Raison != "" {
		t, prog = ligne("reject: ")
		titre, classe := i18n.T(lg, "Refusé"), "erreur"
		if m.Etat == messagerie.Reporte {
			titre, classe = i18n.T(lg, "Remis à plus tard"), "attention"
		}
		l = append(l, etapeMail{T: max(t, l[len(l)-1].T), Classe: classe, Titre: titre, Texte: m.Raison})
	}
	dest := slices.Clone(m.Dest)
	slices.SortStableFunc(dest, func(a, b messagerie.Destinataire) int { return cmp.Compare(a.T, b.T) })
	const montres = 20
	for i, d := range dest {
		if d.Statut == "" {
			continue
		}
		if i == montres {
			l = append(l, etapeMail{T: d.T, Titre: i18n.Tf(lg, "et %d autres destinataires", len(dest)-montres)})
			break
		}
		e := statutsMail[d.Statut]
		x := etapeMail{T: d.T, Classe: e.Classe}
		switch {
		case d.Statut == "sent" && d.Dossier != "":
			x.Titre, x.Texte = i18n.Tf(lg, "Livré à %s", d.Adresse), i18n.Tf(lg, "dossier « %s »", d.Dossier)
		case d.Statut == "sent" && ailleurs(messagerie.SuitesDe(suites, d.Adresse)):
			x.Titre, x.Texte = i18n.Tf(lg, "Accepté pour %s", d.Adresse), d.Relais
		case d.Statut == "sent":
			x.Titre, x.Texte = i18n.Tf(lg, "Livré à %s", d.Adresse), d.Relais
		case d.Statut == "deferred":
			x.Titre, x.Texte = i18n.Tf(lg, "En attente pour %s", d.Adresse), d.Reponse
		default:
			x.Titre, x.Texte = i18n.Tf(lg, "Pas livré à %s", d.Adresse), d.Reponse
		}
		l = append(l, x)
		for _, s := range suitesMail(lg, messagerie.SuitesDe(suites, d.Adresse)) {
			l = append(l, etapeMail{T: d.T, Classe: s.Classe, Titre: i18n.Tf(lg, "Règle de tri : %s", s.Texte), Texte: d.Adresse})
		}
	}
	return l
}

func actionMail(a string) string {
	switch a {
	case "no action":
		return "laissé passer"
	case "add header":
		return "rangé dans les indésirables"
	case "rewrite subject":
		return "sujet marqué"
	case "reject":
		return "refusé"
	case "greylist", "soft reject":
		return "remis à plus tard"
	}
	return a
}

// ActionAntispam, pour le bandeau et l'onglet.
func (l ligneMail) ActionAntispam() string { return actionMail(l.Action) }

// detailDe remplit les onglets d'un message.
func (c *Console) detailDe(q *req, d *donneesMail, m *messagerie.Message, lignes []messagerie.Ligne) error {
	ctx, x := q.r.Context(), &d.X
	a, err := d.suivi.Analyse(ctx, m.ID)
	if err != nil {
		return err
	}
	x.AvecDetail = a != nil
	x.Classement = classementMail(m, a)
	x.Etapes = etapesMail(q.l, m, lignes, x.Classement, messagerie.Suites(lignes))
	if a == nil { // effacée : il reste les règles les plus lourdes
		a = &messagerie.Analyse{}
		for _, s := range m.Symboles {
			a.Regles = append(a.Regles, messagerie.Regle{Nom: s.Nom, Score: s.Score})
		}
	}
	for _, r := range a.Regles {
		y := regleMail{r, r.Texte}
		if s := reglesMail[r.Nom]; s != "" {
			y.Dit = i18n.T(q.l, s)
		}
		if r.Score == 0 {
			x.SansEffet = append(x.SansEffet, y)
			continue
		}
		x.Regles = append(x.Regles, y)
		if r.Score > 0 && listeNoire(r.Nom) {
			if listeDeLiens(r.Nom) {
				x.ListesLiens = append(x.ListesLiens, y)
			} else {
				x.Listes = append(x.Listes, y)
			}
		}
	}
	x.Controles, x.Alertes = controlesDe(a)
	if e, v := domaineDe(a.Ecrit), domaineDe(m.Expediteur); e != "" && v != "" && !memeMaison(e, v) {
		x.EcritAutre = a.Ecrit
	}
	ip, err := netip.ParseAddr(m.IP)
	if err != nil {
		return nil
	}
	x.Dehors = !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
	if !x.Dehors {
		return nil
	}
	x.Lieu = c.lieuMail(q, ip)
	x.Bloquee = d.Bloquee(m.IP)
	x.PeutBloqu = d.Actions && !x.Bloquee && m.Compte == ""
	x.Activite, err = d.suivi.Activite(ctx, m.IP, q.t.Add(-recent))
	return err
}

// lieuMail : pays et hébergeur, lus dans les bases déjà sur le serveur.
func (c *Console) lieuMail(q *req, ip netip.Addr) (l lieuMail) {
	if c.opt.GeoIP != nil && lireInterface(q.r.Context(), c.db).GeoIP {
		if code := c.opt.GeoIP.Pays(ip); code != "" {
			l.Drapeau, l.Pays = drapeau(code), i18n.T(q.l, nomPaysOuCode(code))
			if en, ok := nomsPaysEN[code]; ok && q.l == i18n.EN {
				l.Pays = en
			}
		}
	}
	if r, ok := c.reseauxDe([]string{ip.String()})[ip.String()]; ok {
		l.Reseau = r.Nom
	}
	return l
}

// cheminListeMail : liste redemandée par la page ouverte ; ne prolonge pas la
// session (voir console.go).
const cheminListeMail = "/fragments/mail"

// fragmentMail : GET /fragments/mail, la liste des messages avec les mêmes
// filtres que la page. Demandé toutes les quinze secondes par la page ouverte.
func (c *Console) fragmentMail(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	if !d.Pret {
		http.NotFound(q.w, q.r)
		return
	}
	d.Fragment = true
	if err := c.messagesMail(q, &d); err != nil {
		c.erreurMail(q, err)
		return
	}
	q.w.Header().Set("Cache-Control", "no-store")
	c.gab(q.l).executer(q.w, http.StatusOK, "mail-liste-fragment", Page{CSRF: q.s.CSRF, Admin: q.admin(), D: d})
}

// LienFragment : la même liste, pour l'actualisation. Vide sur les pages plus
// anciennes : elles ne changent plus.
func (d donneesMail) LienFragment() string {
	if d.F.Avant > 0 || d.Fragment {
		return ""
	}
	return avecValeurs(cheminListeMail, d.parametres(""))
}

// LienBloquer : le formulaire de l'onglet Protection, adresse déjà écrite.
// Rien n'est bloqué par ce lien.
func (d donneesMail) LienBloquer(ip string) string {
	v := d.valeurs()
	v.Set("vue", "protection")
	v.Set("bloquer", ip)
	return avecValeurs(cheminMail, v) + "#ml-bloquer"
}
