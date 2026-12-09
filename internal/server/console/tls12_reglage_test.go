// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Case « Accepter TLS 1.2 » (SPEC § 171) : enregistrée et lue tout de suite
// par les écoutes (TLS12Reglage) quand mirador fait le HTTPS ; grisée et
// sans effet sur la valeur enregistrée derrière un proxy ou quand
// server.conf l'impose.
func TestReglageTLS12(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	envoyer := func(coche bool) {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(c, "/security")}, "inactivite": {"30"}, "duree_max": {"12"}, "verrou": {"15"},
			"mode_admin": {"10"}, "echecs": {"5"}, "passkey_seule": {"1"}, "confiance": {"1"},
			"confiance_max": {"30"}, "confiance_inactivite": {"7"}, "code": {b.code(secret)}}
		if coche {
			v.Set("tls12", "1")
		}
		b.h.avancer(31 * time.Second)
		b.post(c, "/security", v)
	}
	lire := func() bool {
		t.Helper()
		s, err := LireSecurite(ctx, b.db)
		if err != nil {
			t.Fatal(err)
		}
		return s.TLS12
	}

	// Derrière un proxy (TLS non fait par mirador) : case grisée, ignorée.
	_, corps, _ := b.get(c, "/security")
	if !strings.Contains(corps, `name="tls12" value="1"  disabled`) || !strings.Contains(corps, "le HTTPS est fait par le proxy inverse") {
		t.Error("case TLS 1.2 pas grisée derrière un proxy")
	}
	envoyer(true)
	if lire() || b.c.TLS12Reglage() {
		t.Error("TLS 1.2 enregistré alors que le TLS est fait par le proxy")
	}

	// TLS fait par mirador : la case compte, appliquée tout de suite.
	b.c.opt.TLSInterne = true
	if _, corps, _ = b.get(c, "/security"); strings.Contains(corps, `name="tls12" value="1"  disabled`) {
		t.Error("case TLS 1.2 grisée alors que mirador fait le TLS")
	}
	envoyer(true)
	if !lire() || !b.c.TLS12Reglage() {
		t.Error("case cochée : TLS 1.2 pas activé")
	}
	if _, corps, _ = b.get(c, "/security"); !strings.Contains(corps, `name="tls12" value="1" checked>`) {
		t.Error("case pas cochée à l'affichage")
	}
	envoyer(false)
	if lire() || b.c.TLS12Reglage() {
		t.Error("case décochée : TLS 1.2 encore actif")
	}

	// Imposé par server.conf : cochée, grisée, valeur enregistrée gardée.
	envoyer(true)
	b.c.opt.TLS12Fichier = true
	_, corps, _ = b.get(c, "/security")
	if !strings.Contains(corps, `name="tls12" value="1" checked disabled`) || !strings.Contains(corps, "Imposé par MIRADOR_TLS_12=oui") {
		t.Error("case pas cochée et grisée quand server.conf l'impose")
	}
	envoyer(false) // case grisée : le navigateur ne l'envoie pas
	if !lire() {
		t.Error("valeur enregistrée perdue en enregistrant avec la case grisée")
	}
}
