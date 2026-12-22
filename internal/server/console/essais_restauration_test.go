// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
)

func TestLireDateEssai(t *testing.T) {
	m := time.Date(2026, 12, 21, 1, 30, 0, 0, fuseau.Load())
	for s, ok := range map[string]bool{"": true, "2026-12-21": true, "2026-12-20": true, "2026-12-22": false, "2010-01-01": false, "21/12/2026": false} {
		le, err := lireDateEssai(s, m)
		if (err == nil) != ok {
			t.Errorf("%q : %v", s, err)
		}
		if ok && s != "" && time.Unix(le, 0).In(fuseau.Load()).Format(time.DateOnly) != s {
			t.Errorf("%q : autre jour noté", s)
		}
	}
}

// Essais de restauration (SPEC § 279) : prévoir, noter, rappeler, renommer.
func TestEssaisRestauration(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	m := b.h.maintenant()
	if _, err := b.c.db.Exec(`INSERT INTO taches(cle, machine, source, nom, periode, cree_le, sauvegarde) VALUES ('nas|systemd|restic-data', 'nas', 'systemd', 'restic-data', 86400, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	page := func() string { _, p, _ := b.get(cl, "/backups"); return p }
	envoyer := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(cl, "/backups"))
		b.post(cl, "/backups", v)
	}
	essais := func() map[string]essaiPrevu { return b.c.lireCouverture(t.Context()).Essais }
	if p := page(); !strings.Contains(p, "1 sauvegarde suivie sans essai prévu") || !strings.Contains(p, "Aucun essai prévu") {
		t.Errorf("sauvegarde sans essai pas proposée :\n%s", extrait(p, "sans-essai"))
	}
	envoyer(url.Values{"action": {"essai_prevoir"}, "machine": {"nas"}, "quoi": {"restic-data"}, "jours": {"180"}})
	p := page()
	for _, x := range []string{"jamais essayée", "1 essai de restauration à faire", "tous les 180 jours"} {
		if !strings.Contains(p, x) {
			t.Errorf("prévu : %q absent", x)
		}
	}
	if strings.Contains(p, "sans essai prévu") {
		t.Error("encore proposée après « Prévoir »")
	}
	if txt := b.c.texteRapportSauv(t.Context(), m); !strings.Contains(txt, "🧪 Essai de restauration à faire : 1 (nas · restic-data)") {
		t.Errorf("rapport :\n%s", txt)
	}
	// Refusés : rien ne change.
	for _, v := range []url.Values{
		{"action": {"essai_prevoir"}, "machine": {"inconnue"}, "quoi": {"x"}, "jours": {"180"}},
		{"action": {"essai_prevoir"}, "machine": {""}, "quoi": {" "}, "jours": {"180"}},
		{"action": {"essai_prevoir"}, "machine": {"nas"}, "quoi": {"restic-data"}, "jours": {"0"}},
		{"action": {"essai_noter"}, "cle": {"nas|restic-data"}},
		{"action": {"essai_noter"}, "cle": {"nas|restic-data"}, "resultat": {"ok"}, "le": {m.AddDate(0, 0, 2).Format(time.DateOnly)}},
		{"action": {"essai_noter"}, "cle": {"autre"}, "resultat": {"ok"}},
	} {
		envoyer(v)
	}
	if e := essais(); len(e) != 1 || e["nas|restic-data"].Jours != 180 || len(e["nas|restic-data"].Essais) != 0 {
		t.Fatalf("saisie refusée enregistrée : %+v", e)
	}
	// Raté : à refaire tout de suite. Réussi : tranquille 180 jours.
	envoyer(url.Values{"action": {"essai_noter"}, "cle": {"nas|restic-data"}, "resultat": {"rate"}, "note": {"clé <perdue>"}})
	if p = page(); !strings.Contains(p, `<span class="pastille erreur">raté</span>`) || !strings.Contains(p, "clé &lt;perdue&gt;") || !strings.Contains(p, "1 essai de restauration à faire") {
		t.Errorf("raté :\n%s", extrait(p, "restic-data"))
	}
	envoyer(url.Values{"action": {"essai_noter"}, "cle": {"nas|restic-data"}, "resultat": {"ok"}})
	if p = page(); strings.Contains(p, "essai de restauration à faire") || !strings.Contains(p, `<span class="pastille ok">réussi</span>`) || !strings.Contains(p, "essais notés (2)") {
		t.Errorf("réussi :\n%s", extrait(p, "restic-data"))
	}
	if txt := b.c.texteRapportSauv(t.Context(), m); strings.Contains(txt, "🧪") {
		t.Errorf("rapport après un essai réussi :\n%s", txt)
	}
	// Un essai plus ancien noté après coup ne remplace pas le dernier.
	envoyer(url.Values{"action": {"essai_noter"}, "cle": {"nas|restic-data"}, "resultat": {"rate"}, "le": {m.AddDate(0, 0, -20).Format(time.DateOnly)}})
	cv := b.c.lireCouverture(t.Context())
	if v := essaisVue(cv, m); len(v) != 1 || v[0].AFaire || !v[0].Dernier.OK || len(v[0].Essais) != 3 {
		t.Errorf("essai ancien : %+v", v)
	}
	if v := essaisVue(cv, m.AddDate(0, 0, 181)); !v[0].AFaire {
		t.Error("181 jours après : pas à refaire")
	}
	// Dix essais gardés au plus.
	for range 9 {
		envoyer(url.Values{"action": {"essai_noter"}, "cle": {"nas|restic-data"}, "resultat": {"ok"}})
	}
	if n := len(essais()["nas|restic-data"].Essais); n != maxEssaisGardes {
		t.Errorf("%d essais gardés", n)
	}
	// Suit un renommage de machine.
	if err := flotte.Renommer(t.Context(), b.c.db, "nas", "nas2", "test", m); err != nil {
		t.Fatal(err)
	}
	if e := essais(); len(e["nas2|restic-data"].Essais) != maxEssaisGardes || len(e) != 1 {
		t.Errorf("après renommage : %+v", e)
	}
	envoyer(url.Values{"action": {"essai_retirer"}, "cle": {"nas2|restic-data"}})
	if len(essais()) != 0 {
		t.Error("retirer ignoré")
	}
	var n int
	if _ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action LIKE 'essai_restauration_%'`).Scan(&n); n != 14 {
		t.Errorf("%d lignes d'audit", n)
	}
}
