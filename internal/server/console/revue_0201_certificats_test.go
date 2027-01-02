// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/notif"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

// N° 13 : un certificat expiré derrière une tâche en retard.
func TestBandeauCertificatExpire(t *testing.T) {
	for _, c := range []struct {
		age   time.Duration
		texte string
	}{{3*24*time.Hour + time.Hour, "expiré depuis 3 j · jellyfin"}, {time.Hour, "expiré depuis moins d'un jour · jellyfin"}} {
		b := nouveauBanc(t)
		b.metriquesSimulees(t, []serieTest{
			{[]string{"__name__", "ssl_cert_not_after_timestamp_seconds", "instance", "jellyfin", "path", "/etc/x/cert.pem"}, constante(float64(b.h.maintenant().Add(-c.age).Unix()))},
			{[]string{"__name__", "mirador_tache_echeance_timestamp_seconds", "instance", "nas", "source", "timer", "tache", "x"}, constante(1000)},
		})
		d := &donneesAccueil{Machines: 5, SauvegardeOK: true, Canaux: []notif.EtatCanal{{}}}
		r := b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
		if r.Bandeau.Classe == "ok" || r.Bandeau.Titre != "Certificat expiré : /etc/x/cert.pem" || r.Bandeau.Texte != c.texte {
			t.Errorf("bandeau : %+v", r.Bandeau)
		}
		if len(r.Regarder) != 1 || r.Regarder[0].Icone != "calendrier" {
			t.Errorf("à regarder : %+v", r.Regarder)
		}
		cl, _ := b.premierAdmin("admin", mdpAdmin)
		for _, p := range []string{"/", "/wall"} {
			if _, corps, _ := b.get(cl, p); !strings.Contains(corps, "Expiré") || strings.Contains(corps, "<b>-") {
				t.Errorf("%s : certificat expiré pas dit", p)
			}
		}
	}
}

// N° 13, page Santé : « expiré », pas « expire dans 0 min ».
func TestSanteCertificatSyslogExpire(t *testing.T) {
	b := nouveauBanc(t)
	b.executer(t, `INSERT INTO machines(id, nom, statut, type, cree_le) VALUES (77, 'collecteur-lan', 'approuvee', 'collecteur', 1)`)
	b.executer(t, `INSERT INTO certificats_syslog(machine_id, nom, csr, csr_recue_le, certificat, fin) VALUES (77, 'syslog.lan', 'x', 1, '', ?)`, b.h.maintenant().Add(-time.Hour).Unix())
	l := b.c.ligneCertificats(t.Context(), b.h.maintenant())
	if l.Etat != "erreur" || l.Alerte != "certificat expiré" || len(l.Chiffres) != 1 || l.Chiffres[0].Valeur != "expiré" {
		t.Errorf("%+v", l)
	}
}
