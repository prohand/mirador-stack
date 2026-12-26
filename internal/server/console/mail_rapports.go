// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/rapportsmail"
	"mirador-stack/internal/server/secrets"
)

// Onglet « Rapports » de la messagerie (SPEC § 381) : qui envoie des mails au
// nom de vos domaines, d'après les rapports DMARC et TLS.

type rapportsMail struct {
	Bilans     []bilanRapports
	Jours      int
	R          rapportsmail.Reglage
	Etat       rapportsmail.Etat
	Lu         int64
	Regle      bool
	Vide       bool
	Domaines   []string // connus, sans rapport
	ParServeur bool     // un Stalwart en donne déjà
	Cadences   []choixCadence
	Apres      []choixApres
}

type choixCadence struct {
	Minutes int
	Texte   string
	Choisi  bool
}

type choixApres struct {
	Cle, Texte string
	Choisi     bool
}

// apresLecture : ce que mirador fait d'un message lu (SPEC § 419).
var apresLecture = []choixApres{
	{Cle: "", Texte: "ne rien changer"},
	{Cle: rapportsmail.MarquerRapports, Texte: "marquer les rapports comme lus"},
	{Cle: rapportsmail.MarquerTout, Texte: "marquer tous les messages comme lus"},
	{Cle: rapportsmail.Effacer, Texte: "effacer les rapports, pour de bon"},
}

type bilanRapports struct {
	rapportsmail.Bilan
	Sources []sourceRapport
	Conseil string
}

type sourceRapport struct {
	rapportsmail.Provenance
	Vous string // votre machine ou votre adresse
	Nom  string // hébergeur
}

// TailleMaxRapports : fichiers choisis à la main, et envois de Stalwart.
const TailleMaxRapports = 12 << 20

const reculDMARC = 14 * 24 * time.Hour

func (c *Console) rapportsMail(q *req, d *donneesMail) error {
	s := c.opt.Rapports
	if s == nil {
		return nil
	}
	ctx, t := q.r.Context(), &d.T
	t.Jours = 30
	if q.r.URL.Query().Get("jours") == "90" {
		t.Jours = 90
	}
	r, err := rapportsmail.LireReglage(ctx, c.db)
	if err != nil {
		return err
	}
	r.Mdp = ""
	t.R, t.Regle, t.Etat = r, r.Hote != "", s.Etat()
	for _, m := range rapportsmail.Cadences {
		t.Cadences = append(t.Cadences, choixCadence{m, q.V(dureeLisible(time.Duration(m) * time.Minute)), m == r.Minutes()})
	}
	for _, x := range apresLecture {
		x.Choisi = x.Cle == r.Apres
		t.Apres = append(t.Apres, x)
	}
	if !t.Etat.Le.IsZero() {
		t.Lu = t.Etat.Le.Unix()
	}
	vous := c.adressesAVous(ctx)
	l, err := s.Bilans(ctx, q.t.Add(-time.Duration(t.Jours)*24*time.Hour), 40, func(ip string) bool { return vous[ip] != "" })
	if err != nil {
		return err
	}
	if t.Vide, err = s.Vide(ctx); err != nil {
		return err
	}
	var ips []string
	for _, b := range l {
		for _, x := range b.Sources {
			ips = append(ips, x.IP)
		}
	}
	noms := c.nomsReseaux(ips)
	for _, b := range l {
		y := bilanRapports{Bilan: b, Conseil: conseilDMARC(b, q.t)}
		for _, x := range b.Sources {
			y.Sources = append(y.Sources, sourceRapport{x, vous[x.IP], noms[x.IP]})
		}
		t.Bilans = append(t.Bilans, y)
	}
	if s.Domaines != nil {
		tous, err := s.Domaines(ctx)
		if err != nil {
			return err
		}
		for _, x := range tous {
			if !slices.ContainsFunc(l, func(b rapportsmail.Bilan) bool { return b.Domaine == x }) {
				t.Domaines = append(t.Domaines, x)
			}
		}
	}
	return nil
}

// adressesAVous : adresses publiques écrites dans mirador et celles des
// machines, avec un nom.
func (c *Console) adressesAVous(ctx context.Context) map[string]string {
	out := map[string]string{}
	for a, noms := range c.machinesParAdresse(ctx) {
		out[a] = nomsCourts(noms)
	}
	l, _ := c.lireInternet(ctx)
	for _, a := range l {
		if out[a] == "" {
			out[a] = a
		}
	}
	return out
}

// AdressesAVous : pour l'alerte « vos mails échouent à DMARC ».
func (c *Console) AdressesAVous(ctx context.Context) []string {
	return slices.Collect(maps.Keys(c.adressesAVous(ctx)))
}

// conseilDMARC : ce qu'il y a à faire pour ce domaine.
func conseilDMARC(b rapportsmail.Bilan, t time.Time) string {
	if b.Rapports == 0 {
		return ""
	}
	if b.VousRatez {
		return "Une de vos machines envoie des mails qui échouent : corriger SPF ou DKIM avant de durcir DMARC."
	}
	recul := t.Sub(time.Unix(b.PremierRapport, 0)) >= reculDMARC
	switch {
	case b.Politique == "none" && !recul:
		return "Attendre deux semaines de rapports avant de durcir DMARC."
	case b.Politique == "none":
		return "Vérifier que chaque adresse en échec n'est pas à vous, puis passer DMARC de « none » à « quarantine »."
	case b.Politique == "quarantine" && recul:
		return "Si rien de légitime n'échoue, DMARC peut passer à « reject »."
	}
	return ""
}

// PolitiqueDMARC : en clair.
func (d donneesMail) PolitiqueDMARC(p string) string {
	return map[string]string{"none": "surveille seulement", "quarantine": "met de côté", "reject": "refuse"}[p]
}

// RaisonTLS : en clair (RFC 8460 § 4.3).
func (d donneesMail) RaisonTLS(r string) string {
	if x := map[string]string{"starttls-not-supported": "chiffrement pas proposé", "certificate-host-mismatch": "certificat d'un autre nom", "certificate-expired": "certificat expiré",
		"certificate-not-trusted": "certificat pas reconnu", "validation-failure": "vérification en échec", "tlsa-invalid": "enregistrement TLSA faux", "dnssec-invalid": "DNSSEC en erreur",
		"dane-required": "DANE exigé, pas trouvé", "sts-policy-fetch-error": "fichier mta-sts.txt illisible", "sts-policy-invalid": "fichier mta-sts.txt mal écrit", "sts-webpki-invalid": "certificat pas reconnu (MTA-STS)"}[r]; x != "" {
		return x
	}
	return r
}

// DomainesRapports : ceux que mirador connaît ; les rapports sur d'autres sont
// ignorés.
func DomainesRapports(suivi *dnspublic.Suivi) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		l, _, err := suivi.Domaines(ctx)
		return l, err
	}
}

const cheminRapports = "/mail?vue=rapports"

// retourRapports : l'onglet, sans changer de serveur.
func retourRapports(serveur string) string {
	if serveur == "" {
		return cheminRapports
	}
	return cheminRapports + "&" + url.Values{"serveur": {serveur}}.Encode()
}

func (c *Console) postRapports(q *req, f champs) {
	s := c.opt.Rapports
	if s == nil {
		c.retour(q, cheminMail, errors.New("action inconnue"), "")
		return
	}
	ici := retourRapports(f.texte("serveur"))
	switch f.texte("action") {
	case "lire_rapports":
		s.Demander()
		c.retour(q, ici, nil, "lecture demandée : résultat dans quelques secondes")
	case "sans_rapports":
		err := c.ecrireReglageAudite(q.r.Context(), rapportsmail.CleReglage, `{}`, "rapports_retires", "", q)
		s.Demander()
		c.retour(q, ici, err, "boîte des rapports retirée, mot de passe effacé ; les rapports déjà lus restent")
	default:
		n, err := c.reglerRapports(q, f)
		c.retour(q, ici, err, q.Tf("boîte des rapports enregistrée : %d message(s) à lire", n))
	}
}

func (c *Console) reglerRapports(q *req, f champs) (int, error) {
	ctx := q.r.Context()
	avant, err := rapportsmail.LireReglage(ctx, c.db)
	if err != nil {
		return 0, err
	}
	n := rapportsmail.Reglage{Hote: strings.ToLower(f.texte("hote")), Compte: f.texte("compte"), Dossier: f.texte("dossier"), Mdp: avant.Mdp}
	if _, err := publicsuffix.EffectiveTLDPlusOne(n.Hote); err != nil || len(n.Hote) > 253 || strings.ContainsAny(n.Hote, "/:@ ") {
		return 0, errors.New("serveur IMAP attendu : mail.example.org")
	}
	if n.Port, err = strconv.Atoi(f.texte("port")); err != nil || n.Port < 1 || n.Port > 65535 {
		return 0, errors.New("port attendu : 993")
	}
	if n.Dossier == "" {
		n.Dossier = "INBOX"
	}
	for _, x := range []string{n.Compte, n.Dossier} {
		if x == "" || len(x) > 254 || strings.ContainsFunc(x, func(r rune) bool { return r < ' ' || r > '~' }) {
			return 0, errors.New("compte et dossier : lettres sans accent, 254 caractères au plus")
		}
	}
	n.Apres, n.SansDemarrage = f.texte("apres"), !f.coche("demarrage")
	if !slices.ContainsFunc(apresLecture, func(x choixApres) bool { return x.Cle == n.Apres }) {
		return 0, errors.New("action inconnue")
	}
	if n.Cadence, err = strconv.Atoi(f.texte("cadence")); err != nil || !slices.Contains(rapportsmail.Cadences, n.Cadence) {
		return 0, errors.New("fréquence de lecture inconnue")
	}
	if n.Lot, err = strconv.Atoi(f.texte("lot")); err != nil || n.Lot < rapportsmail.LotMin || n.Lot > rapportsmail.LotMax {
		return 0, errors.New("messages par lecture : entre 10 et 500")
	}
	mdp := q.r.PostFormValue("mdp")
	switch {
	case len(mdp) > 500:
		return 0, errors.New("mot de passe trop long")
	case mdp != "":
		if n.Mdp, err = secrets.Chiffrer(c.opt.Cle, rapportsmail.UsageMdp, mdp); err != nil {
			return 0, err
		}
	case avant.Mdp == "":
		return 0, errors.New("mot de passe à saisir")
	case n.Hote != avant.Hote || n.Port != avant.Port: // sinon il partirait chez un autre
		return 0, errors.New("serveur changé : saisir aussi le mot de passe")
	default:
		if mdp, err = secrets.Dechiffrer(c.opt.Cle, rapportsmail.UsageMdp, avant.Mdp); err != nil {
			return 0, errors.New("mot de passe illisible : le saisir à nouveau")
		}
	}
	essai, fin := context.WithTimeout(ctx, 30*time.Second)
	defer fin()
	nb, err := c.opt.Rapports.Essayer(essai, n, mdp, q.t)
	if err != nil {
		return 0, err
	}
	if n.Apres == rapportsmail.Effacer { // la boîte est la bonne ; effacer ne se rattrape pas
		if err := c.verifierCode(q); err != nil {
			return 0, err
		}
	}
	b, err := json.Marshal(n) // #nosec G117 -- mot de passe chiffré
	if err == nil {
		detail := n.Compte + " · " + n.Hote
		if n.Apres != "" {
			detail += " · " + n.Apres
		}
		err = c.ecrireReglageAudite(ctx, rapportsmail.CleReglage, string(b), "rapports_regles", detail, q)
	}
	if err == nil {
		c.opt.Rapports.Demander()
	}
	return nb, err
}

// postRapportsFichiers : POST /mail/reports, fichiers envoyés à la main.
func (c *Console) postRapportsFichiers(q *req) {
	if c.opt.Rapports == nil {
		http.NotFound(q.w, q.r)
		return
	}
	neufs, lus, err := func() (neufs, lus int, err error) {
		if err := q.r.ParseMultipartForm(TailleMaxRapports); err != nil {
			return 0, 0, errors.New("envoi illisible (12 Mo au plus)")
		}
		defer q.r.MultipartForm.RemoveAll() //nolint:errcheck // fichiers temporaires
		l := q.r.MultipartForm.File["fichier"]
		if len(l) == 0 {
			return 0, 0, errors.New("aucun fichier choisi")
		}
		if len(l) > 50 {
			return 0, 0, errors.New("cinquante fichiers au plus")
		}
		var tous []*rapportsmail.Rapport
		var errs []error
		for _, h := range l {
			fh, err := h.Open()
			if err != nil {
				return 0, 0, err
			}
			b, err := io.ReadAll(io.LimitReader(fh, rapportsmail.TailleMax+1))
			_ = fh.Close()
			if err == nil && len(b) > rapportsmail.TailleMax {
				err = errors.New("fichier trop gros")
			}
			var r []*rapportsmail.Rapport
			if err == nil {
				r, err = rapportsmail.Fichier(b)
			}
			if err != nil {
				if len(errs) < 5 {
					errs = append(errs, fmt.Errorf("%s : %w", coupeCle(h.Filename), err))
				}
				continue
			}
			tous = append(tous, r...)
		}
		neufs, _, err = c.opt.Rapports.Garder(q.r.Context(), q.t, tous)
		if err == nil && len(tous) == 0 {
			err = errors.Join(errs...)
		}
		return neufs, len(tous), err
	}()
	ok := q.Tf("%d rapport(s) ajouté(s)", neufs)
	if err == nil && neufs < lus {
		ok += " " + q.T("(les autres : déjà lus, trop vieux, ou pour un domaine que mirador ne connaît pas)")
	}
	c.retour(q, retourRapports(q.r.PostFormValue("serveur")), err, ok)
}
