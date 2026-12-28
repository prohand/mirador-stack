// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"testing"

	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/transparence"
)

// Carte des certificats (SPEC § 471) : la fiche ne parle que de son domaine,
// et « Rien à vérifier » n'est dit que d'un domaine déjà lu.
func TestCertificatsParDomaine(t *testing.T) {
	b := nouveauBanc(t)
	h := b.h.maintenant().Unix() - 7200
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.c.opt.Certificats = &transparence.Suivi{DB: b.c.db, Journal: b.c.journal}
	var l []string
	for i := range 60 {
		l = append(l, fmt.Sprintf(`{"id":"%d","vu":%d,"fin":%d,"autorite":"Autorité N","noms":["n%d.example.net"],"raison":"nom jamais vu"}`, i, h, h+9_000_000, i))
	}
	dns := `{}`
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.org","example.net","example.com","exemple.fr"]', 0, 't'),
		('dns_public.resultats', ?, 0, 't'), ('transparence.resultats', ?, 0, 't')`,
		fmt.Sprintf(`{"edition":5,"le":%d,"domaines":{"example.org":%[2]s,"example.net":%[2]s,"example.com":%[2]s,"exemple.fr":%[2]s}}`, h, dns),
		fmt.Sprintf(`{"example.org":{"le":%[1]d,"appris":1},"example.net":{"le":%[1]d,"appris":1,"nouveaux":[%[2]s]},"exemple.fr":{"le":%[1]d,"appris":1,"erreur":"Cert Spotter répond 500",
			"nouveaux":[{"id":"99","vu":%[3]d,"fin":%[4]d,"autorite":"Autorité F","noms":["exemple.fr"],"raison":"nom jamais vu"}]}}`, h, strings.Join(l, ","), h-86400, h+9_000_000))
	b.reglerInterface(t, `{"certificats":true}`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	attente := "en attente de première lecture"
	pageContient(t, page("/domains/example.org"), []string{"Certificats à vérifier", "Rien à vérifier", "nouvelle. Lu "}, []string{attente, "répond 500", "Autorité N"})
	pageContient(t, page("/domains/example.com"), []string{"1 domaine " + attente}, []string{"Rien à vérifier", "répond 500"})
	pageContient(t, page("/domains/example.net"), []string{"Autorité N"}, []string{"Rien à vérifier", "répond 500", attente})
	// Plus vieux que les 50 d'un autre domaine : montré quand même.
	pageContient(t, page("/domains/exemple.fr"), []string{"Autorité F", "répond 500"}, []string{"Rien à vérifier", "Autorité N"})
	pageContient(t, page(cheminDomaines), []string{"Autorité N", "1 domaine " + attente}, []string{"Rien à vérifier"})
}
