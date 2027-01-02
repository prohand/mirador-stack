// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/web"
)

// Réglages de la messagerie : serveurs suivis (SPEC § 375, 379), clé des
// actions (§ 380) et réception des événements de Stalwart (§ 379).

type reglagesMail struct {
	Edite    messagerie.Reglage // serveur modifié ; ID vide : ajout
	Ajout    bool
	Possible bool // encore de la place
	Secret   string
	URL      string // où Stalwart envoie ses événements
	ACle     bool   // clé de signature déjà créée
	// Commandes à coller pour préparer Stalwart.
	CmdLecture, CmdAction, CmdEvenements string
	DernierRecu                          int64
}

func (c *Console) reglagesMail(q *req, d *donneesMail) error {
	v := q.r.URL.Query()
	g := &d.G
	g.Possible = len(d.Serveurs) < messagerie.MaxServeurs
	g.Ajout = len(d.Serveurs) == 0 || v.Get("ajouter") != "" && g.Possible
	g.Edite = messagerie.Reglage{Jours: messagerie.JoursDefaut, Genre: messagerie.Mailcow}
	if g.Ajout {
		if v.Get("genre") == messagerie.Stalwart {
			g.Edite.Genre = messagerie.Stalwart
			g.CmdLecture = messagerie.CommandeCle("https://mail.example.org", false)
		}
		return nil
	}
	r, err := messagerie.LireReglage(q.r.Context(), c.db, d.R.ID)
	if err != nil {
		return err
	}
	g.ACle = r.Secret != ""
	g.URL = "https://" + q.r.Host + cheminHookMail + r.ID
	if !d.E.DernierEnvoi.IsZero() {
		g.DernierRecu = d.E.DernierEnvoi.Unix()
	}
	r.Cle, r.CleAction, r.Secret = "", "", ""
	g.Edite = r
	if r.Genre == messagerie.Stalwart {
		g.CmdLecture, g.CmdAction = messagerie.CommandeCle(r.Adresse, false), messagerie.CommandeCle(r.Adresse, true)
	}
	return nil
}

// LienAjout : le formulaire d'ajout, pour ce genre de serveur.
func (d donneesMail) LienAjout(genre string) string {
	return cheminMail + "?" + url.Values{"vue": {"reglages"}, "ajouter": {"1"}, "genre": {genre}}.Encode()
}

// postMail : POST /mail.
func (c *Console) postMail(q *req) {
	if c.opt.Messagerie == nil {
		c.fonctionAbsente(q, "mail")
		return
	}
	f := champs{q}
	ici := cheminMailReglages
	if s := f.texte("serveur"); s != "" {
		ici += "&" + url.Values{"serveur": {s}}.Encode()
	}
	switch f.texte("action") {
	case "relire":
		c.opt.Messagerie.Demander()
		vers := cheminMail
		if s := f.texte("serveur"); s != "" {
			vers += "?" + url.Values{"serveur": {s}}.Encode()
		}
		c.retour(q, vers, nil, "lecture demandée : résultat dans quelques secondes")
	case "enregistrer":
		id, version, err := c.reglerMail(q, f)
		if err == nil {
			ici = cheminMailReglages + "&" + url.Values{"serveur": {id}}.Encode()
		} else if f.texte("serveur") == "" { // le formulaire d'ajout revient
			ici = donneesMail{}.LienAjout(f.texte("genre"))
		}
		c.retour(q, ici, err, q.Tf("serveur %s enregistré : première lecture dans la minute", strings.TrimSpace(nomGenre(f.texte("genre"))+" "+version)))
	case "retirer":
		err := c.changerServeurConnu(q, "mail_retire", f.texte("serveur"), func(l []messagerie.Reglage, i int) ([]messagerie.Reglage, error) {
			return slices.Delete(l, i, i+1), nil
		})
		if err == nil {
			err = c.opt.Messagerie.Synchroniser(context.WithoutCancel(q.r.Context()))
		}
		if err == nil && c.opt.Messagerie.Regles() == 0 { // le prochain ajouté sera lu
			err = c.appliquer(context.WithoutCancel(q.r.Context()), c.changerMail(q, true)...)
		}
		c.retour(q, cheminMailReglages, err, "serveur retiré : messages gardés ici supprimés")
	case "cle_action":
		c.retour(q, ici, c.reglerActions(q, f), "actions allumées")
	case "eteindre", "allumer": // interrupteur de l'onglet Réglages (SPEC § 584)
		oui := f.texte("action") == "allumer"
		c.retour(q, cheminMailReglages, c.appliquer(context.WithoutCancel(q.r.Context()), c.changerMail(q, oui)...), texteService(oui))
	case "sans_actions":
		err := c.changerServeurConnu(q, "mail_actions_eteintes", f.texte("serveur"), func(l []messagerie.Reglage, i int) ([]messagerie.Reglage, error) {
			l[i].CleAction = ""
			return l, nil
		})
		c.retour(q, ici, err, "actions éteintes, clé d'écriture supprimée")
	case "secret":
		c.secretMail(q, f)
	case "agir":
		c.agirMail(q, f)
	case "rapports", "sans_rapports", "lire_rapports", "ecarter_rapport", "recompter_rapport":
		c.postRapports(q, f)
	default:
		c.retour(q, ici, errors.New("action inconnue"), "")
	}
}

// changerMail : interrupteur de la messagerie. Éteinte, les serveurs,
// leurs clés et les messages déjà lus sont gardés, mais plus rien n'est lu.
func (c *Console) changerMail(q *req, oui bool) []reglageChange {
	if oui != c.opt.Messagerie.Eteint() {
		return nil // déjà fait
	}
	val, action := "1", "mail_eteint"
	if oui {
		val, action = "", "mail_allume"
	}
	ctx := context.WithoutCancel(q.r.Context())
	return []reglageChange{{
		ecrire: func(tx *sql.Tx) error {
			return ecrireReglageAuditTx(ctx, tx, messagerie.CleEteint, val, q.qui(), action, "", q.t)
		},
		suite: func() error {
			if err := c.opt.Messagerie.Synchroniser(ctx); err != nil {
				return err
			}
			c.opt.Messagerie.Demander()
			return nil
		}}}
}

// changerServeurs : lit la liste, change le serveur id, l'écrit. id vide :
// i vaut -1 (ajout).
func (c *Console) changerServeurs(q *req, action, id string, f func([]messagerie.Reglage, int) ([]messagerie.Reglage, error)) error {
	c.muMail.Lock() // deux formulaires en même temps
	defer c.muMail.Unlock()
	ctx := q.r.Context()
	l, err := messagerie.LireReglages(ctx, c.db)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(l, func(r messagerie.Reglage) bool { return r.ID == id })
	if i < 0 && id != "" {
		return errors.New("serveur introuvable : recharger la page")
	}
	objet := ""
	if i >= 0 {
		objet = l[i].Nom + " · " + l[i].Adresse
	}
	if l, err = f(l, i); err != nil {
		return err
	}
	if objet == "" && len(l) > 0 {
		objet = l[len(l)-1].Nom + " · " + l[len(l)-1].Adresse
	}
	b, err := json.Marshal(l) // #nosec G117 -- clés chiffrées
	if err != nil {
		return err
	}
	return c.ecrireReglageAudite(ctx, messagerie.CleReglage, string(b), action, objet, q)
}

// changerServeurConnu : comme changerServeurs, pour ce qui demande un serveur
// déjà enregistré (un formulaire sans numéro de serveur est refusé).
func (c *Console) changerServeurConnu(q *req, action, id string, f func([]messagerie.Reglage, int) ([]messagerie.Reglage, error)) error {
	if id == "" {
		return errors.New("serveur introuvable : recharger la page")
	}
	return c.changerServeurs(q, action, id, f)
}

// cleSaisie : lettres, chiffres et tirets.
func cleSaisie(cle string) error {
	if len(cle) > 500 || strings.ContainsFunc(cle, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("clé de l'API : lettres, chiffres et tirets seulement")
	}
	return nil
}

func (c *Console) reglerMail(q *req, f champs) (id, version string, err error) {
	ctx := q.r.Context()
	avant, err := messagerie.LireReglage(ctx, c.db, f.texte("serveur"))
	if err != nil {
		return "", "", err
	}
	n := avant
	n.SansSujet, n.Nom = !f.coche("sujets"), f.texte("nom")
	if avant.ID == "" {
		if n.Genre = messagerie.Mailcow; f.texte("genre") == messagerie.Stalwart {
			n.Genre = messagerie.Stalwart
		}
	}
	if n.Adresse, err = messagerie.Adresse(f.texte("adresse")); err != nil {
		return "", "", err
	}
	if n.Nom == "" {
		n.Nom = strings.TrimPrefix(n.Adresse, "https://")
	}
	if len([]rune(n.Nom)) > 60 || strings.ContainsFunc(n.Nom, func(r rune) bool { return r < ' ' }) {
		return "", "", errors.New("nom : 60 caractères au plus")
	}
	if n.Jours, err = strconv.Atoi(f.texte("jours")); err != nil || n.Jours < 1 || n.Jours > messagerie.JoursMax {
		return "", "", errors.New("conservation : entre 1 et 30 jours")
	}
	cle := f.texte("cle_api")
	neuve := cle != ""
	switch {
	case cleSaisie(cle) != nil:
		return "", "", cleSaisie(cle)
	case neuve:
	case avant.Cle == "":
		return "", "", errors.New("clé de l'API à saisir")
	case n.Adresse != avant.Adresse: // sinon elle partirait chez un autre
		return "", "", errors.New("adresse changée : saisir aussi la clé de l'API")
	default:
		if cle, err = secrets.Dechiffrer(c.opt.Cle, messagerie.UsageCle(avant.ID), avant.Cle); err != nil {
			return "", "", errors.New("clé de l'API illisible : la saisir à nouveau")
		}
	}
	essai, fin := context.WithTimeout(ctx, 20*time.Second)
	defer fin()
	if version, err = c.opt.Messagerie.Essayer(essai, n, cle); err != nil {
		return "", "", err
	}
	err = c.changerServeurs(q, "mail_regle", avant.ID, func(l []messagerie.Reglage, i int) ([]messagerie.Reglage, error) {
		if j := slices.IndexFunc(l, func(r messagerie.Reglage) bool { return r.Adresse == n.Adresse }); j >= 0 && j != i {
			return nil, errors.New("ce serveur est déjà suivi")
		}
		if j := slices.IndexFunc(l, func(r messagerie.Reglage) bool { return strings.EqualFold(r.Nom, n.Nom) }); j >= 0 && j != i {
			return nil, errors.New("nom déjà pris par un autre serveur")
		}
		if i < 0 {
			if len(l) >= messagerie.MaxServeurs {
				return nil, errors.New("cinq serveurs au plus")
			}
			n.ID = messagerie.NouvelID(l)
		}
		if i >= 0 { // l'essai a pris du temps : ce qui a changé ailleurs reste
			if l[i].Adresse != avant.Adresse {
				return nil, errors.New("serveur changé entre-temps : recharger la page")
			}
			n.Cle, n.CleAction, n.Secret = l[i].Cle, l[i].CleAction, l[i].Secret
		}
		if n.Adresse != avant.Adresse { // cette clé non plus ne part pas chez un autre
			n.CleAction = ""
		}
		if neuve {
			var err error
			if n.Cle, err = secrets.Chiffrer(c.opt.Cle, messagerie.UsageCle(n.ID), cle); err != nil {
				return nil, err
			}
		}
		if i < 0 {
			return append(l, n), nil
		}
		l[i] = n
		return l, nil
	})
	if err != nil {
		return "", "", err
	}
	if err := c.opt.Messagerie.Synchroniser(context.WithoutCancel(ctx)); err != nil {
		return "", "", err
	}
	c.opt.Messagerie.Demander()
	if c.opt.DNSPublic != nil { // ses domaines
		c.opt.DNSPublic.Demander()
	}
	return n.ID, version, nil
}

// reglerActions : clé d'écriture, essayée avant d'être gardée.
func (c *Console) reglerActions(q *req, f champs) error {
	if err := c.verifierCode(q); err != nil {
		return err
	}
	cle := f.texte("cle_ecriture")
	if cle == "" {
		return errors.New("clé d'écriture à saisir")
	}
	if err := cleSaisie(cle); err != nil {
		return err
	}
	ctx := q.r.Context()
	r, err := messagerie.LireReglage(ctx, c.db, f.texte("serveur"))
	if err != nil || r.ID == "" {
		return errors.Join(err, errors.New("serveur introuvable : recharger la page"))
	}
	essai, fin := context.WithTimeout(ctx, 20*time.Second)
	defer fin()
	if err := c.opt.Messagerie.EssayerAction(essai, r, cle); err != nil {
		return err
	}
	x, err := secrets.Chiffrer(c.opt.Cle, messagerie.UsageAction(r.ID), cle)
	if err != nil {
		return err
	}
	return c.changerServeurs(q, "mail_actions_allumees", r.ID, func(l []messagerie.Reglage, i int) ([]messagerie.Reglage, error) {
		if l[i].Adresse != r.Adresse {
			return nil, errors.New("serveur changé entre-temps : recharger la page")
		}
		l[i].CleAction = x
		return l, nil
	})
}

// secretMail : clé qui signe les envois de Stalwart, montrée une seule fois.
func (c *Console) secretMail(q *req, f champs) {
	var b [32]byte
	_, _ = rand.Read(b[:])
	secret := base64.RawURLEncoding.EncodeToString(b[:])
	err := c.verifierCode(q)
	if err == nil {
		err = c.changerServeurs(q, "mail_signature", f.texte("serveur"), func(l []messagerie.Reglage, i int) ([]messagerie.Reglage, error) {
			if i < 0 || l[i].Genre != messagerie.Stalwart {
				return nil, errors.New("action inconnue")
			}
			x, err := secrets.Chiffrer(c.opt.Cle, messagerie.UsageSecret(l[i].ID), secret)
			l[i].Secret = x
			return l, err
		})
	}
	if err != nil {
		c.retour(q, cheminMailReglages+"&"+url.Values{"serveur": {f.texte("serveur")}}.Encode(), err, "")
		return
	}
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	d.Vue = "reglages"
	if err := c.reglagesMail(q, &d); err != nil {
		c.erreurMail(q, err)
		return
	}
	d.G.Secret, d.G.CmdEvenements = secret, messagerie.CommandeEvenements(d.G.Edite.Adresse, d.G.URL, secret)
	q.w.Header().Set("Cache-Control", "no-store")
	c.rendre(q, "mail", "Messagerie", "mail", d)
}

// --- Événements envoyés par Stalwart ----------------------------------------------

const (
	cheminHookMail  = "/hook/messagerie/"
	hookMailMinute  = 600 // envois par minute et par serveur
	signatureEntete = "X-Signature"
)

const (
	envoisMail     = 4 // lus en même temps, un par adresse
	delaiCorpsMail = 10 * time.Second
	attenteMail    = 15 * time.Second
)

// placesMail : personne ne prend toutes les places à lui seul. Une adresse
// qui a déjà signé juste a la sienne à part (SPEC § 439) : avant, des envois
// lents sans signature valable bloquaient ceux du vrai serveur.
type placesMail struct {
	mu   sync.Mutex
	pris map[string]bool // vrai : place à part
	sure map[string]bool // adresses ayant signé juste
}

func (p *placesMail) reconnaitre(adr string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sure == nil || len(p.sure) >= 32 && !p.sure[adr] { // quelques serveurs au plus
		p.sure = map[string]bool{}
	}
	p.sure[adr] = true
}

// libre : une place pour cette adresse ? (p.mu tenu)
func (p *placesMail) libre(adr string) bool {
	if _, deja := p.pris[adr]; deja {
		return false
	}
	n := 0
	for _, a := range p.pris {
		if a == p.sure[adr] {
			n++
		}
	}
	return n < envoisMail
}

func (p *placesMail) prendre(ctx context.Context, adr string) (rendre func(), ok bool) {
	for fin := time.Now().Add(attenteMail); time.Now().Before(fin); {
		p.mu.Lock()
		if p.libre(adr) {
			if p.pris == nil {
				p.pris = map[string]bool{}
			}
			p.pris[adr] = p.sure[adr]
			p.mu.Unlock()
			return func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				delete(p.pris, adr)
			}, true
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil, false
}

// servirHookMail : POST /hook/messagerie/ID. Hors session : la signature fait
// foi, et rien n'est renvoyé.
func (c *Console) servirHookMail(w http.ResponseWriter, r *http.Request) {
	t, adr := c.maintenant(), web.AdresseClient(r)
	refuser := func(code int, texte string) { http.Error(w, texte, code) }
	if r.Method != http.MethodPost {
		refuser(http.StatusMethodNotAllowed, "méthode refusée : POST")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, cheminHookMail)
	if c.opt.Messagerie == nil || len(id) > 10 || !c.hooks.permisN("mail:"+cleLimite(adr), t, hookMailMinute) {
		refuser(http.StatusTooManyRequests, "trop d'appels")
		return
	}
	if c.opt.Messagerie.Eteint() { // Stalwart réessaiera
		refuser(http.StatusServiceUnavailable, "messagerie éteinte")
		return
	}
	s := c.opt.Messagerie.Un(id)
	signature := r.Header.Get(signatureEntete)
	inconnu := func() {
		c.journal.Warn("messagerie : envoi refusé, signature fausse", "ip", adr.String())
		if c.hooksAudit.noter("mail:"+cleLimite(adr), t) {
			_ = Auditer(r.Context(), c.db, "messagerie", "mail_envoi_refuse", "signature fausse", "", "", adr.String(), t)
		}
		refuser(http.StatusUnauthorized, "signature fausse")
	}
	if s == nil || signature == "" || len(signature) > 100 {
		inconnu()
		return
	}
	reglage, err := messagerie.LireReglage(r.Context(), c.db, id)
	if err != nil {
		refuser(http.StatusInternalServerError, "erreur du serveur")
		return
	}
	secret := ""
	if reglage.Genre == messagerie.Stalwart && reglage.Secret != "" {
		if secret, err = secrets.Dechiffrer(c.opt.Cle, messagerie.UsageSecret(id), reglage.Secret); err != nil {
			c.journal.Error("messagerie : clé de signature illisible", "erreur", err)
		}
	}
	if secret == "" {
		inconnu()
		return
	}
	// Peu d'envois lus à la fois : le corps est gardé en mémoire jusqu'à la
	// signature. Un envoi lent rend vite sa place.
	rendre, ok := c.placesMail.prendre(r.Context(), cleLimite(adr))
	if !ok {
		refuser(http.StatusServiceUnavailable, "occupé, réessayer")
		return
	}
	defer rendre()
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(delaiCorpsMail)) // sans effet dans les essais
	corps, err := io.ReadAll(http.MaxBytesReader(w, r.Body, messagerie.TailleEnvoi))
	if err != nil {
		refuser(http.StatusRequestEntityTooLarge, "envoi trop gros ou coupé")
		return
	}
	switch err := s.Recevoir(r.Context(), t, secret, signature, corps); {
	case errors.Is(err, messagerie.ErrSignature):
		inconnu()
	case errors.Is(err, messagerie.ErrEnvoi):
		refuser(http.StatusBadRequest, "envoi illisible")
	case err != nil:
		c.journal.Error("messagerie : envoi de Stalwart", "erreur", err)
		refuser(http.StatusInternalServerError, "erreur du serveur") // il réessaiera
	default:
		c.placesMail.reconnaitre(cleLimite(adr))
		w.WriteHeader(http.StatusNoContent)
	}
}
