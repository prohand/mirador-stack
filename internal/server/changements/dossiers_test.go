// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

// Dossiers choisis et fichiers SUID (SPEC § 511 et 512).
func TestDossiers(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	const (
		eLus   = `max by (instance) (mirador_dossiers_lus)`
		eDos   = `max by (instance, genre, dossier) (mirador_dossier_suivi)`
		eCho   = `max by (instance, dossier, fichier, empreinte) (timestamp(mirador_fichier_choisi))`
		eSuid  = `max by (instance, dossier, fichier) (mirador_fichier_suid)`
		eEca   = `max by (instance, dossier, raison) (mirador_dossier_ecarte)`
		eFic   = `max by (instance, fichier, empreinte) (timestamp(mirador_fichier_sensible))`
		eSyst  = `max by (instance) (mirador_fichiers_systeme_lus)`
		eMotif = `max by (instance) (mirador_cles_ssh_motif_lu)`
	)
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	l := fauxLecteur{eBoot: {ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "web1")}}
	det := &Detecteur{DB: db, Lecteur: l}
	n, vus := 0, 0
	tour := func(etape string, voulu ...string) {
		t.Helper()
		if err := det.Tour(ctx, t0.Add(time.Duration(n)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		n++
		var l []string
		for _, typ := range []string{Fichier, Suid} {
			cs, _ := ListerType(ctx, db, typ, t0.Add(-time.Hour), 90)
			for _, c := range cs {
				l = append(l, c.Detail)
			}
		}
		if len(l) != vus+len(voulu) {
			t.Fatalf("%s : %q", etape, l)
		}
		vus = len(l)
		for _, v := range voulu {
			if !slices.Contains(l, v) {
				t.Fatalf("%s : %q absent de %q", etape, v, l)
			}
		}
	}
	cho := func(quand float64, dossier, f, emp string) alertes.Echantillon {
		return ech(quand, "instance", "web1", "dossier", dossier, "fichier", f, "empreinte", emp)
	}
	suid := func(dossier, f string) alertes.Echantillon {
		return ech(1, "instance", "web1", "dossier", dossier, "fichier", f)
	}
	dos := func(n float64, genre, dossier string) alertes.Echantillon {
		return ech(n, "instance", "web1", "genre", genre, "dossier", dossier)
	}
	tour("rien")
	l[eLus] = []alertes.Echantillon{ech(1, "instance", "web1")}
	l[eSuid] = []alertes.Echantillon{suid("/usr/bin", "/usr/bin/sudo")}
	l[eDos] = []alertes.Echantillon{dos(1, "suid", "/usr/bin"), dos(0, "suid", "/tmp")}
	tour("agent mis à jour")
	l[eSuid] = append(l[eSuid], suid("/tmp", "/tmp/sh"))
	l[eDos][1].Valeur = 1
	tour("SUID ajouté", "Nouveau fichier avec les droits root : /tmp/sh")
	tour("déjà dit")
	// Dossier choisi : ses fichiers ne sont pas « ajoutés ».
	l[eDos] = append(l[eDos], dos(2, "choisi", "/etc/nginx"))
	tour("fichiers pas encore lus")
	l[eCho] = []alertes.Echantillon{cho(5, "/etc/nginx", "/etc/nginx/a", "aa"), cho(5, "/etc/nginx", "/etc/nginx/b", "bb")}
	tour("dossier choisi")
	l[eCho] = []alertes.Echantillon{cho(5, "/etc/nginx", "/etc/nginx/a", "aa"), cho(9, "/etc/nginx", "/etc/nginx/a", "cc"), cho(9, "/etc/nginx", "/etc/nginx/c", "dd")}
	tour("changé, effacé, ajouté", "Fichier modifié : /etc/nginx/a", "Fichier supprimé : /etc/nginx/b", "Fichier ajouté : /etc/nginx/c")
	// Lecture ratée : rien n'est conclu.
	avant := l[eCho]
	delete(l, eCho)
	tour("lecture ratée")
	l[eCho] = avant
	tour("revenue")
	// Dossier retiré des réglages : oublié sans rien dire, puis remis.
	garde := l[eDos]
	l[eDos] = garde[:2]
	delete(l, eCho)
	tour("dossier retiré")
	for k := range det.etat {
		if k[:4] == "cho|" {
			t.Errorf("clé gardée : %s", k)
		}
	}
	l[eDos] = garde
	l[eCho] = []alertes.Echantillon{cho(20, "/etc/nginx", "/etc/nginx/z", "ee"), cho(20, "/etc/nginx", "/etc/nginx/y", "ee")}
	tour("dossier remis")
	// Chemin choisi effacé : dit ; revenu : dit aussi, même avec un autre contenu.
	l[eDos] = garde[:2]
	delete(l, eCho)
	l[eEca] = []alertes.Echantillon{ech(1, "instance", "web1", "dossier", "/etc/nginx", "raison", "absent")}
	tour("dossier effacé", "Fichier supprimé : /etc/nginx/y", "Fichier supprimé : /etc/nginx/z")
	tour("toujours absent")
	delete(l, eEca)
	l[eDos] = garde
	l[eCho] = []alertes.Echantillon{cho(21, "/etc/nginx", "/etc/nginx/z", "ff")}
	tour("revenu", "Fichier ajouté : /etc/nginx/z")
	// Beaucoup d'un coup : une phrase, et le fichier SUID du même tour reste dit.
	for i := range 60 {
		l[eCho] = append(l[eCho], cho(22, "/etc/nginx", fmt.Sprintf("/etc/nginx/n%d", i), "aa"))
	}
	l[eSuid] = append(l[eSuid], suid("/usr/bin", "/usr/bin/porte"))
	tour("site mis à jour", "60 fichiers changés dans /etc/nginx", "Nouveau fichier avec les droits root : /usr/bin/porte")
	// Rempli jusqu'à dépasser la limite : dit une fois.
	l[eDos] = garde[:2]
	delete(l, eCho)
	l[eEca] = []alertes.Echantillon{ech(1, "instance", "web1", "dossier", "/etc/nginx", "raison", "trop")}
	tour("trop gros", "Dossier plus surveillé : /etc/nginx")
	tour("toujours trop gros")
	delete(l, eEca)
	// Machine qui n'annonce pas suivre des dossiers : rien n'est gardé.
	l[eDos] = append(slices.Clone(garde), ech(0, "instance", "pirate", "genre", "suid", "dossier", "/x1"))
	l[eCho] = []alertes.Echantillon{cho(30, "/etc/nginx", "/etc/nginx/z", "ee")}
	tour("machine inventée")
	for k := range det.etat {
		if strings.Contains(k, "pirate") {
			t.Errorf("clé gardée : %s", k)
		}
	}
	// Assistant mis à jour : il découvre les comptes et PAM.
	fic := func(q float64, f, e string) alertes.Echantillon {
		return ech(q, "instance", "web1", "fichier", f, "empreinte", e)
	}
	l[eMotif] = []alertes.Echantillon{ech(1, "instance", "web1")}
	l[eFic] = []alertes.Echantillon{fic(1, "/etc/sudoers", "a")}
	tour("ancien assistant")
	l[eSyst] = l[eMotif]
	l[eFic] = append(l[eFic], fic(2, "/etc/passwd", "a"), fic(2, "/etc/pam.d/sshd", "a"))
	tour("comptes et PAM découverts")
	l[eFic] = []alertes.Echantillon{fic(3, "/etc/sudoers", "a"), fic(3, "/etc/passwd", "b"), fic(3, "/etc/pam.d/sshd", "a"), fic(3, "/etc/pam.d/intrus", "a")}
	tour("compte ajouté à la main", "Fichier modifié : /etc/passwd", "Fichier ajouté : /etc/pam.d/intrus")
	// Compte créé avec useradd : les logs l'ont dit, pas répété.
	det.Signaler(Changement{Machine: "web1", Le: t0.Add(time.Duration(n) * time.Minute), Type: Compte, Detail: "Compte créé : bob"})
	l[eFic][1] = fic(4, "/etc/passwd", "c")
	tour("même tour")
	l[eFic][1] = fic(5, "/etc/passwd", "d")
	tour("tour d'après")
	n += 40
	l[eFic][1] = fic(6, "/etc/passwd", "e")
	tour("plus tard", "Fichier modifié : /etc/passwd")
	// Machine muette : rien n'est effacé.
	for _, e := range []string{eLus, eDos, eCho, eSuid} {
		delete(l, e)
	}
	tour("muette")
}
