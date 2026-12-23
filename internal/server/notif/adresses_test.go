// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Adresses sans secret (SPEC § 304) : téléphone, webhook, file d'attente.
func TestAdressesSansSecret(t *testing.T) {
	const cible = "https://u:SECRET@h.example/etat?token=SECRET"
	t0 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	a := alerte(1, "SondeEnEchec", alertes.Critique, "lan", t0, "sonde", "Site", "cible", cible)
	a.Resume = "Sonde Site en échec (" + cible + ")" // écrit par une version d'avant
	groupe := cleGroupe(&a, []string{"alertname", "cible"})
	b, err := json.Marshal(&Message{Le: t0, Groupe: groupe, Gravite: a.Gravite, Type: TypeAlerte, Actives: []alertes.Alerte{a}, Nouvelles: 1})
	if err != nil {
		t.Fatal(err)
	}
	m, err := lireEnFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if m.Actives[0].Etiquettes.Get("cible") != cible {
		t.Error("étiquette changée : l'alerte ne serait plus reconnue")
	}
	c := chargeDe(m, Mise{}, 1)
	brut, _ := json.Marshal(c)
	if strings.Contains(string(brut), "SECRET") || !strings.Contains(c.Corps, "https://h.example/etat…") {
		t.Errorf("téléphone : %s", brut)
	}
	if c.Groupe != "alertname=SondeEnEchec,cible=https://h.example/etat…,sonde=Site" {
		t.Errorf("groupe : %s", c.Groupe)
	}
	corps, err := corpsWebhook("json", m, Mise{})
	if err != nil || strings.Contains(string(corps), "SECRET") {
		t.Errorf("webhook (%v) : %s", err, corps)
	}
	// Groupe sans adresse, ou adresse sans secret : clé inchangée.
	if n := groupeNote("alertname=SondeEnEchec,instance=lan", a.Etiquettes); n != "alertname=SondeEnEchec,instance=lan" {
		t.Errorf("clé changée : %s", n)
	}
}

// Regroupement par adresse : après un redémarrage, le groupe est retrouvé
// dans l'historique (pas de second message).
func TestAdressesGroupeRetrouve(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	r, _ := LireReglages(ctx, b.db)
	r.GrouperPar = []string{"alertname", "cible"}
	if err := EcrireReglages(ctx, b.db, r, cleTest, "test", b.horloge); err != nil {
		t.Fatal(err)
	}
	b.avancer(time.Second)
	b.debut(alerte(1, "SondeEnEchec", alertes.Critique, "lan", b.horloge, "sonde", "Site", "cible", "https://h.example/?token=SECRET"))
	ms := b.avancer(time.Minute)
	if len(ms) != 1 {
		t.Fatalf("un message attendu : %d", len(ms))
	}
	if err := NoterEnvoi(ctx, b.db, Envoi{Le: b.horloge, Canal: "telegram", Groupe: ms[0].groupeMontre(), Gravite: ms[0].Gravite, Type: ms[0].Type, Nb: 1, Statut: "ok"}); err != nil {
		t.Fatal(err)
	}
	if es, _ := ListerEnvois(ctx, b.db, 1); len(es) != 1 || strings.Contains(es[0].Groupe, "SECRET") {
		t.Errorf("historique : %+v", es)
	}
	var err error
	if b.g, err = Nouveau(ctx, Options{DB: b.db, Envoyeur: b.env, EnCours: func() []alertes.Alerte { return b.actives },
		Maintenant: func() time.Time { return b.horloge }}); err != nil {
		t.Fatal(err)
	}
	if ms := b.avancer(time.Minute); len(ms) != 0 {
		t.Errorf("annoncée une seconde fois : %d message(s)", len(ms))
	}
}
