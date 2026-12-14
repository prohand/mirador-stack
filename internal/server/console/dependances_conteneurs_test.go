// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// Dépendances des conteneurs (SPEC § 220) : section de la page Silences et
// dépendances ; noms inconnus refusés (texte gardé) ; enregistrement avec
// le code 2FA. Adresses d'exemple seulement.
func TestDependancesConteneurs(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "mail")
	s := func(nom string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", "mail"}, v...)
	}
	b.metriquesSimulees(t, []serieTest{
		{s("node_docker_container_restart_count", "name", "mailcowdockerized-crowdsec-1", "project", "mailcowdockerized"), constante(15)},
		{s("node_docker_container_restart_count", "name", "mailcowdockerized-cs-firewall-bouncer-1", "project", "mailcowdockerized"), constante(10)},
		{s("node_docker_container_compose_info", "name", "mailcowdockerized-crowdsec-1", "project", "mailcowdockerized",
			"service", "crowdsec", "depends_on", ""), constante(1)},
		{s("node_docker_container_compose_info", "name", "mailcowdockerized-cs-firewall-bouncer-1", "project", "mailcowdockerized",
			"service", "cs-firewall-bouncer", "depends_on", "crowdsec"), constante(1)},
	})
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('sondes', ?, 0)`,
		`[{"nom":"LAPI CrowdSec","type":"http","cible":"https://lapi.example.org/v1/heartbeat","depuis":"serveur","code":401}]`); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/mute")
	for _, attendu := range []string{`id="dependances-conteneurs"`, "Dépendances des conteneurs", "lues tout seules : 2 conteneurs", `name="dep_conteneurs"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	csrf := b.csrf(c, "/mute")
	ctx := context.Background()
	envoyer := func(texte string) string {
		b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"dependances_conteneurs"}, "dep_conteneurs": {texte}, "code": {b.code(secret)}})
		_, page, _ := b.get(c, "/mute")
		return page
	}
	// Sans code 2FA (mode administration fermé) : refusé.
	b.quitterModeAdmin(c)
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"dependances_conteneurs"}, "dep_conteneurs": {"mail/crowdsec -> sonde:LAPI CrowdSec"}})
	if txt, _, _ := notif.LireDepConteneurs(ctx, b.db); txt != "" {
		t.Fatalf("enregistré sans code : %q", txt)
	}
	// Noms inconnus : refusés, avec la raison ; le texte saisi est réaffiché.
	page := envoyer("mail/crowdsec -> sonde:LAPI Inconnue\nautre/x -> mail/crowdsec\nmail/fantome -> mail/crowdsec\n")
	for _, attendu := range []string{"sonde « LAPI Inconnue » inconnue", "machine « autre » inconnue", "conteneur « fantome » jamais vu", "mail/fantome -&gt; mail/crowdsec"} {
		if !strings.Contains(page, attendu) {
			t.Errorf("refus : %q absent", attendu)
		}
	}
	if txt, _, _ := notif.LireDepConteneurs(ctx, b.db); txt != "" {
		t.Fatalf("texte refusé enregistré : %q", txt)
	}
	// Service Compose ou nom complet, sonde connue : accepté.
	texte := "mail/crowdsec -> sonde:LAPI CrowdSec\nmail/cs-firewall-bouncer -> mail/mailcowdockerized-crowdsec-1\n"
	page = envoyer(texte)
	if txt, d, _ := notif.LireDepConteneurs(ctx, b.db); txt != texte || len(d.Liens) != 2 {
		t.Fatalf("enregistré : %q", txt)
	}
	if !strings.Contains(page, "mail/crowdsec -&gt; sonde:LAPI CrowdSec") {
		t.Error("texte enregistré non réaffiché")
	}
}
