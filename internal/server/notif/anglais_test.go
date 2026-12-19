// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Langue des messages (SPEC § 159) : en anglais, les textes écrits par
// mirador sont traduits ; les noms de machines, résumés et noms techniques
// restent tels quels. En français (ou sans langue), rien ne change.
// Depuis le 19/12 (SPEC § 245) : un résumé ou une description au catalogue
// (règles de mirador, « données absentes ») est traduit, comme dans
// l'interface ; un texte écrit par l'utilisateur reste tel quel.

// TestMessageAnglaisResumeConnu : résumé « données absentes » et résumé
// d'une règle de mirador traduits ; résumé de l'utilisateur gardé.
func TestMessageAnglaisResumeConnu(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	a := alerte(9, "ChargeHaute", alertes.Critique, "pc1", t0)
	a.Resume = "pc1 : données absentes (règle ChargeHaute)"
	b := alerte(10, "AgentMuet", alertes.Critique, "pc2", t0)
	b.Resume = "pc2 ne remonte plus de métriques"
	c := alerte(11, "Perso", alertes.Critique, "pc3", t0)
	c.Resume = "Mon texte à moi"
	m := &Message{Le: t0, Type: TypeAlerte, Actives: []alertes.Alerte{a, b, c}}
	h := Texte(m, Mise{Fuseau: time.UTC, Langue: i18n.EN})
	for _, attendu := range []string{"pc1: no data (rule ChargeHaute)", "pc2 no longer sends metrics", "Mon texte à moi"} {
		if !strings.Contains(h, attendu) {
			t.Errorf("%q absent de :\n%s", attendu, h)
		}
	}
	if f := Texte(m, Mise{Fuseau: time.UTC}); !strings.Contains(f, "pc1 : données absentes (règle ChargeHaute)") {
		t.Errorf("français changé :\n%s", f)
	}
}

// TestMessageAnglaisAlerte : une alerte qui se déclenche, en anglais.
func TestMessageAnglaisAlerte(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	a := alerte(7, "CpuEleve", alertes.Critique, "pc1", t0)
	a.AcquitteePar = "alice"
	m := &Message{Le: t0.Add(26 * time.Hour), Type: TypeRappel, Actives: []alertes.Alerte{a}, Dependantes: 2}
	o := Mise{HTML: true, Fuseau: time.UTC, Lien: "https://mirador.example.org", Langue: i18n.EN}
	h := Texte(m, o)
	for _, attendu := range []string{"🔁 <b>Reminder</b>: still ongoing", "<code>pc1</code> · since Nov 10 12:00 (1d 2h) · value 42",
		"✔ acknowledged by alice", "(+ 2 muted alerts from dependent devices)", "https://mirador.example.org/alerts/7"} {
		if !strings.Contains(h, attendu) {
			t.Errorf("anglais : %q absent de :\n%s", attendu, h)
		}
	}
	for _, francais := range []string{"depuis", "valeur", "Rappel", "acquittée", "sourdine"} {
		if strings.Contains(h, francais) {
			t.Errorf("anglais : %q (français) dans :\n%s", francais, h)
		}
	}
	// Le même message en français : inchangé.
	o.Langue = ""
	f := Texte(m, o)
	for _, attendu := range []string{"🔁 <b>Rappel</b> : toujours en cours", "<code>pc1</code> · depuis 10/11 12:00 (1j 2h) · valeur 42",
		"✔ acquittée par alice", "(+ 2 alerte(s) d&#39;équipements dépendants en sourdine)"} {
		if !strings.Contains(f, attendu) {
			t.Errorf("français : %q absent de :\n%s", attendu, f)
		}
	}
	// Bouton « Acquitter » de Telegram (alerte pas encore acquittée).
	a.AcquitteePar = ""
	m.Actives = []alertes.Alerte{a}
	if b := boutons(m, i18n.EN); len(b) != 1 || b[0]["text"] != "✔ Acknowledge" {
		t.Errorf("bouton : %v", b)
	}
}

// TestMessageAnglaisResolu : une alerte résolue, en anglais (texte, titre
// du webhook et de la notification push).
func TestMessageAnglaisResolu(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	a := alerte(8, "CpuEleve", alertes.Avertissement, "nas", t0)
	a.Fin, a.Etat = t0.Add(2*time.Hour), alertes.Resolue
	m := &Message{Le: a.Fin, Type: TypeResolution, Resolues: []alertes.Alerte{a}}
	o := Mise{Fuseau: time.UTC, Langue: i18n.EN}
	txt := Texte(m, o)
	if !strings.Contains(txt, "✅ Resolved: ") || !strings.Contains(txt, "nas · ended Nov 10 14:00 (duration 2h 0m)") {
		t.Errorf("anglais :\n%s", txt)
	}
	if strings.Contains(txt, "Résolu") || strings.Contains(txt, "fin ") || strings.Contains(txt, "durée") {
		t.Errorf("français dans :\n%s", txt)
	}
	if ti := titreCourt(m, o); !strings.HasPrefix(ti, "mirador: resolved ") {
		t.Errorf("titre : %q", ti)
	}
	if c := chargeDe(m, o, 0); !strings.HasPrefix(c.Titre, "Resolved: ") || !strings.HasSuffix(c.Titre, " · nas") {
		t.Errorf("push : %q", c.Titre)
	}
	// Français inchangé.
	o.Langue = i18n.FR
	if fr := Texte(m, o); !strings.Contains(fr, "✅ Résolu : ") || !strings.Contains(fr, "nas · fin 10/11 14:00 (durée 2h 0m)") {
		t.Errorf("français :\n%s", fr)
	}
}

// TestModeleDepartAnglais : le modèle proposé en anglais est valide et ses
// valeurs (dates, durées) suivent la langue ; la langue vient des réglages.
func TestModeleDepartAnglais(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	for _, typ := range TypesModele {
		md := ModeleDepartL(i18n.EN, typ[0])
		if err := md.Valider(); err != nil {
			t.Errorf("%s : %v", typ[0], err)
		}
	}
	r := ReglagesDefaut()
	r.Langue = "en"
	o := r.mise(time.UTC, NomNtfy)
	o.Modeles = map[string]Modele{ModeleResolution: ModeleDepartL(i18n.EN, ModeleResolution)}
	m := MessageExempleL(i18n.EN, ModeleResolution, t0)
	if ti := TitreModele(m, o); ti != "✅ mirador: 1 resolved" {
		t.Errorf("titre : %q", ti)
	}
	if txt := Texte(m, o); !strings.Contains(txt, "ended Nov 10 12:00 (duration 14m 0s)") {
		t.Errorf("texte :\n%s", txt)
	}
}
