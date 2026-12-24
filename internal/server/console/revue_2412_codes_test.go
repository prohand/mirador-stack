// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/notif"
)

// Actions qui demandent maintenant le code 2FA, mode administration fermé
// (SPEC § 315).
func TestCodesDemandes(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pc")
	b.quitterModeAdmin(adm)
	csrf := b.csrf(adm, "/account")
	var id string
	if err := b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'pc'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	dans := b.h.maintenant().Add(48 * time.Hour).In(fuseau.Load()).Format("2006-01-02T15:04")
	for _, x := range []struct {
		chemin string
		v      url.Values
	}{
		{"/settings/notifications/templates", url.Values{"action": {"enregistrer"}, "type": {"alerte"}, "texte": {"x"}}},
		{"/settings/backups", url.Values{"action": {"maintenant"}}},
		{"/machines/pc", url.Values{"action": {"approuver"}}},
		{"/machines/pc", url.Values{"action": {"etiquettes"}, "groupe": {"g"}}},
		{"/machines/bulk", url.Values{"action": {"approuver_tout"}, "jusqua": {"99"}}},
		{"/machines/bulk", url.Values{"action": {"etiquettes"}, "m": {"pc"}, "machine": {"pc"}, "groupe": {"g"}}},
		{"/web-traffic/erase", url.Values{"confirmer": {"1"}}},
		{"/web-traffic/machine", url.Values{"machine": {id}, "exclure": {"1"}}},
		{"/web-traffic/detail", url.Values{"adresses": {"masquees"}}},
		{"/mute", url.Values{"action": {"silence"}, "duree": {"1h"}, "debut": {dans}, "selecteur": {`{instance="pc"}`}}},
	} {
		x.v.Set("csrf", csrf)
		_, _, h := b.post(adm, x.chemin, x.v)
		loc := h.Get("Location")
		if loc == "" {
			loc = "/account"
		}
		if _, page, _ := b.get(adm, loc); !strings.Contains(page, "code 2FA demandé (ou ouvrir") {
			t.Errorf("%s %v : code pas demandé (%s)", x.chemin, x.v["action"], loc)
		}
	}
	// Silence court, tout de suite : toujours sans code.
	b.post(adm, "/mute", url.Values{"csrf": {csrf}, "action": {"silence"}, "duree": {"1h"}, "selecteur": {`{instance="pc"}`}})
	if l, _ := notif.ListerSilences(context.Background(), b.db, false, b.h.maintenant()); len(l) != 1 {
		t.Errorf("silences : %d, attendu 1", len(l))
	}
}

// Seules les demandes montrées sont approuvées ensemble (SPEC § 315).
func TestApprouverToutMontrees(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	for i := 1; i <= attenteVisibles+3; i++ {
		if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, type, cree_le) VALUES (?, ?, 'en_attente', 'agent', ?)`, i, "m"+itoa(int64(i)), i); err != nil {
			t.Fatal(err)
		}
	}
	_, page, _ := b.get(adm, "/machines")
	if !strings.Contains(page, `name="jusqua" value="`+itoa(attenteVisibles)+`"`) {
		t.Error("le bouton « Approuver les… » porte sur des demandes cachées")
	}
}

// Fournisseur changé sans ressaisir le secret : refusé ; jamais dans
// l'audit, même chiffré (SPEC § 313).
func TestSecretOIDCAutreFournisseur(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	avant := ReglagesOIDC{Actif: true, Emetteur: "https://a.example.org", ClientID: "c", Secret: "chiffre:v1:xyz"}
	for _, x := range []struct {
		emetteur, client string
		refuse           bool
	}{{"https://a.example.org", "c", false}, {"https://b.example.org", "c", true}, {"https://a.example.org", "d", true}} {
		n := avant
		n.Emetteur, n.ClientID = x.emetteur, x.client
		if err := n.garderSecret(avant); (err != nil) != x.refuse || (n.Secret == "") != x.refuse {
			t.Errorf("%s %s : %v, secret gardé %v", x.emetteur, x.client, err, n.Secret != "")
		}
	}
	if err := ecrireReglageAudit(ctx, b.db, cleReglageOIDC, `{"client_id":"c","secret":"chiffre:v1:xyz"}`, "admin", "reglage_oidc", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	var apres, valeur string
	_ = b.db.QueryRow(`SELECT apres FROM audit WHERE action = 'reglage_oidc'`).Scan(&apres)
	_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, cleReglageOIDC).Scan(&valeur)
	if !strings.Contains(apres, "***") || strings.Contains(apres, "xyz") || !strings.Contains(valeur, "xyz") {
		t.Errorf("audit : %s ; réglage : %s", apres, valeur)
	}
}

// Sessions et appareils (SPEC § 314).
func TestSessionsConfiance314(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	_, secret := b.premierAdmin("admin", mdpAdmin)
	cl, _ := b.connecterConfiance("admin", mdpAdmin, secret)
	// Réglage coupé : la session déjà ouverte suit les durées habituelles.
	s := b.sessionDuClient(cl)
	sec := *b.c.securite.Load()
	sec.SansConfiance = true
	b.c.securite.Store(&sec)
	if !b.c.expiree(s, b.h.maintenant().Add(time.Duration(sec.DureeMax)+time.Minute)) {
		t.Error("session de confiance gardée 30 jours, réglage coupé")
	}
	// Nouvelle 2FA préparée : 10 min.
	s.SecretPropose, s.SecretProposeLe = "x", b.h.maintenant()
	if !nouvelle2FAPermise(s, b.h.maintenant()) || nouvelle2FAPermise(s, b.h.maintenant().Add(dureeNouvelle2FA+time.Second)) {
		t.Error("durée de la nouvelle 2FA")
	}
	// Adresses connues relues au démarrage : le verrou du compte ne
	// s'applique pas à elles.
	v := auth.NouveauxVerrous()
	if err := v.RelireAdresses(ctx, b.db, b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		v.EchecCompte("admin", true, 5, time.Hour, b.h.maintenant())
	}
	if v.BloqueCompte("admin", "127.0.0.1", b.h.maintenant()) || !v.BloqueCompte("admin", "203.0.113.9", b.h.maintenant()) {
		t.Error("adresse connue bloquée après un redémarrage, ou inconnue acceptée")
	}
	// Compte repris en main : plus de notifications sur l'ancien appareil.
	if _, err := b.db.Exec(`INSERT INTO abonnements_push(utilisateur_id, adresse, p256dh, auth, origine, appareil, cree_le)
		SELECT id, 'https://push.example.org/x', 'p', 'a', 'o', 'tel', 1 FROM utilisateurs WHERE nom = 'admin'`); err != nil {
		t.Fatal(err)
	}
	if err := auth.EffacerSecoursEtPasskeys(ctx, b.db, "admin"); err != nil {
		t.Fatal(err)
	}
	var n int
	if _ = b.db.QueryRow(`SELECT count(*) FROM abonnements_push`).Scan(&n); n != 0 {
		t.Errorf("%d appareil(s) encore prévenu(s)", n)
	}
}

// Beaucoup d'adresses avec de faux jetons : 100 lignes d'audit au plus par
// 10 min (SPEC § 314).
func TestAuditWebhookBorne(t *testing.T) {
	var a auditRefus
	t0, n := time.Now(), 0
	for i := 0; i < 5000; i++ {
		if a.noter(itoa(int64(i)), t0) {
			n++
		}
	}
	if n != 100 || !a.noter("autre", t0.Add(11*time.Minute)) {
		t.Errorf("%d lignes", n)
	}
}
