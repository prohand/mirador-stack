// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// Ce qui est signalé comme un secret, et ce qui est seulement masqué
// (SPEC § 429). Valeurs inventées.
func TestSecretVu(t *testing.T) {
	m, err := NewMasqueur(ModelesDisponibles(), []string{`dossier-\d+`})
	if err != nil {
		t.Fatal(err)
	}
	for ligne, genre := range map[string]string{
		`(root) CMD (mysqldump -uroot -pabcdef base > /srv/x.sql)`: "mots_de_passe",
		`sauvegarde --password "un secret long" --hote x`:          "mots_de_passe",
		`connexion à postgres://app:motdepasse@db:5432/app`:        "mots_de_passe",
		`{"user":"x","password":"Azerty1234"}`:                     "mots_de_passe",
		`GET /api?access_token=a1b2c3d4e5f6 200`:                   "tokens",
		`X-Api-Key: 0f9e8d7c6b5a4f3e`:                              "cles_api",
		`authorization: Bearer abc.def123.ghi456`:                  "autorisation",

		`Access denied for user 'x'@'y' (using password: YES)`: "",
		`token: expired`:                                       "",
		`invalid token: 12345678`:                              "",
		`password=$DB_PASSWORD_2024`:                           "",
		`password=********`:                                    "",
		`postgres://app:xxxxx@db/app`:                          "",
		`secret=/run/secrets/base2024`:                         "",
		`password=[REDACTED1234]`:                              "",
		`carte 4111 1111 1111 1111`:                            "",
		`courriel a1b2c3@exemple.fr`:                           "",
		`dossier-12345678`:                                     "",
		`Failed password for root from 192.0.2.4 port 22 ssh2`: "",
		`session opened for user root`:                         "",
	} {
		masquee, vu := m.MasquerVoir(ligne)
		if vu != genre {
			t.Errorf("%s : %q, %q attendu", ligne, vu, genre)
		}
		if masquee != m.Masquer(ligne) {
			t.Errorf("%s : masquage différent", ligne)
		}
	}
}

func seriesSecrets(tr *Traitement) (out []string) {
	b := metrics.NewBatch(8, nil)
	tr.Metriques(b)
	for _, s := range b.Samples {
		if s.Name != "mirador_logs_secrets_total" {
			continue
		}
		x := ""
		for _, l := range s.Labels[:s.N] {
			x += l.Value + "|"
		}
		out = append(out, fmt.Sprintf("%s%v", x, s.Value))
	}
	return out
}

func TestComptesSecrets(t *testing.T) {
	m, _ := NewMasqueur(ModelesPlancher, nil)
	h := time.Unix(1_766_000_000, 0)
	tr := NewTraitement(Options{Debit: 1e6, Rafale: 1e6, Masque: m}, NewLot("m", "journal", "", "", 1<<20), NewLot("m", "docker", "", "", 1<<20))
	tr.horloge = func() time.Time { return h }
	cron := &journal.Entree{Temps: h, Priorite: 6, Unite: "cron.service", Ident: "CRON", Message: "(root) CMD (mysqldump -uroot -pabcdef base)"}
	tr.Traiter(cron)
	tr.Traiter(cron)
	tr.Traiter(&journal.Entree{Temps: h, Priorite: 6, Unite: "session-42.scope", Ident: "sudo", Message: "COMMAND=/usr/bin/mysql -pabcdef"})
	tr.TraiterDocker(h, "token=a1b2c3d4e5", "appli", "stdout")
	tr.TraiterDocker(h, "token: expired", "autre-appli", "stdout")
	if l := seriesSecrets(tr); len(l) != 3 || strings.Contains(strings.Join(l, ""), "|2") {
		t.Fatalf("premier envoi, à zéro : %v", l)
	}
	l := strings.Join(seriesSecrets(tr), " ")
	for _, a := range []string{"journal|cron.service|mots_de_passe|2", "journal|sudo|mots_de_passe|1", "docker|appli|tokens|1"} {
		if !strings.Contains(l, a) {
			t.Errorf("%s absent de %s", a, l)
		}
	}
	for i := range 200 {
		tr.TraiterDocker(h, "token=a1b2c3d4e5", fmt.Sprintf("ct%d", i), "stdout")
	}
	if n := len(seriesSecrets(tr)); n > maxSecrets+1 {
		t.Errorf("%d séries", n)
	}
	h = h.Add(oubliSecrets + time.Minute)
	if l := seriesSecrets(tr); len(l) != 0 {
		t.Errorf("anciens gardés : %v", l)
	}
}
