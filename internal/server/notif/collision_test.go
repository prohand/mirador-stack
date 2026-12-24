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

// Étiquettes « x » calculées pour ces tests : l'alerte qui la porte a la même
// empreinte (labels.Hash, 64 bits sans secret) qu'une autre alerte.
const (
	xCommeAgentMuet = "jpxRuPlZiy05IR2lnPFVWx"        // BmcInjoignable de pc1 = AgentMuet de nas
	xCommeSSH       = "vK5iH99KyQcjbA9J9HqCkbJQAv5zK" // web.service = ssh.service de nas
	empreinteSSH    = "4631730530730317718"           // clé écrite par la version d'avant
)

func memeEmpreinte(t *testing.T, a, b alertes.Alerte) {
	t.Helper()
	if a.Etiquettes.Hash() != b.Etiquettes.Hash() || a.Etiquettes == b.Etiquettes {
		t.Fatalf("collision attendue : %s et %s", a.Etiquettes, b.Etiquettes)
	}
}

// Un agent fabrique un avertissement qui a l'empreinte de l'alerte critique
// d'une autre machine : la critique part quand même, avec son nom, même si
// l'avertissement est sous silence, et sa fin aussi.
func TestCollisionEntreMachines(t *testing.T) {
	for _, silence := range []bool{false, true} {
		b := nouveauBanc(t)
		piege := alerte(1, "BmcInjoignable", alertes.Avertissement, "pc1", b.horloge, "job", "bmc", "x", xCommeAgentMuet)
		if silence {
			if _, err := AjouterSilence(context.Background(), b.db, `{instance="pc1"}`, b.horloge, 24*time.Hour, "moi", "", b.horloge); err != nil {
				t.Fatal(err)
			}
		}
		b.debut(piege)
		if m := b.avancer(time.Minute); len(m) != map[bool]int{false: 1, true: 0}[silence] {
			t.Fatalf("silence %v, avertissement seul : %d message(s)", silence, len(m))
		}

		muet := alerte(2, "AgentMuet", alertes.Critique, "nas", b.horloge)
		memeEmpreinte(t, muet, piege)
		b.actives = []alertes.Alerte{muet, piege} // critiques d'abord, comme EnCours
		b.g.Recevoir([]alertes.Evenement{{Type: "debut", Alerte: muet}})
		m := b.avancer(time.Minute)
		if len(m) != 1 || m[0].Gravite != alertes.Critique || m[0].Nouvelles != 1 || m[0].Actives[0].Machine() != "nas" {
			t.Fatalf("silence %v, critique de nas : %+v", silence, m)
		}
		if r := b.g.RaisonSourdine(&muet); r != "" {
			t.Errorf("silence %v, critique de nas en sourdine : %q", silence, r)
		}

		b.fin(muet)
		m = b.avancer(10 * time.Minute)
		if len(m) != 1 || m[0].Type != TypeResolution || m[0].Resolues[0].Machine() != "nas" {
			t.Fatalf("silence %v, fin de la critique : %+v", silence, m)
		}
	}
}

// Une alerte ne se tait jamais elle-même, mais une autre de même empreinte
// n'est pas elle.
func TestCollisionInhibition(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	muet := alerte(1, "AgentMuet", alertes.Critique, "nas", t0)
	piege := alerte(2, "BmcInjoignable", alertes.Avertissement, "pc1", t0, "job", "bmc", "x", xCommeAgentMuet)
	memeEmpreinte(t, muet, piege)
	_, tues, err := ViserInhibition(`{severity=~"critical|warning"}`, `{severity=~"critical|warning"}`, nil, []alertes.Alerte{muet, piege}, nil)
	if err != nil || len(tues) != 2 {
		t.Fatalf("aperçu : %d alerte(s) tue(s), 2 attendues (%v)", len(tues), err)
	}
	fs, err := LireSelecteur(`{severity=~"critical|warning"}`)
	if err != nil {
		t.Fatal(err)
	}
	s := &Sourdine{inhibitions: []Inhibition{{fsource: fs, fcible: fs}}}
	if r := s.Raison(&piege, []alertes.Alerte{muet}, t0); !strings.HasPrefix(r, "inhibée par AgentMuet") {
		t.Errorf("piège inhibé par la critique : %q", r)
	}
	if r := s.Raison(&muet, []alertes.Alerte{muet}, t0); r != "" {
		t.Errorf("alerte tue par elle-même : %q", r)
	}
}

func deuxServices(t *testing.T) (ssh, web alertes.Alerte) {
	t.Helper()
	t0 := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	ssh = alerte(1, "ServiceArrete", alertes.Critique, "nas", t0, "name", "ssh.service")
	web = alerte(2, "ServiceArrete", alertes.Critique, "nas", t0, "name", "web.service", "x", xCommeSSH)
	memeEmpreinte(t, ssh, web)
	return ssh, web
}

// rangeeAvant : message mis en file par la version d'avant (tables par
// empreinte des étiquettes, sans nom JSON).
func rangeeAvant(t *testing.T, as ...alertes.Alerte) []byte {
	t.Helper()
	l, err := json.Marshal(as)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(`{"Le":"2026-12-23T08:01:00Z","Groupe":"g","Gravite":"critical","Type":"alerte","Nouvelles":1,` +
		`"Actives":` + string(l) + `,"Resolues":null,"Secours":"","Systeme":"",` +
		`"Extraits":{"` + empreinteSSH + `":["ligne de sshd"]},"Changements":{"` + empreinteSSH + `":"paquets mis à jour"},` +
		`"Causes":{"` + empreinteSSH + `":{"Texte":"cause de ssh"}},"Raisons":{"` + empreinteSSH + `":"raison de ssh"},` +
		`"Instables":{"` + empreinteSSH + `":3},"Fois":{"` + empreinteSSH + `":7}}`)
}

// textesDeSSH : morceaux du message venus de chacune des tables.
var textesDeSSH = []string{"ligne de sshd", "paquets mis à jour", "cause de ssh", "raison de ssh", "Instable : ouverte 3 fois", "🔂"}

// Message en file depuis la version d'avant : envoyé avec tous ses textes.
func TestFileVersionAvant(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	horloge := time.Date(2026, 12, 23, 8, 5, 0, 0, time.UTC)
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", horloge); err != nil {
		t.Fatal(err)
	}
	tg := &canalSimule{nom: NomTelegram}
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Maintenant: func() time.Time { return horloge },
		DerniereEvaluationOK: func() time.Time { return horloge },
		Fabrique:             func(*Canaux, []byte) (map[string]Canal, error) { return map[string]Canal{NomTelegram: tg}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ssh, _ := deuxServices(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO file_notifications(cree_le, gravite, message) VALUES (?, ?, ?)`,
		horloge.UnixMilli(), alertes.Critique, string(rangeeAvant(t, ssh))); err != nil {
		t.Fatal(err)
	}
	p.Tour(ctx)
	recus := tg.vider()
	if len(recus) != 1 || p.TailleFile(ctx) != 0 {
		t.Fatalf("%d message(s) reçu(s), %d en file", len(recus), p.TailleFile(ctx))
	}
	for _, x := range textesDeSSH {
		if !strings.Contains(recus[0], x) {
			t.Errorf("%q absent :\n%s", x, recus[0])
		}
	}
}

// Même chose, mais une autre alerte du message a la même empreinte : les
// textes ne sont donnés à aucune des deux.
func TestFileVersionAvantCollision(t *testing.T) {
	ssh, web := deuxServices(t)
	for _, as := range [][]alertes.Alerte{{ssh, web}, {web, ssh}, {ssh, web, ssh}} {
		m, err := lireEnFile(rangeeAvant(t, as...))
		if err != nil {
			t.Fatal(err)
		}
		txt := Texte(m, Mise{Fuseau: time.UTC})
		if strings.Count(txt, "ServiceArrete sur nas") != len(as) {
			t.Errorf("alertes absentes :\n%s", txt)
		}
		for _, x := range textesDeSSH {
			if strings.Contains(txt, x) {
				t.Errorf("%q attribué sans savoir à qui :\n%s", x, txt)
			}
		}
	}
}

// Message mis en file par cette version : chaque alerte garde ses textes,
// même à empreinte égale ; la version d'avant (retour arrière) sait encore
// le lire, sans ces textes.
func TestFileAllerRetour(t *testing.T) {
	ssh, web := deuxServices(t)
	brut, err := json.Marshal(&Message{Type: TypeAlerte, Actives: []alertes.Alerte{ssh, web}, Nouvelles: 2,
		Extraits: map[string][]string{cleAlerte(ssh.Etiquettes): {"ligne de sshd"}, cleAlerte(web.Etiquettes): {"ligne du site"}},
		Raisons:  map[string]string{cleAlerte(web.Etiquettes): "raison du site"}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := lireEnFile(brut)
	if err != nil {
		t.Fatal(err)
	}
	d := donneesModele(m, Mise{})
	if d.Actives[0].Logs != "ligne de sshd" || d.Actives[0].Raison != "" ||
		d.Actives[1].Logs != "ligne du site" || d.Actives[1].Raison != "raison du site" {
		t.Errorf("textes mélangés : %+v", d.Actives)
	}
	var avant struct {
		Actives []alertes.Alerte
		anciensTextes
	}
	if err := json.Unmarshal(brut, &avant); err != nil || len(avant.Actives) != 2 || avant.Extraits != nil {
		t.Errorf("illisible par la version d'avant : %v %+v", err, avant)
	}
}
