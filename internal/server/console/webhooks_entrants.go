// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/entrants"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/web"
)

// Webhooks entrants (SPEC § 256) : réception /hook/<jeton> et pages
// Configuration › Intégrations › webhook.
//
// La réception est servie avant la liste d'adresses autorisées et sans
// session (Uptime Kuma, HetrixTools… appellent depuis Internet) : le jeton
// (144 bits, gardé haché) suffit, et il ne permet qu'une chose : ouvrir ou
// fermer des alertes de ce webhook. Débit limité par adresse et par
// webhook (300 par minute), corps limité à 64 Ko.

// hooksParMinute : 60 au début ; une grande coupure (100 sondes Uptime Kuma,
// un message chacune) puis le retour dépassait, et les messages de fin
// perdus laissaient des alertes ouvertes (SPEC § 274). 300 messages coûtent
// 0,04 s de calcul (§ 256.5).
const hooksParMinute = 300

// auditRefus : un refus noté dans l'audit au plus toutes les 10 min par
// adresse (un robot qui essaie des jetons ne remplit pas le journal d'audit).
type auditRefus struct {
	mu sync.Mutex
	le map[string]time.Time
}

func (a *auditRefus) noter(cle string, t time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.le == nil {
		a.le = map[string]time.Time{}
	}
	if t.Sub(a.le[cle]) < 10*time.Minute {
		return false
	}
	// Beaucoup d'adresses : 100 lignes par 10 min au plus, en tout (SPEC
	// § 314) ; chaque refus reste dans le journal du serveur.
	if len(a.le) >= 100 {
		for k, le := range a.le {
			if t.Sub(le) >= 10*time.Minute {
				delete(a.le, k)
			}
		}
		if len(a.le) >= 100 {
			return false
		}
	}
	a.le[cle] = t
	return true
}

// jetonHook : jeton de l'adresse (/hook/<jeton>) ou, à défaut, de l'en-tête
// « Authorization: Bearer <jeton> » (HetrixTools, Alertmanager, Uptime Kuma
// savent l'envoyer).
func jetonHook(r *http.Request) string {
	if j := strings.Trim(strings.TrimPrefix(r.URL.Path, "/hook/"), "/"); j != "" {
		return j
	}
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		return strings.TrimSpace(a[7:])
	}
	return ""
}

// servirHook : réception d'un message.
func (c *Console) servirHook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "méthode refusée : POST", http.StatusMethodNotAllowed)
		return
	}
	t := c.maintenant()
	adr := web.AdresseClient(r)
	if !c.hooks.permisN("ip:"+cleLimite(adr), t, hooksParMinute) {
		http.Error(w, "trop d'appels", http.StatusTooManyRequests)
		return
	}
	ctx := r.Context()
	wh, err := entrants.ParJeton(ctx, c.db, jetonHook(r))
	switch {
	case errors.Is(err, entrants.ErrInactif):
		_ = entrants.NoterRecu(ctx, c.db, wh.ID, entrants.Recu{Le: t, Statut: http.StatusForbidden, Resume: "webhook désactivé", Effet: entrants.EffetRefuse})
		http.Error(w, "webhook désactivé", http.StatusForbidden)
		return
	case err != nil:
		c.journal.Warn("webhook entrant : jeton inconnu", "ip", adr.String())
		if c.hooksAudit.noter(cleLimite(adr), t) {
			_ = Auditer(ctx, c.db, "webhook entrant", "webhook_refuse", "jeton inconnu", "", "", adr.String(), t)
		}
		http.Error(w, "jeton inconnu", http.StatusUnauthorized)
		return
	}
	if !c.hooks.permisN("w:"+strconv.FormatInt(wh.ID, 10), t, hooksParMinute) {
		http.Error(w, "trop d'appels pour ce webhook", http.StatusTooManyRequests)
		return
	}
	corps, err := io.ReadAll(http.MaxBytesReader(w, r.Body, entrants.TailleMax))
	if err != nil {
		_ = entrants.NoterRecu(ctx, c.db, wh.ID, entrants.Recu{Le: t, Statut: http.StatusRequestEntityTooLarge,
			Resume: "message de plus de 64 Ko", Effet: entrants.EffetRefuse})
		http.Error(w, "message trop gros (64 Ko au plus)", http.StatusRequestEntityTooLarge)
		return
	}
	ms, err := entrants.Decoder(wh.Format, corps)
	if err != nil {
		_ = entrants.NoterRecu(ctx, c.db, wh.ID, entrants.Recu{Le: t, Statut: http.StatusBadRequest, Resume: err.Error(), Effet: entrants.EffetIllisible})
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	avant, _ := entrants.Alertes(ctx, c.db, c.nomsDuParc(ctx))
	effets, change, err := entrants.Appliquer(ctx, c.db, wh, ms, t, func() bool {
		return c.hooksOuvertures.Prendre(ingestion.CleMachine(wh.ID), 1, t)
	})
	if err != nil {
		c.journal.Error("webhook entrant", "webhook", wh.Nom, "erreur", err)
		http.Error(w, "erreur du serveur", http.StatusInternalServerError)
		return
	}
	if slices.Contains(effets, entrants.EffetSouvent) && c.hooksAudit.noter("w:"+strconv.FormatInt(wh.ID, 10), t) {
		c.journal.Warn("webhook entrant : trop d'alertes en peu de temps, nouvelles refusées", "webhook", wh.Nom)
	}
	if change {
		c.ecrireAlertesEntrantes(ctx, avant, t)
	}
	// Réponse : un compte seulement (rien du message n'est renvoyé ; le
	// détail est sur la page du webhook, « Derniers messages »).
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, "OK "+strconv.Itoa(len(effets))+"\n")
}

// ecrireAlertesEntrantes : séries des alertes reçues, écrites tout de suite
// et moteur réveillé (alerte en quelques secondes, sans attendre le tour
// de la minute). avant : alertes d'avant le changement ; celles dont une
// étiquette a changé ont leur ancienne série mise à 0.
func (c *Console) ecrireAlertesEntrantes(ctx context.Context, avant []entrants.Alerte, t time.Time) {
	if c.opt.Metriques == nil {
		return
	}
	l, err := entrants.Alertes(ctx, c.db, c.nomsDuParc(ctx))
	if err != nil {
		return
	}
	if err := c.opt.Metriques.Ecrire(ctx, append(entrants.Series(l, t), entrants.Series(entrants.Remplacees(avant, l, t), t)...)); err != nil {
		c.journal.Warn("webhook entrant : séries non écrites", "erreur", err)
		return
	}
	if c.opt.Alertes != nil {
		c.opt.Alertes.Reveiller()
	}
}

// nomsDuParc : machines approuvées (machine des alertes reçues).
func (c *Console) nomsDuParc(ctx context.Context) []string {
	ms, _ := c.machines(ctx)
	noms := make([]string, 0, len(ms))
	for _, m := range ms {
		if m.Statut == "approuvee" {
			noms = append(noms, m.Nom)
		}
	}
	sort.Strings(noms)
	return noms
}

// --- Pages --------------------------------------------------------------------------------

// choixWebhook : une option d'une liste (valeur, libellé).
type choixWebhook struct{ Valeur, Texte string }

var gravitesWebhook = []choixWebhook{{"critical", "critique"}, {"warning", "avertissement"}, {"info", "info"}}

var finsAutoWebhook = []choixWebhook{{"900", "15 min"}, {"3600", "1 h"}, {"14400", "4 h"}, {"86400", "24 h"}, {"0", "jamais"}}

// ligneRecuVue : un message reçu, prêt pour la page.
type ligneRecuVue struct {
	Quand, Source, Resume, Effet, Classe string
	Statut                               int
}

// donneesWebhook : page d'un webhook (ou formulaire de création).
type donneesWebhook struct {
	W        entrants.Webhook
	Nouveau  bool // formulaire de création
	Format   entrants.InfoFormat
	Formats  []entrants.InfoFormat
	Jeton    string // en clair : seulement juste après création / nouveau jeton
	URL      string // adresse à donner à l'outil
	Base     string
	Gravites []choixWebhook
	FinsAuto []choixWebhook
	FinAuto  string // valeur choisie (secondes)
	Recus    []ligneRecuVue
	Sources  []entrants.Source
	Machines []string
	Ouvertes []entrants.Alerte
	Exemple  string // corps à envoyer (JSON simple, Alertmanager…)
	Curl     string // commande d'essai
	Dernier  string // dernier message accepté
}

func (c *Console) pageNouveauWebhook(q *req) {
	f := q.r.URL.Query().Get("format")
	if !entrants.FormatConnu(f) {
		f = entrants.FormatUptimeKuma
	}
	d := donneesWebhook{Nouveau: true, Formats: entrants.Formats, Gravites: gravitesWebhook, FinsAuto: finsAutoWebhook, FinAuto: "3600",
		W: entrants.Webhook{Format: f, Gravite: "critical", Nom: entrants.NomFormat(f)}}
	d.Format = infoFormat(f)
	c.rendre(q, "webhook_entrant", "Nouveau webhook entrant", "integrations", d)
}

// introuvableWebhook : page 404 (webhook supprimé, numéro faux).
func (c *Console) introuvableWebhook(q *req) {
	c.rendreCode(q, http.StatusNotFound, "introuvable", "Webhook introuvable", "integrations", nil)
}

func infoFormat(f string) entrants.InfoFormat {
	for _, x := range entrants.Formats {
		if x.Cle == f {
			return x
		}
	}
	return entrants.InfoFormat{Cle: f, Nom: f}
}

// lireFormWebhook : réglages saisis.
func lireFormWebhook(q *req) entrants.Webhook {
	f := q.r.PostForm
	fin, _ := strconv.ParseInt(f.Get("fin_auto"), 10, 64)
	return entrants.Webhook{Nom: strings.TrimSpace(f.Get("nom")), Format: f.Get("format"), Gravite: f.Get("gravite"),
		FinAuto: time.Duration(fin) * time.Second, Actif: f.Get("actif") != "non"}
}

func (c *Console) postNouveauWebhook(q *req) {
	ctx := q.r.Context()
	if err := c.verifierCode(q); err != nil {
		c.retour(q, "/integrations/webhooks/new?format="+url.QueryEscape(q.r.PostForm.Get("format")), err, "")
		return
	}
	w := lireFormWebhook(q)
	id, jeton, err := entrants.Creer(ctx, c.db, w, q.qui(), q.t)
	if err != nil {
		c.retour(q, "/integrations/webhooks/new?format="+url.QueryEscape(w.Format), err, "")
		return
	}
	_ = Auditer(ctx, c.db, q.qui(), "webhook_entrant_cree", w.Nom, "", entrants.NomFormat(w.Format), q.ip.String(), q.t)
	c.flash(q, q.Tf("webhook « %s » créé : copiez l'adresse maintenant, elle ne sera plus montrée", w.Nom), "")
	c.rendreWebhook(q, id, jeton)
}

func (c *Console) pageWebhook(q *req) {
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	if err != nil {
		c.introuvableWebhook(q)
		return
	}
	c.rendreWebhook(q, id, "")
}

// rendreWebhook : page d'un webhook ; jeton en clair si on vient de le créer.
func (c *Console) rendreWebhook(q *req, id int64, jeton string) {
	ctx := q.r.Context()
	w, err := entrants.Lire(ctx, c.db, id)
	if err != nil {
		c.introuvableWebhook(q)
		return
	}
	d := donneesWebhook{W: w, Format: infoFormat(w.Format), Jeton: jeton, Base: "https://" + q.r.Host,
		Gravites: gravitesWebhook, FinsAuto: finsAutoWebhook, FinAuto: strconv.FormatInt(int64(w.FinAuto/time.Second), 10)}
	d.URL = d.Base + "/hook/" + premierTexte(jeton, "<jeton>")
	d.Exemple, d.Curl = exempleWebhook(w.Format, d.URL)
	if !w.DernierLe.IsZero() {
		d.Dernier = dureeLisible(q.t.Sub(w.DernierLe))
	}
	noms := c.nomsDuParc(ctx)
	d.Machines = noms
	d.Sources, _ = entrants.Sources(ctx, c.db, id, noms)
	if l, err := entrants.Alertes(ctx, c.db, noms); err == nil {
		for _, a := range l {
			if a.WebhookID == id && a.Fermee.IsZero() {
				d.Ouvertes = append(d.Ouvertes, a)
			}
		}
	}
	rs, _ := entrants.Recus(ctx, c.db, id, 20)
	for _, r := range rs {
		v := ligneRecuVue{Quand: heureRecu(q, r.Le), Source: r.Source, Resume: r.Resume, Effet: r.Effet, Statut: r.Statut}
		switch {
		case r.Statut >= 300:
			v.Classe = "attention"
		case r.Effet == entrants.EffetOuverte || r.Effet == entrants.EffetGardee:
			v.Classe = "erreur"
		case r.Effet == entrants.EffetFermee:
			v.Classe = "ok"
		}
		d.Recus = append(d.Recus, v)
	}
	c.rendre(q, "webhook_entrant", w.Nom, "integrations", d)
}

// heureRecu : « 22:41:05 » aujourd'hui, « 19/12 22:41 » avant.
func heureRecu(q *req, t time.Time) string {
	t = t.In(fuseau.Load())
	if m := q.t.In(fuseau.Load()); t.YearDay() == m.YearDay() && t.Year() == m.Year() {
		return t.Format("15:04:05")
	}
	return t.Format("02/01 15:04")
}

func (c *Console) postWebhook(q *req) {
	ctx := q.r.Context()
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	if err != nil {
		c.introuvableWebhook(q)
		return
	}
	avant, err := entrants.Lire(ctx, c.db, id)
	if err != nil {
		c.introuvableWebhook(q)
		return
	}
	vers := "/integrations/webhooks/" + strconv.FormatInt(id, 10)
	f := q.r.PostForm
	alertesAvant, _ := entrants.Alertes(ctx, c.db, c.nomsDuParc(ctx))
	msg := ""
	switch f.Get("action") {
	case "modifier":
		w := lireFormWebhook(q)
		w.ID, w.Format = id, avant.Format
		if err = c.verifierCode(q); err != nil { // désactiver ferme ses alertes (SPEC § 315)
			break
		}
		if err = entrants.Modifier(ctx, c.db, w, q.t); err == nil {
			msg = "webhook modifié"
			if w.Actif != avant.Actif {
				c.hooksOuvertures.Oublier(ingestion.CleMachine(id))
			}
			if !w.Actif && avant.Ouvertes > 0 {
				msg = "webhook désactivé : ses alertes se terminent"
			}
			c.ecrireAlertesEntrantes(ctx, alertesAvant, q.t)
			_ = Auditer(ctx, c.db, q.qui(), "webhook_entrant_modifie", avant.Nom, resumeWebhook(avant), resumeWebhook(w), q.ip.String(), q.t)
		}
	case "jeton":
		if err = c.verifierCode(q); err != nil {
			break
		}
		var jeton string
		if jeton, err = entrants.NouveauJeton(ctx, c.db, id); err == nil {
			c.hooksOuvertures.Oublier(ingestion.CleMachine(id))
			_ = Auditer(ctx, c.db, q.qui(), "webhook_entrant_jeton", avant.Nom, "", "", q.ip.String(), q.t)
			c.flash(q, "nouveau jeton : l'ancien est refusé ; copiez l'adresse maintenant", "")
			c.rendreWebhook(q, id, jeton)
			return
		}
	case "supprimer":
		if err = c.verifierCode(q); err != nil {
			break
		}
		if err = entrants.Supprimer(ctx, c.db, id); err == nil {
			c.hooksOuvertures.Oublier(ingestion.CleMachine(id))
			_ = Auditer(ctx, c.db, q.qui(), "webhook_entrant_supprime", avant.Nom, "", "", q.ip.String(), q.t)
			c.ecrireAlertesEntrantes(ctx, nil, q.t)
			c.retour(q, "/integrations", nil, q.Tf("webhook « %s » supprimé : ses alertes se terminent", avant.Nom))
			return
		}
	case "machine":
		src, m := f.Get("source"), f.Get("machine")
		auto := m == "*auto"
		if m == "*aucune" {
			m = ""
		}
		if !auto && m != "" && !slices.Contains(c.nomsDuParc(ctx), m) {
			err = errors.New(q.Tf("machine inconnue : %s", m))
			break
		}
		if err = entrants.ChoisirMachine(ctx, c.db, id, src, m, auto); err == nil {
			msg = q.Tf("machine de « %s » enregistrée", src)
			_ = Auditer(ctx, c.db, q.qui(), "webhook_entrant_machine", avant.Nom+" : "+src, "", premierTexte(m, map[bool]string{true: "auto", false: "aucune"}[auto]), q.ip.String(), q.t)
			c.ecrireAlertesEntrantes(ctx, alertesAvant, q.t)
		}
	case "terminer":
		if err = entrants.Terminer(ctx, c.db, id, f.Get("cle"), q.t); errors.Is(err, entrants.ErrInconnu) {
			err = errors.New("cette alerte n'est plus ouverte")
		}
		if err == nil {
			msg = "alerte terminée"
			_ = Auditer(ctx, c.db, q.qui(), "webhook_entrant_termine", avant.Nom+" : "+f.Get("cle"), "", "", q.ip.String(), q.t)
			c.ecrireAlertesEntrantes(ctx, alertesAvant, q.t)
		}
	default:
		err = errors.New("action inconnue")
	}
	c.retour(q, vers, err, msg)
}

func resumeWebhook(w entrants.Webhook) string {
	etat := "actif"
	if !w.Actif {
		etat = "désactivé"
	}
	return fmt.Sprintf("%s · %s · fin auto %s · %s", w.Nom, w.Gravite, w.FinAuto, etat)
}

// exempleWebhook : corps d'exemple et commande d'essai, selon le format.
func exempleWebhook(format, adresse string) (exemple, curl string) {
	switch format {
	case entrants.FormatAlertmanager:
		exemple = "receivers:\n  - name: mirador\n    webhook_configs:\n      - url: " + adresse + "\n        send_resolved: true"
		curl = `curl -sS -X POST -H 'Content-Type: application/json' -d '{"alerts":[{"status":"firing","labels":{"alertname":"Essai","severity":"warning","instance":"essai"},"annotations":{"summary":"Essai depuis Alertmanager"},"fingerprint":"essai"}]}' '` + adresse + `'`
	case entrants.FormatHetrixTools:
		curl = `curl -sS -X POST -H 'Content-Type: application/json' -d '{"monitor_id":"essai","monitor_name":"essai","monitor_status":"offline","monitor_errors":{"Paris":"timeout"}}' '` + adresse + `'`
	case entrants.FormatJSON:
		exemple = `{"titre": "Onduleur sur batterie", "etat": "probleme", "gravite": "critique",
 "machine": "nas", "message": "secteur coupé depuis 2 min"}
// fin : même titre et même machine (ou même "cle"), "etat": "ok"`
		curl = `curl -sS -X POST -H 'Content-Type: application/json' -d '{"titre":"Essai","etat":"probleme","gravite":"info","machine":"essai"}' '` + adresse + `'`
	default: // Uptime Kuma
		curl = `curl -sS -X POST -H 'Content-Type: application/json' -d '{"heartbeat":{"status":0,"msg":"essai"},"monitor":{"name":"essai"}}' '` + adresse + `'`
	}
	return exemple, curl
}
