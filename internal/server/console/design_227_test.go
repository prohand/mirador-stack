// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"html/template"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Navigation et cohérence (SPEC § 227) : machines voisines sur la fiche,
// noms alignés (onglet du navigateur = titre de la page), dates.
func TestNavigation227(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2", "web3")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/web2")
	for _, attendu := range []string{`rel="prev" href="/machines/web1"`, `rel="next" href="/machines/web3"`, `class="voisines"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("fiche web2 : %q absent", attendu)
		}
	}
	if _, corps, _ = b.get(c, "/machines/web3"); strings.Contains(corps, `rel="next"`) || !strings.Contains(corps, `rel="prev" href="/machines/web2"`) {
		t.Error("dernière machine : pas de suivante attendue, web2 en précédente")
	}
	for chemin, titre := range map[string]string{
		"/mute":            "<title>Silences et maintenances — Mirador</title>",
		"/security":        "<title>Sécurité de l&#39;interface · Réglages — Mirador</title>",
		"/settings/ipam":   "<title>IPAM · Réglages — Mirador</title>",
		"/ipam":            "<title>IPAM — Mirador</title>",
		"/templates":       `href="/templates">Modèles de surveillance</a>`,
		"/web-traffic":     "",
		"/settings/server": "· Réglages — Mirador</title>",
	} {
		code, corps, _ := b.get(c, chemin)
		if code != 200 || titre == "" {
			continue
		}
		if !strings.Contains(corps, titre) {
			t.Errorf("%s : %q absent", chemin, titre)
		}
	}
	if _, corps, _ = b.get(c, "/audit"); !strings.Contains(corps, `href="/audit">Journal d'audit</a>`) {
		t.Error("onglet « Journal d'audit » attendu (comme le titre de la page)")
	}
}

// Dates (SPEC § 227.12) : plus de secondes ; « il y a » avec la date
// complète au survol.
func TestQuand227(t *testing.T) {
	f := fonctionsFR()
	ms := time.Date(2026, 12, 16, 21, 56, 38, 0, time.UTC).UnixMilli()
	if d := f["dateMs"].(func(int64) string)(ms); strings.Count(d, ":") != 1 {
		t.Errorf("dateMs = %q : sans secondes attendu", d)
	}
	h := string(f["quandMs"].(func(int64) template.HTML)(ms))
	if !strings.HasPrefix(h, `<time datetime="2026-12-16T21:56:38Z" title="`) || !strings.Contains(h, "il y a") {
		t.Errorf("quandMs = %q", h)
	}
}

// Suppression d'une machine (SPEC § 228) : logs cachés tout de suite (choix
// d'office), métriques effacées (case cochée d'office), message clair.
func TestSupprimerMachine228(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	c, secret := b.premierAdmin("admin", mdpAdmin)
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	m := b.h.maintenant().Add(-time.Minute).UnixMilli()
	_ = jx.Ecrire(context.Background(), []stockage.Ligne{
		{T: m, Msg: "a", Champs: map[string]string{"host": "web1"}},
		{T: m, Msg: "b", Champs: map[string]string{"host": "web2"}},
	})
	_, corps, _ := b.get(c, "/machines/web1/delete")
	for _, attendu := range []string{`name="historique" value="1" checked`, `name="logs" value="cacher" checked`, `value="effacer"`, `value="garder"`, "Les alertes passées et le journal"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("formulaire de suppression : %q absent", attendu)
		}
	}
	csrf := b.csrf(c, "/machines/web1")
	b.h.avancer(31 * time.Second)
	_, _, h := b.post(c, "/machines/web1", url.Values{"csrf": {csrf}, "action": {"supprimer"}, "logs": {"cacher"}, "code": {b.code(secret)}})
	if h.Get("Location") != "/machines" {
		t.Fatalf("suppression : retour %q", h.Get("Location"))
	}
	_, corps, _ = b.get(c, "/machines")
	if !strings.Contains(corps, "Machine supprimée : logs cachés") {
		t.Error("message « Machine supprimée : logs cachés » absent")
	}
	r := journaux.Requete{Debut: m - 1000, Fin: m + 1000, Limite: 10}
	res, _ := jx.Chercher(context.Background(), r, journaux.LimitesRechercheDefaut())
	if len(res.Lignes) != 1 || res.Lignes[0].Champs["host"] != "web2" {
		t.Errorf("logs après suppression de web1 : %+v (seule la ligne de web2 attendue)", res.Lignes)
	}
}
