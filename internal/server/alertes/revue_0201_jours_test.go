// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

func rendreResume(t *testing.T, resume string, etiquettes map[string]string, valeur float64) string {
	t.Helper()
	g, err := compilerModele(resume)
	if err != nil {
		t.Fatal(err)
	}
	return remplir(g, resume, etiquettes, valeur)
}

// À quelques heures de la fin, le texte disait « expire dans 333.3m jours ».
func TestResumeExpirationLisible(t *testing.T) {
	etq := map[string]string{"instance": "col1", "cible": "https://a.example", "domaine": "a.example"}
	for _, x := range []struct {
		regle, debutFR, debutEN string
	}{
		{"CertificatSyslogBientotExpire", "Le certificat du syslog de col1", "The syslog certificate of col1"},
		{"SondeCertificatBientotExpire", "Le certificat de https://a.example", "The certificate of https://a.example"},
		{"DomaineExpireBientot", "Le nom de domaine a.example", "Domain name a.example"},
		{"DomaineExpireTresBientot", "Le nom de domaine a.example", "Domain name a.example"},
	} {
		r := regleFournie(t, x.regle)
		for valeur, suite := range map[float64][2]string{
			12.34:    {" expire dans 12 j", " expires in 12 d"},
			8. / 24:  {" expire dans 8 h", " expires in 8 h"},
			0.5 / 24: {" expire dans 30 min", " expires in 30 min"},
			-1.5:     {" a expiré", " has expired"},
		} {
			fr := rendreResume(t, r.Resume, etq, valeur)
			if fr != x.debutFR+suite[0] {
				t.Errorf("%s, %g : %q", x.regle, valeur, fr)
			}
			if en := i18n.Message(i18n.EN, fr); en != x.debutEN+suite[1] {
				t.Errorf("%s, %g, anglais : %q", x.regle, valeur, en)
			}
		}
	}
}

// Sous 1, le nombre tel quel : « plus que 500m % libre » ne se lit pas.
func TestHumanizeSousUn(t *testing.T) {
	for v, attendu := range map[float64]string{0.5: "0.5", 0.0333: "0.033", -0.25: "-0.25", 0: "0", 1: "1", 1500: "1.5k"} {
		if g := rendreResume(t, "{{ $value | humanize }}", nil, v); g != attendu {
			t.Errorf("%g : %q, attendu %q", v, g, attendu)
		}
	}
}

// Règles déjà en base : texte remplacé, même si le seuil a été réglé ; un texte
// réécrit par l'utilisateur reste.
func TestResumeExpirationDejaEnBase(t *testing.T) {
	ctx, db, t0 := context.Background(), baseTest(t), time.Unix(1_798_900_000, 0)
	avant := map[string]string{"CertificatSyslogBientotExpire": resumeCertificatSyslog0201, "SondeCertificatBientotExpire": resumeSondeCertificat0201,
		"DomaineExpireBientot": resumeDomaineExpire0201, "DomaineExpireTresBientot": resumeDomaineExpire0201}
	var rs []Regle
	for nom, resume := range avant {
		r := regleFournie(t, nom)
		r.Resume = resume
		switch nom {
		case "DomaineExpireBientot":
			var err error
			if r, err = AvecSeuil(r, 45); err != nil {
				t.Fatal(err)
			}
		case "DomaineExpireTresBientot":
			r.Resume = "Mon texte {{ $value | humanize }}"
		}
		rs = append(rs, r)
	}
	if _, err := Enregistrer(ctx, db, rs, "test", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := CorrigerRegles(ctx, db, t0); err != nil {
		t.Fatal(err)
	}
	l, err := ListerRegles(ctx, db)
	if err != nil || len(l) != len(avant) {
		t.Fatal(len(l), err)
	}
	for _, r := range l {
		attendu := regleFournie(t, r.Nom).Resume
		if r.Nom == "DomaineExpireTresBientot" {
			attendu = "Mon texte {{ $value | humanize }}"
		}
		if r.Resume != attendu {
			t.Errorf("%s : %q", r.Nom, r.Resume)
		}
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != 0 {
		t.Errorf("deuxième passage : %d règle(s) changée(s), %v", n, err)
	}
}
